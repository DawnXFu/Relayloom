package kernel

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestOfficialManifestsPinned(t *testing.T) {
	manifests := OfficialManifests()
	want := map[string]struct {
		version string
		sha256  string
	}{
		"singbox": {"1.14.6", "fc8ccbf26ea9d351ec3d7484e6420427513aca2b3d9520b5d68f23efa2f7d419"},
		"mihomo":  {"1.19.34", "5a0231811a80b27477ebdee15684b41946d01afbd2114534e9a4b256125ca147"},
		"xray":    {"26.11.9", "1ca7a2cf61ba2c5d20b21a80d405b57933939751081cb289f07bd8ddf7cc3185"},
	}
	if len(manifests) != len(want) {
		t.Fatalf("expected %d manifests, got %d", len(want), len(manifests))
	}
	for _, m := range manifests {
		w, ok := want[m.ID]
		if !ok {
			t.Fatalf("unexpected manifest ID %q", m.ID)
		}
		if m.Version != w.version || m.SHA256 != w.sha256 {
			t.Fatalf("manifest %q mismatch: got (%s, %s), want (%s, %s)", m.ID, m.Version, m.SHA256, w.version, w.sha256)
		}
		if m.DownloadURL == "" || m.BinaryName == "" || len(m.VersionArgs) == 0 {
			t.Fatalf("manifest %q incomplete: %+v", m.ID, m)
		}
	}
}

func TestParseAdapterVersion(t *testing.T) {
	cases := []struct {
		adapter string
		output  string
		want    string
	}{
		{"singbox", "sing-box version 1.14.6\nEnvironment: go1.26.11\n", "1.14.6"},
		{"", "sing-box version v1.2.3\n", "1.2.3"},
		{"mihomo", "Mihomo Meta v1.19.34 windows amd64 with_gvisor\n", "1.19.34"},
		{"mihomo", "Mihomo v1.19.34 linux amd64\n", "1.19.34"},
		{"xray", "Xray 26.11.9 (Xray, Penetrates Everything.) Custom (go1.27.3 windows/amd64)\n", "26.11.9"},
		{"xray", "sing-box version 1.14.6\n", ""},
		{"mihomo", "unexpected output\n", ""},
	}
	for _, tc := range cases {
		if got := ParseAdapterVersion(tc.adapter, []byte(tc.output)); got != tc.want {
			t.Errorf("ParseAdapterVersion(%q, %q) = %q, want %q", tc.adapter, tc.output, got, tc.want)
		}
	}
}

func buildTestZip(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func selfBinaryAndHash(t *testing.T) ([]byte, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:])
}

func TestManagerInstallOfficialAndUninstall(t *testing.T) {
	exeBytes, exeHash := selfBinaryAndHash(t)
	zipPayload := buildTestZip(t, map[string][]byte{
		"mihomo-windows-amd64-compatible.exe": exeBytes,
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(zipPayload)
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	mgr := NewManager(dataDir)
	mgr.manifests["mihomo"] = AdapterManifest{
		ID:          "mihomo",
		Name:        "Mihomo",
		Version:     "1.19.34",
		SHA256:      exeHash,
		DownloadURL: srv.URL + "/mihomo.zip",
		BinaryName:  "mihomo.exe",
		License:     "GPL-3.0",
		VersionArgs: []string{"-v"},
	}

	var stages []string
	installed, err := mgr.InstallOfficial(t.Context(), "mihomo", "", func(p InstallProgress) {
		if len(stages) == 0 || stages[len(stages)-1] != p.Stage {
			stages = append(stages, p.Stage)
		}
	})
	if err != nil {
		t.Fatalf("InstallOfficial failed: %v", err)
	}
	if installed.AdapterID != "mihomo" || installed.Version != "1.19.34" || installed.SHA256 != exeHash || !installed.MatchesManifest {
		t.Fatalf("unexpected installed kernel: %+v", installed)
	}
	if !slices.Contains(stages, "downloading") || !slices.Contains(stages, "done") {
		t.Fatalf("expected downloading and done stages, got %v", stages)
	}

	cfg, resolved, err := mgr.ResolveBinary("mihomo", "", "")
	if err != nil {
		t.Fatalf("ResolveBinary failed: %v", err)
	}
	if cfg.AdapterID != "mihomo" || cfg.Path != installed.Path || resolved.Version != "1.19.34" {
		t.Fatalf("unexpected resolved binary: cfg=%+v resolved=%+v", cfg, resolved)
	}

	if err := mgr.Uninstall("mihomo"); err != nil {
		t.Fatalf("Uninstall failed: %v", err)
	}
	if _, err := os.Stat(installed.Path); !os.IsNotExist(err) {
		t.Fatalf("expected binary removed after Uninstall, stat err=%v", err)
	}
}

func TestManagerRejectsZipSlipAndHashMismatch(t *testing.T) {
	exeBytes, _ := selfBinaryAndHash(t)
	zipSlip := buildTestZip(t, map[string][]byte{
		"../../evil.exe": exeBytes,
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(zipSlip)
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	mgr := NewManager(dataDir)
	mgr.manifests["singbox"] = AdapterManifest{
		ID:          "singbox",
		Version:     "1.2.3",
		SHA256:      hex.EncodeToString(make([]byte, 32)),
		DownloadURL: srv.URL + "/bad.zip",
		BinaryName:  "sing-box.exe",
		VersionArgs: []string{"version"},
	}
	if _, err := mgr.InstallOfficial(t.Context(), "singbox", "", nil); err == nil {
		t.Fatal("expected zip-slip archive to be rejected")
	}

	// Valid zip path but wrong SHA-256
	wrongHashZip := buildTestZip(t, map[string][]byte{
		"sing-box-1.2.3-windows-amd64/sing-box.exe": exeBytes,
	})
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(wrongHashZip)
	}))
	defer srv2.Close()
	m := mgr.manifests["singbox"]
	m.DownloadURL = srv2.URL + "/wronghash.zip"
	mgr.manifests["singbox"] = m
	if _, err := mgr.InstallOfficial(t.Context(), "singbox", "", nil); err == nil {
		t.Fatal("expected SHA-256 mismatch to be rejected")
	}
}

func TestManagerInspectAndTrustLocal(t *testing.T) {
	exeBytes, exeHash := selfBinaryAndHash(t)
	localDir := t.TempDir()
	localExe := filepath.Join(localDir, "custom-singbox.exe")
	if err := os.WriteFile(localExe, exeBytes, 0700); err != nil {
		t.Fatal(err)
	}

	dataDir := t.TempDir()
	mgr := NewManager(dataDir)
	// Official manifest has a different version/hash, so local exe won't match manifest.
	insp, err := mgr.InspectLocal(t.Context(), "singbox", localExe)
	if err != nil {
		t.Fatalf("InspectLocal failed: %v", err)
	}
	if insp.SHA256 != exeHash || insp.Version != "1.2.3" || insp.MatchesManifest {
		t.Fatalf("unexpected inspection: %+v", insp)
	}

	// Wrong expected SHA-256 must fail.
	if _, err := mgr.InstallLocal(t.Context(), "singbox", localExe, hex.EncodeToString(make([]byte, 32))); err == nil {
		t.Fatal("expected mismatched expectedSHA256 to fail")
	}

	installed, err := mgr.InstallLocal(t.Context(), "singbox", localExe, exeHash)
	if err != nil {
		t.Fatalf("InstallLocal failed: %v", err)
	}
	if installed.Version != "1.2.3" || installed.SHA256 != exeHash || installed.MatchesManifest {
		t.Fatalf("unexpected installed local kernel: %+v", installed)
	}

	// ResolveBinary without trusted record should fail; with trusted record should succeed.
	if _, _, err := mgr.ResolveBinary("singbox", "", ""); err == nil {
		t.Fatal("expected ResolveBinary without trusted record to fail for non-manifest binary")
	}
	cfg, _, err := mgr.ResolveBinary("singbox", "1.2.3", exeHash)
	if err != nil {
		t.Fatalf("ResolveBinary with trusted record failed: %v", err)
	}
	if cfg.Path != installed.Path || !slices.Equal(cfg.Approved[exeHash], []string{"1.2.3"}) {
		t.Fatalf("unexpected resolved config: %+v", cfg)
	}

	// Cancellation check
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := mgr.InspectLocal(ctx, "singbox", localExe); err == nil {
		t.Fatal("expected cancelled InspectLocal to fail")
	}
}
