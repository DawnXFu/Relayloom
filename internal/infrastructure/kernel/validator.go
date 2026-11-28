package kernel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"relayloom/internal/application/generation"
)

type BinaryConfig struct {
	Path string
	// Approved maps lowercase SHA-256 digests to exact reported versions.
	// An empty policy permits no executable, including a version check.
	Approved map[string][]string
}

type KernelConfig struct {
	Mihomo  BinaryConfig
	SingBox BinaryConfig
	Timeout time.Duration
}

type Validator struct {
	config   KernelConfig
	tempRoot string
}

func NewValidator(config KernelConfig) *Validator {
	clonePolicy := func(binary BinaryConfig) BinaryConfig {
		approved := make(map[string][]string, len(binary.Approved))
		for digest, versions := range binary.Approved {
			approved[digest] = slices.Clone(versions)
		}
		binary.Approved = approved
		return binary
	}
	config.Mihomo = clonePolicy(config.Mihomo)
	config.SingBox = clonePolicy(config.SingBox)
	if config.Timeout <= 0 || config.Timeout > 30*time.Second {
		config.Timeout = 30 * time.Second
	}
	return &Validator{config: config}
}

// Fingerprint invalidates only artifacts governed by this format's policy.
func (v *Validator) Fingerprint(format string) string {
	binary := v.config.Mihomo
	if format == "singbox" {
		binary = v.config.SingBox
	}
	policy, _ := json.Marshal(binary)
	digest := sha256.Sum256(policy)
	return hex.EncodeToString(digest[:])
}

func (v *Validator) Validate(ctx context.Context, format string, payload []byte) []generation.Diagnostic {
	return v.WithApprovedBinary(ctx, format, func(ctx context.Context, home, executable string) error {
		configName := "config.json"
		if format == "mihomo" {
			configName = "config.yaml"
		}
		configPath := filepath.Join(home, configName)
		if err := os.WriteFile(configPath, payload, 0600); err != nil {
			return err
		}
		args := []string{"check", "-c", configPath}
		if format == "mihomo" {
			args = []string{"-t", "-d", home, "-f", configPath}
		}
		return run(ctx, home, executable, nil, args...)
	})
}

// WithApprovedBinary runs an internal fixed-purpose operation on the verified
// staged binary. The callback must finish and reap all children before return.
func (v *Validator) WithApprovedBinary(ctx context.Context, format string, operation func(context.Context, string, string) error) (issues []generation.Diagnostic) {
	fail := func(code string) []generation.Diagnostic {
		return []generation.Diagnostic{{Code: code, Field: "kernel"}}
	}
	var binary BinaryConfig
	var versionFlag string
	switch format {
	case "mihomo":
		binary, versionFlag = v.config.Mihomo, "-v"
	case "singbox":
		binary, versionFlag = v.config.SingBox, "version"
	default:
		return fail("KERNEL_NOT_CONFIGURED")
	}
	if binary.Path == "" {
		return fail("KERNEL_NOT_CONFIGURED")
	}
	if !filepath.IsAbs(binary.Path) {
		return fail("KERNEL_UNAPPROVED")
	}
	if err := checkLocalPath(binary.Path); errors.Is(err, os.ErrNotExist) {
		return fail("KERNEL_NOT_CONFIGURED")
	} else if err != nil {
		return fail("KERNEL_UNAPPROVED")
	}
	if info, err := os.Lstat(binary.Path); errors.Is(err, os.ErrNotExist) {
		return fail("KERNEL_NOT_CONFIGURED")
	} else if err != nil || !info.Mode().IsRegular() {
		return fail("KERNEL_UNAPPROVED")
	}
	if len(binary.Approved) == 0 {
		return fail("KERNEL_UNAPPROVED")
	}
	ctx, cancel := context.WithTimeout(ctx, v.config.Timeout)
	defer cancel()
	root := v.tempRoot
	if root == "" {
		root = os.TempDir()
	}
	home, err := privateTempDir(root)
	if err != nil {
		return fail("KERNEL_VALIDATION_FAILED")
	}
	defer func() {
		if os.RemoveAll(home) != nil {
			issues = fail("KERNEL_VALIDATION_FAILED")
		}
	}()
	// Verify the exact bytes to be executed in a protected directory. A
	// replacement of the configured path cannot alter the staged executable.
	executable := filepath.Join(home, "kernel.exe")
	digest, err := stageBinary(ctx, binary.Path, executable)
	if err != nil {
		return fail("KERNEL_VALIDATION_FAILED")
	}
	versions := binary.Approved[digest]
	if len(versions) == 0 {
		return fail("KERNEL_UNAPPROVED")
	}
	output := &versionOutput{}
	if err := run(ctx, home, executable, output, versionFlag); err != nil {
		return fail("KERNEL_VALIDATION_FAILED")
	}
	version := parseVersion(format, output.buffer.Bytes())
	if output.truncated || version == "" || !slices.Contains(versions, version) {
		return fail("KERNEL_UNAPPROVED")
	}
	if err := operation(ctx, home, executable); err != nil {
		return fail("KERNEL_VALIDATION_FAILED")
	}
	return nil
}

func stageBinary(ctx context.Context, path, destination string) (string, error) {
	source, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer source.Close()
	const maxBinarySize = 512 << 20
	info, err := source.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBinarySize {
		return "", errors.New("invalid kernel file")
	}
	copyFile, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	if err != nil {
		return "", err
	}
	digest := sha256.New()
	var buffer [64 << 10]byte
	output := io.MultiWriter(copyFile, digest)
	n, err := io.CopyBuffer(output, io.LimitReader(cancelReader{ctx: ctx, file: source}, maxBinarySize+1), buffer[:])
	closeErr := copyFile.Close()
	if err != nil || closeErr != nil || n != info.Size() {
		return "", errors.New("could not stage kernel")
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

type cancelReader struct {
	ctx  context.Context
	file *os.File
}

func (r cancelReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.file.Read(p)
}

type versionOutput struct {
	buffer    bytes.Buffer
	truncated bool
}

func (b *versionOutput) Write(p []byte) (int, error) {
	const outputLimit = 4096
	n := min(outputLimit-b.buffer.Len(), len(p))
	b.truncated = b.truncated || n < len(p)
	b.buffer.Write(p[:n])
	return len(p), nil
}

func parseVersion(format string, output []byte) string {
	first, _, _ := strings.Cut(string(output), "\n")
	fields := strings.Fields(first)
	if format == "mihomo" && len(fields) > 2 && fields[0] == "Mihomo" && fields[1] == "Meta" {
		return strings.TrimPrefix(fields[2], "v")
	}
	if format == "singbox" && len(fields) > 2 && fields[0] == "sing-box" && fields[1] == "version" {
		return strings.TrimPrefix(fields[2], "v")
	}
	return ""
}

func run(ctx context.Context, home, executable string, stdout io.Writer, args ...string) error {
	cmd := Command(ctx, home, executable, args...)
	cmd.Stdout = stdout
	return runIsolated(cmd)
}

func Command(ctx context.Context, home, executable string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = home
	cmd.WaitDelay = time.Second
	cmd.Env = []string{
		"HOME=" + home, "USERPROFILE=" + home, "APPDATA=" + home, "LOCALAPPDATA=" + home,
		"TEMP=" + home, "TMP=" + home, "TMPDIR=" + home, "XDG_CONFIG_HOME=" + home,
		"XDG_CACHE_HOME=" + home, "XDG_DATA_HOME=" + home, "XDG_STATE_HOME=" + home,
	}
	return cmd
}
