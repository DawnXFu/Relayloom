package kernel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"relayloom/internal/application/generation"
)

func TestMain(m *testing.M) {
	args := os.Args[1:]
	switch {
	case slices.Equal(args, []string{"version"}):
		fmt.Println("sing-box version 1.2.3")
		os.Exit(0)
	case slices.Equal(args, []string{"-v"}):
		fmt.Println("Mihomo Meta v1.19.34 windows amd64 with_gvisor")
		os.Exit(0)
	case len(args) == 3 && args[0] == "check" && args[1] == "-c":
		runStub(args[2], filepath.Dir(args[2]), "config.json")
	}
	os.Exit(m.Run())
}

func runStub(path, home, basename string) {
	working, err := os.Getwd()
	if err != nil || working != home || filepath.Join(working, basename) != path {
		os.Exit(2)
	}
	data, err := os.ReadFile(path)
	if err == nil && string(data) == "ok synthetic config" {
		os.Exit(0)
	}
	if string(data) == "wait for cancellation" {
		time.Sleep(30 * time.Second)
	}
	// Real kernel diagnostics may print the entire input.
	fmt.Fprintln(os.Stderr, string(data))
	os.Exit(3)
}

func TestValidationPolicy(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(data)
	digest := hex.EncodeToString(hash[:])
	approved := map[string][]string{digest: {"1.2.3"}}
	cases := []struct {
		name, payload, want string
		binary              BinaryConfig
		timeout             time.Duration
	}{
		{name: "no path", want: "KERNEL_NOT_CONFIGURED"},
		{name: "missing binary", binary: BinaryConfig{Path: filepath.Join(t.TempDir(), "missing.exe"), Approved: approved}, want: "KERNEL_NOT_CONFIGURED"},
		{name: "default closed", binary: BinaryConfig{Path: path}, want: "KERNEL_UNAPPROVED"},
		{name: "wrong digest", binary: BinaryConfig{Path: path, Approved: map[string][]string{hex.EncodeToString(make([]byte, 32)): {"1.2.3"}}}, want: "KERNEL_UNAPPROVED"},
		{name: "wrong version", binary: BinaryConfig{Path: path, Approved: map[string][]string{digest: {"1.2.30"}}}, want: "KERNEL_UNAPPROVED"},
		{name: "sing-box pass", binary: BinaryConfig{Path: path, Approved: approved}, payload: "ok synthetic config"},
		{name: "kernel fails", binary: BinaryConfig{Path: path, Approved: approved}, payload: "REDACT_THIS_SYNTHETIC_CONFIG", want: "KERNEL_VALIDATION_FAILED"},
		{name: "timeout", binary: BinaryConfig{Path: path, Approved: approved}, payload: "wait for cancellation", timeout: 2 * time.Second, want: "KERNEL_VALIDATION_FAILED"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			v := NewValidator(KernelConfig{SingBox: tc.binary, Timeout: tc.timeout})
			v.tempRoot = root
			issues := v.WithApprovedBinary(t.Context(), func(ctx context.Context, home, executable string) error {
				config := filepath.Join(home, "config.json")
				if err := os.WriteFile(config, []byte(tc.payload), 0600); err != nil {
					return err
				}
				return run(ctx, home, executable, nil, "check", "-c", config)
			})
			if tc.want == "" && len(issues) > 0 || tc.want != "" && !slices.Equal(issues, []generation.Diagnostic{{Code: tc.want, Field: "kernel"}}) {
				t.Errorf("expected %q, got %v", tc.want, issues)
			}
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 0 {
				t.Errorf("validation directory leaked: %v %v", entries, err)
			}
		})
	}
}
