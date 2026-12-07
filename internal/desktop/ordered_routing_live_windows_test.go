package desktop

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
)

func TestOrderedRoutingMihomoLive(t *testing.T) {
	executable := os.Getenv("RELAYLOOM_MIHOMO_TEST_EXE")
	if executable == "" {
		t.Skip("set RELAYLOOM_MIHOMO_TEST_EXE to the trusted local Mihomo executable")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rules" {
			fmt.Fprintln(w, "127.0.0.1/32")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	reject := resources.Ref{Kind: "builtin", ID: "REJECT"}
	ruleSets := map[string]resources.RuleSet{
		"deny": {ID: "deny", Name: "deny", SourceKind: "remote", DownloadOutbound: &direct, RemoteVariants: &resources.RemoteVariants{
			Mihomo: &resources.RemoteRule{URL: server.URL + "/rules", Format: "mihomo_text", MatchKind: "ip"},
		}},
		"allow": {ID: "allow", Name: "allow", SourceKind: "manual", Atoms: []resources.RuleAtom{{Kind: "cidr", Value: "127.0.0.1/32"}}},
	}
	block := resources.RoutingRule{ID: "block", RuleSetIDs: []string{"deny"}, Outbound: reject}
	allow := resources.RoutingRule{ID: "allow", RuleSetIDs: []string{"allow"}, Outbound: direct}
	for _, tc := range []struct {
		name        string
		first, next resources.RoutingRule
		wantStatus  int
	}{
		{"block-first", block, allow, http.StatusBadGateway},
		{"allow-first", allow, block, http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy := &resources.RoutingPolicy{
				ID: "ordered", Mode: resources.RoutingReplace,
				LocalRules: []resources.RoutingRule{tc.first, tc.next, {ID: "final", Final: true, Outbound: direct}},
			}
			full, issues := generation.ResolvePolicies(
				resources.Configuration{RoutingPolicyRef: policy.ID}, policy, nil, ruleSets,
				generation.Snapshot{Target: resources.Target{ID: "target", Format: "mihomo"}},
				resources.Scope{}, resources.WorkspaceCatalog{},
			)
			if len(issues) != 0 {
				t.Fatalf("resolve failed: %v", issues)
			}
			// Rendering only needs the shared compiler registry, so the live
			// check can render the synthetic snapshot without a workspace.
			raw, diagnostics, err := generation.NewService(nil, targetCompilers).Render(full)
			if err != nil || len(diagnostics) != 0 {
				t.Fatalf("render failed: %v %v", err, diagnostics)
			}
			var profile map[string]any
			if err := yaml.Unmarshal(raw, &profile); err != nil {
				t.Fatal(err)
			}
			port := getLiveLoopbackPort(t)
			profile["mixed-port"] = port
			raw, err = yaml.Marshal(profile)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			path := filepath.Join(dir, "config.yaml")
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			logPath := filepath.Join(dir, "mihomo.log")
			log, err := os.Create(logPath)
			if err != nil {
				t.Fatal(err)
			}
			defer log.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			kernel := exec.CommandContext(ctx, executable, "-d", dir, "-f", path)
			kernel.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			kernel.Stdout, kernel.Stderr = log, log
			if err := kernel.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { cancel(); _ = kernel.Wait() }()
			address := fmt.Sprintf("127.0.0.1:%d", port)
			proxy := &url.URL{Scheme: "http", Host: address}
			transport := &http.Transport{Proxy: http.ProxyURL(proxy)}
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport, Timeout: time.Second}
			for ctx.Err() == nil {
				response, err := client.Get(server.URL)
				if err == nil {
					response.Body.Close()
					if response.StatusCode == tc.wantStatus {
						return
					}
				}
				time.Sleep(100 * time.Millisecond)
			}
			output, _ := os.ReadFile(logPath)
			t.Fatalf("expected HTTP %d, Mihomo log:\n%s", tc.wantStatus, output)
		})
	}
}
