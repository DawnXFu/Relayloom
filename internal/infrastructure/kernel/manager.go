package kernel

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxDownloadSize = 256 << 20
	maxBinarySize   = 512 << 20
)

var (
	ErrUnknownAdapter   = errors.New("unknown kernel adapter")
	ErrKernelNotFound   = errors.New("kernel binary not installed")
	ErrKernelUnapproved = errors.New("kernel binary does not match approved digest or version")
	ErrInvalidArchive   = errors.New("invalid kernel archive")
)

type AdapterManifest struct {
	ID          string
	Name        string
	Version     string
	SHA256      string
	DownloadURL string
	BinaryName  string
	License     string
	VersionArgs []string
}

type InstallProgress struct {
	AdapterID  string `json:"adapterId"`
	Stage      string `json:"stage"`
	Downloaded int64  `json:"downloaded"`
	Total      int64  `json:"total"`
}

type LocalInspection struct {
	AdapterID       string
	SHA256          string
	Version         string
	MatchesManifest bool
}

type InstalledKernel struct {
	AdapterID       string
	Version         string
	SHA256          string
	Path            string
	MatchesManifest bool
}

func OfficialManifests() []AdapterManifest {
	return []AdapterManifest{
		{
			ID:          "singbox",
			Name:        "sing-box",
			Version:     "1.14.6",
			SHA256:      "fc8ccbf26ea9d351ec3d7484e6420427513aca2b3d9520b5d68f23efa2f7d419",
			DownloadURL: "https://github.com/SagerNet/sing-box/releases/download/v1.14.6/sing-box-1.14.6-windows-amd64.zip",
			BinaryName:  "sing-box.exe",
			License:     "GPL-3.0-or-later",
			VersionArgs: []string{"version"},
		},
		{
			ID:          "mihomo",
			Name:        "Mihomo",
			Version:     "1.19.34",
			SHA256:      "5a0231811a80b27477ebdee15684b41946d01afbd2114534e9a4b256125ca147",
			DownloadURL: "https://github.com/MetaCubeX/mihomo/releases/download/v1.19.34/mihomo-windows-amd64-compatible-v1.19.34.zip",
			BinaryName:  "mihomo.exe",
			License:     "GPL-3.0",
			VersionArgs: []string{"-v"},
		},
		{
			ID:          "xray",
			Name:        "Xray-core",
			Version:     "26.11.9",
			SHA256:      "1ca7a2cf61ba2c5d20b21a80d405b57933939751081cb289f07bd8ddf7cc3185",
			DownloadURL: "https://github.com/XTLS/Xray-core/releases/download/v26.11.9/Xray-windows-amd64.zip",
			BinaryName:  "xray.exe",
			License:     "MPL-2.0",
			VersionArgs: []string{"version"},
		},
	}
}

type Manager struct {
	dataDir   string
	tempRoot  string
	manifests map[string]AdapterManifest
}

func NewManager(dataDir string) *Manager {
	list := OfficialManifests()
	m := make(map[string]AdapterManifest, len(list))
	for _, item := range list {
		m[item.ID] = item
	}
	return &Manager{dataDir: dataDir, manifests: m}
}

func (m *Manager) Manifest(adapterID string) (AdapterManifest, bool) {
	item, ok := m.manifests[adapterID]
	return item, ok
}

func (m *Manager) Manifests() []AdapterManifest {
	order := []string{"singbox", "mihomo", "xray"}
	out := make([]AdapterManifest, 0, len(order))
	for _, id := range order {
		if item, ok := m.manifests[id]; ok {
			out = append(out, item)
		}
	}
	return out
}

func (m *Manager) binaryPath(adapterID string) (string, AdapterManifest, error) {
	manifest, ok := m.manifests[adapterID]
	if !ok {
		return "", AdapterManifest{}, ErrUnknownAdapter
	}
	if strings.TrimSpace(m.dataDir) == "" {
		return "", manifest, ErrKernelNotFound
	}
	return filepath.Join(m.dataDir, "kernels", adapterID, manifest.BinaryName), manifest, nil
}

func (m *Manager) privateDir() (string, error) {
	root := m.tempRoot
	if root == "" {
		root = os.TempDir()
	}
	return privateTempDir(root)
}

func (m *Manager) InstallOfficial(ctx context.Context, adapterID, proxyURL string, progress func(InstallProgress)) (InstalledKernel, error) {
	manifest, ok := m.manifests[adapterID]
	if !ok {
		return InstalledKernel{}, ErrUnknownAdapter
	}
	if strings.TrimSpace(m.dataDir) == "" {
		return InstalledKernel{}, errors.New("data directory is not configured")
	}
	report := func(stage string, downloaded, total int64) {
		if progress != nil {
			progress(InstallProgress{AdapterID: adapterID, Stage: stage, Downloaded: downloaded, Total: total})
		}
	}

	client, err := newDownloadClient(proxyURL)
	if err != nil {
		report("failed", 0, 0)
		return InstalledKernel{}, err
	}
	home, err := m.privateDir()
	if err != nil {
		report("failed", 0, 0)
		return InstalledKernel{}, err
	}
	defer os.RemoveAll(home)

	zipPath := filepath.Join(home, "archive.zip")
	if err := downloadToFile(ctx, client, manifest.DownloadURL, zipPath, func(downloaded, total int64) {
		report("downloading", downloaded, total)
	}); err != nil {
		if ctx.Err() != nil {
			report("cancelled", 0, 0)
		} else {
			report("failed", 0, 0)
		}
		return InstalledKernel{}, err
	}

	report("extracting", 0, 0)
	stagedExe := filepath.Join(home, manifest.BinaryName)
	digest, err := extractZipExecutable(ctx, zipPath, stagedExe, manifest.BinaryName)
	if err != nil {
		report("failed", 0, 0)
		return InstalledKernel{}, err
	}
	if !strings.EqualFold(digest, manifest.SHA256) {
		report("failed", 0, 0)
		return InstalledKernel{}, fmt.Errorf("%w: digest mismatch", ErrKernelUnapproved)
	}

	report("verifying", 0, 0)
	version, err := verifyExecutableVersion(ctx, home, stagedExe, manifest.ID)
	if err != nil || version != manifest.Version {
		report("failed", 0, 0)
		return InstalledKernel{}, fmt.Errorf("%w: version mismatch", ErrKernelUnapproved)
	}

	report("installing", 0, 0)
	finalPath, err := m.atomicInstall(stagedExe, adapterID, manifest.BinaryName)
	if err != nil {
		report("failed", 0, 0)
		return InstalledKernel{}, err
	}
	report("done", 0, 0)
	return InstalledKernel{
		AdapterID:       adapterID,
		Version:         version,
		SHA256:          digest,
		Path:            finalPath,
		MatchesManifest: true,
	}, nil
}

func (m *Manager) InspectLocal(ctx context.Context, adapterID, exePath string) (LocalInspection, error) {
	manifest, ok := m.manifests[adapterID]
	if !ok {
		return LocalInspection{}, ErrUnknownAdapter
	}
	if !filepath.IsAbs(exePath) {
		return LocalInspection{}, errors.New("executable path must be absolute")
	}
	if err := checkLocalPath(exePath); err != nil {
		return LocalInspection{}, err
	}
	home, err := m.privateDir()
	if err != nil {
		return LocalInspection{}, err
	}
	defer os.RemoveAll(home)

	stagedExe := filepath.Join(home, manifest.BinaryName)
	digest, err := stageBinary(ctx, exePath, stagedExe)
	if err != nil {
		return LocalInspection{}, err
	}
	version, err := verifyExecutableVersion(ctx, home, stagedExe, adapterID)
	if err != nil || version == "" {
		return LocalInspection{}, fmt.Errorf("%w: could not verify kernel version", ErrKernelUnapproved)
	}
	matches := strings.EqualFold(digest, manifest.SHA256) && version == manifest.Version
	return LocalInspection{
		AdapterID:       adapterID,
		SHA256:          digest,
		Version:         version,
		MatchesManifest: matches,
	}, nil
}

func (m *Manager) InstallLocal(ctx context.Context, adapterID, exePath, expectedSHA256 string) (InstalledKernel, error) {
	manifest, ok := m.manifests[adapterID]
	if !ok {
		return InstalledKernel{}, ErrUnknownAdapter
	}
	if strings.TrimSpace(m.dataDir) == "" {
		return InstalledKernel{}, errors.New("data directory is not configured")
	}
	if !filepath.IsAbs(exePath) {
		return InstalledKernel{}, errors.New("executable path must be absolute")
	}
	if err := checkLocalPath(exePath); err != nil {
		return InstalledKernel{}, err
	}
	home, err := m.privateDir()
	if err != nil {
		return InstalledKernel{}, err
	}
	defer os.RemoveAll(home)

	stagedExe := filepath.Join(home, manifest.BinaryName)
	digest, err := stageBinary(ctx, exePath, stagedExe)
	if err != nil {
		return InstalledKernel{}, err
	}
	if expectedSHA256 != "" {
		if !strings.EqualFold(digest, expectedSHA256) {
			return InstalledKernel{}, fmt.Errorf("%w: file changed before trust confirmation", ErrKernelUnapproved)
		}
	} else if !strings.EqualFold(digest, manifest.SHA256) {
		return InstalledKernel{}, fmt.Errorf("%w: digest does not match official manifest", ErrKernelUnapproved)
	}
	version, err := verifyExecutableVersion(ctx, home, stagedExe, adapterID)
	if err != nil || version == "" {
		return InstalledKernel{}, fmt.Errorf("%w: could not verify kernel version", ErrKernelUnapproved)
	}
	finalPath, err := m.atomicInstall(stagedExe, adapterID, manifest.BinaryName)
	if err != nil {
		return InstalledKernel{}, err
	}
	matches := strings.EqualFold(digest, manifest.SHA256) && version == manifest.Version
	return InstalledKernel{
		AdapterID:       adapterID,
		Version:         version,
		SHA256:          digest,
		Path:            finalPath,
		MatchesManifest: matches,
	}, nil
}

func (m *Manager) Uninstall(adapterID string) error {
	path, _, err := m.binaryPath(adapterID)
	if err != nil {
		if errors.Is(err, ErrKernelNotFound) {
			return nil
		}
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = os.Remove(filepath.Dir(path))
	return nil
}

func (m *Manager) ResolveBinary(adapterID, trustedVersion, trustedSHA256 string) (BinaryConfig, InstalledKernel, error) {
	path, manifest, err := m.binaryPath(adapterID)
	if err != nil {
		return BinaryConfig{}, InstalledKernel{}, err
	}
	if err := checkLocalPath(path); err != nil {
		return BinaryConfig{}, InstalledKernel{}, ErrKernelNotFound
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return BinaryConfig{}, InstalledKernel{}, ErrKernelNotFound
	}
	digest, err := fileSHA256(path)
	if err != nil {
		return BinaryConfig{}, InstalledKernel{}, err
	}
	if strings.EqualFold(digest, manifest.SHA256) {
		cfg := BinaryConfig{
			AdapterID: adapterID,
			Path:      path,
			Approved:  map[string][]string{manifest.SHA256: {manifest.Version}},
		}
		return cfg, InstalledKernel{
			AdapterID:       adapterID,
			Version:         manifest.Version,
			SHA256:          manifest.SHA256,
			Path:            path,
			MatchesManifest: true,
		}, nil
	}
	if trustedSHA256 != "" && trustedVersion != "" && strings.EqualFold(digest, trustedSHA256) {
		lower := strings.ToLower(trustedSHA256)
		cfg := BinaryConfig{
			AdapterID: adapterID,
			Path:      path,
			Approved:  map[string][]string{lower: {trustedVersion}},
		}
		return cfg, InstalledKernel{
			AdapterID:       adapterID,
			Version:         trustedVersion,
			SHA256:          lower,
			Path:            path,
			MatchesManifest: false,
		}, nil
	}
	return BinaryConfig{}, InstalledKernel{}, ErrKernelUnapproved
}

func (m *Manager) atomicInstall(stagedExe, adapterID, binaryName string) (string, error) {
	targetDir := filepath.Join(m.dataDir, "kernels", adapterID)
	if err := os.MkdirAll(targetDir, 0700); err != nil {
		return "", err
	}
	if err := checkLocalPath(targetDir); err != nil {
		return "", err
	}
	tmpFile, err := os.CreateTemp(targetDir, ".install-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmpFile.Name()
	tmpFile.Close()
	defer os.Remove(tmpPath)

	src, err := os.Open(stagedExe)
	if err != nil {
		return "", err
	}
	defer src.Close()
	dst, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0700)
	if err != nil {
		return "", err
	}
	_, copyErr := io.Copy(dst, io.LimitReader(src, maxBinarySize+1))
	closeErr := dst.Close()
	if copyErr != nil || closeErr != nil {
		return "", errors.Join(copyErr, closeErr)
	}
	finalPath := filepath.Join(targetDir, binaryName)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return "", err
	}
	return finalPath, nil
}

func newDownloadClient(proxyURL string) (*http.Client, error) {
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	if raw := strings.TrimSpace(proxyURL); raw != "" {
		parsed, err := url.Parse(raw)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https" && parsed.Scheme != "socks5") || parsed.Host == "" {
			return nil, errors.New("invalid proxy URL")
		}
		transport.Proxy = http.ProxyURL(parsed)
	}
	return &http.Client{
		Transport: transport,
		Timeout:   10 * time.Minute,
	}, nil
}

func downloadToFile(ctx context.Context, client *http.Client, rawURL, dstPath string, onProgress func(downloaded, total int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Relayloom-Kernel-Manager")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("download failed with status %d", resp.StatusCode)
	}
	if resp.ContentLength > maxDownloadSize {
		return errors.New("kernel download exceeds size limit")
	}
	out, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer out.Close()

	var buf [64 << 10]byte
	var downloaded int64
	limited := io.LimitReader(resp.Body, maxDownloadSize+1)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := limited.Read(buf[:])
		if n > 0 {
			downloaded += int64(n)
			if downloaded > maxDownloadSize {
				return errors.New("kernel download exceeds size limit")
			}
			if _, wErr := out.Write(buf[:n]); wErr != nil {
				return wErr
			}
			if onProgress != nil {
				onProgress(downloaded, resp.ContentLength)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	return nil
}

func extractZipExecutable(ctx context.Context, zipPath, dstExe, expectedBinary string) (string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidArchive, err)
	}
	defer zr.Close()

	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if !safeZipEntryPath(f.Name) {
			return "", fmt.Errorf("%w: unsafe entry path", ErrInvalidArchive)
		}
		if f.FileInfo().IsDir() || !f.Mode().IsRegular() {
			continue
		}
		base := strings.ToLower(filepath.Base(filepath.FromSlash(f.Name)))
		if !matchesZipExecutable(base, strings.ToLower(expectedBinary)) {
			continue
		}
		if f.UncompressedSize64 > maxBinarySize {
			return "", fmt.Errorf("%w: executable exceeds size limit", ErrInvalidArchive)
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		out, err := os.OpenFile(dstExe, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
		if err != nil {
			rc.Close()
			return "", err
		}
		hash := sha256.New()
		var buf [64 << 10]byte
		n, copyErr := io.CopyBuffer(io.MultiWriter(out, hash), io.LimitReader(rc, maxBinarySize+1), buf[:])
		rcErr := rc.Close()
		outErr := out.Close()
		if copyErr != nil || rcErr != nil || outErr != nil || n > maxBinarySize {
			return "", errors.New("failed to extract kernel executable")
		}
		return hex.EncodeToString(hash.Sum(nil)), nil
	}
	return "", fmt.Errorf("%w: executable not found in archive", ErrInvalidArchive)
}

func safeZipEntryPath(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`) || strings.Contains(name, ":") {
		return false
	}
	cleaned := filepath.ToSlash(filepath.Clean(filepath.FromSlash(name)))
	return cleaned != "." && cleaned != ".." && !strings.HasPrefix(cleaned, "../")
}

func matchesZipExecutable(base, expectedBinary string) bool {
	if base == expectedBinary {
		return true
	}
	if expectedBinary == "mihomo.exe" && strings.HasPrefix(base, "mihomo") && strings.HasSuffix(base, ".exe") {
		return true
	}
	return false
}

func verifyExecutableVersion(ctx context.Context, home, executable, adapterID string) (string, error) {
	vctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out := &versionOutput{}
	if err := run(vctx, home, executable, out, VersionArgs(adapterID)...); err != nil {
		return "", err
	}
	if out.truncated {
		return "", errors.New("version output truncated")
	}
	ver := ParseAdapterVersion(adapterID, out.buffer.Bytes())
	if ver == "" {
		return "", errors.New("unrecognized version output")
	}
	return ver, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBinarySize {
		return "", errors.New("invalid kernel file")
	}
	h := sha256.New()
	var buf [64 << 10]byte
	if _, err := io.CopyBuffer(h, io.LimitReader(f, maxBinarySize+1), buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
