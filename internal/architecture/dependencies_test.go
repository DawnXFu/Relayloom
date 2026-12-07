package architecture_test

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// listedPackage is the part of `go list -json` these tests read: the package
// path and the packages its production files import.
type listedPackage struct {
	ImportPath string
	Imports    []string
}

// listPackages asks the Go tool for the given package patterns. Test files are
// not part of Imports, so a test helper may reach for a package a production
// file must not.
func listPackages(t *testing.T, patterns ...string) []listedPackage {
	t.Helper()
	if len(patterns) == 0 {
		patterns = []string{"./internal/..."}
	}
	args := append([]string{"list", "-mod=readonly", "-json"}, patterns...)
	cmd := exec.Command("go", args...)
	cmd.Dir = "../.."
	cmd.Env = append(os.Environ(), "GOTMPDIR="+t.TempDir())
	output, err := cmd.Output()
	if err != nil {
		var failure *exec.ExitError
		if errors.As(err, &failure) {
			t.Fatalf("go list: %v: %s", err, failure.Stderr)
		}
		t.Fatal(err)
	}
	var packages []listedPackage
	decoder := json.NewDecoder(strings.NewReader(string(output)))
	for {
		var pkg listedPackage
		if err := decoder.Decode(&pkg); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		packages = append(packages, pkg)
	}
	return packages
}

// TestApplicationAvoidsHostFrameworks keeps the reusable backend free of the
// Wails transport and of the host packages that would drag a desktop runtime
// into a headless assembly. TestCoreDependencyDirection already forbids the
// local layers; this pins the external framework too, so a future host can
// assemble the use cases without importing the Windows application shell.
func TestApplicationAvoidsHostFrameworks(t *testing.T) {
	forbidden := []string{
		"github.com/wailsapp/",
		"relayloom/internal/desktop",
		"relayloom/internal/infrastructure",
		"relayloom/internal/adapters",
	}
	for _, pkg := range listPackages(t) {
		if !strings.HasPrefix(pkg.ImportPath, "relayloom/internal/application") {
			continue
		}
		for _, dependency := range pkg.Imports {
			for _, prefix := range forbidden {
				if strings.HasPrefix(dependency, prefix) {
					t.Errorf("%s imports %s, but the reusable backend must assemble without a host", pkg.ImportPath, dependency)
				}
			}
		}
	}
}

// TestCoreDependencyDirection keeps domain and application free of I/O: they
// may reach only each other and the pure standard library. os, os/exec and
// io/fs are I/O packages even though they are not in the net/database families,
// so they are forbidden alongside database/sql and the non-address parts of net.
func TestCoreDependencyDirection(t *testing.T) {
	ioPackages := map[string]bool{
		"database/sql": true,
		"os":           true,
		"os/exec":      true,
		"io/fs":        true,
	}
	for _, pkg := range listPackages(t) {
		isDomain := strings.HasPrefix(pkg.ImportPath, "relayloom/internal/domain/") || pkg.ImportPath == "relayloom/internal/domain"
		isApplication := strings.HasPrefix(pkg.ImportPath, "relayloom/internal/application/") || pkg.ImportPath == "relayloom/internal/application"
		if !isDomain && !isApplication {
			continue
		}
		for _, dependency := range pkg.Imports {
			first, _, _ := strings.Cut(dependency, "/")
			localCore := dependency == "relayloom/internal/domain" || strings.HasPrefix(dependency, "relayloom/internal/domain/") ||
				isApplication && (dependency == "relayloom/internal/application" || strings.HasPrefix(dependency, "relayloom/internal/application/"))
			standardLibrary := first != "relayloom" && !strings.Contains(first, ".")
			ioDependency := ioPackages[dependency] ||
				dependency == "net" || strings.HasPrefix(dependency, "net/") && dependency != "net/netip" && dependency != "net/url"
			if !localCore && (!standardLibrary || ioDependency) {
				t.Errorf("%s imports %s across a core layer boundary", pkg.ImportPath, dependency)
			}
		}
	}
}

// adapterPeerImports is the explicit allow-list for adapter-to-adapter calls.
// The probe adapter is the only one that compiles both target formats, and
// every target compiler shares the target/shared naming and resolution
// primitives. Every other cross-adapter import is a layering violation.
var adapterPeerImports = map[string]map[string]bool{
	"relayloom/internal/adapters/probe": {
		"relayloom/internal/adapters/target/mihomo":  true,
		"relayloom/internal/adapters/target/singbox": true,
	},
	"relayloom/internal/adapters/target/mihomo":  {"relayloom/internal/adapters/target/shared": true},
	"relayloom/internal/adapters/target/singbox": {"relayloom/internal/adapters/target/shared": true},
	"relayloom/internal/adapters/target/uri":     {"relayloom/internal/adapters/target/shared": true},
}

// TestAdaptersUseInjectedPorts pins the adapter boundary: adapters receive
// infrastructure through injected ports, never build on desktop, and do not
// call each other except through the allow-listed peers above.
func TestAdaptersUseInjectedPorts(t *testing.T) {
	for _, pkg := range listPackages(t) {
		if !strings.HasPrefix(pkg.ImportPath, "relayloom/internal/adapters") {
			continue
		}
		for _, dependency := range pkg.Imports {
			if strings.HasPrefix(dependency, "relayloom/internal/infrastructure") {
				t.Errorf("%s imports %s, but adapters receive infrastructure through an injected port", pkg.ImportPath, dependency)
			}
			if strings.HasPrefix(dependency, "relayloom/internal/desktop") {
				t.Errorf("%s imports %s, but adapters must not depend on the desktop transport", pkg.ImportPath, dependency)
			}
			if strings.HasPrefix(dependency, "relayloom/internal/adapters/") && dependency != pkg.ImportPath {
				if !adapterPeerImports[pkg.ImportPath][dependency] {
					t.Errorf("%s imports %s, a cross-adapter dependency outside the allow-list", pkg.ImportPath, dependency)
				}
			}
		}
	}
}

// TestInfrastructureDoesNotDependOnOuterLayers keeps infrastructure below the
// application and desktop layers. A repository implements domain behaviour; it
// never coordinates use cases or touches the Wails transport.
func TestInfrastructureDoesNotDependOnOuterLayers(t *testing.T) {
	for _, pkg := range listPackages(t) {
		if !strings.HasPrefix(pkg.ImportPath, "relayloom/internal/infrastructure") {
			continue
		}
		for _, dependency := range pkg.Imports {
			if strings.HasPrefix(dependency, "relayloom/internal/desktop") ||
				dependency == "relayloom/internal/application" ||
				strings.HasPrefix(dependency, "relayloom/internal/application/") {
				t.Errorf("%s imports %s, but infrastructure must not depend on an outer layer", pkg.ImportPath, dependency)
			}
		}
	}
}

// goEnvWithoutTargetFlags copies the environment without the variables this
// test sets itself, so a host value cannot leak into a candidate target.
func goEnvWithoutTargetFlags() []string {
	blocked := map[string]bool{"GOOS": true, "GOARCH": true, "CGO_ENABLED": true, "GOFLAGS": true}
	env := make([]string, 0, len(os.Environ()))
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if !blocked[name] {
			env = append(env, entry)
		}
	}
	return env
}

// TestReusableBackendCompilesForCandidateHosts pins the reusable backend
// boundary: the domain, the use cases, the adapters and the SQLite repository
// must build with no Windows host present, so a future Linux, macOS or Android
// host can assemble them unchanged. The desktop package is Windows-only, so a
// successful build is the independent-assembly check the entry point needs;
// compiling proves the package dependencies are portable, it is not a native
// run.
func TestReusableBackendCompilesForCandidateHosts(t *testing.T) {
	targets := []struct {
		goos   string
		goarch string
	}{
		{"linux", "amd64"},
		{"darwin", "arm64"},
		{"android", "arm64"},
	}
	for _, target := range targets {
		t.Run(target.goos+"_"+target.goarch, func(t *testing.T) {
			t.Parallel()
			cmd := exec.Command("go", "build", "-mod=readonly",
				"./internal/domain/...", "./internal/application/...", "./internal/adapters/...",
				"./internal/infrastructure/sqlite")
			cmd.Dir = "../.."
			cmd.Env = append(goEnvWithoutTargetFlags(),
				"GOOS="+target.goos,
				"GOARCH="+target.goarch,
				"CGO_ENABLED=0",
				"GOTMPDIR="+t.TempDir(),
			)
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("go build %s/%s: %v\n%s", target.goos, target.goarch, err, output)
			}
		})
	}
}

// TestDesktopUsesInfrastructurePorts pins the transport boundary: the desktop
// layer owns no socket, child process or file descriptor opened by hand. Those
// live behind internal/infrastructure so a test can replace them.
func TestDesktopUsesInfrastructurePorts(t *testing.T) {
	systemPackages := map[string]bool{
		"database/sql":             true,
		"net/http":                 true,
		"os/exec":                  true,
		"unsafe":                   true,
		"golang.org/x/sys/windows": true,
	}
	for _, pkg := range listPackages(t) {
		if !strings.HasPrefix(pkg.ImportPath, "relayloom/internal/desktop") {
			continue
		}
		for _, dependency := range pkg.Imports {
			if systemPackages[dependency] {
				t.Errorf("%s imports %s, but the desktop transport calls infrastructure ports instead", pkg.ImportPath, dependency)
			}
		}
	}
}

// TestCommandUsesDesktopHost keeps cmd/relayloom on the assembled host entry
// point: it must not reach into infrastructure/sqlite or infrastructure/kernel
// itself, so the assembly stays in internal/desktop.
func TestCommandUsesDesktopHost(t *testing.T) {
	for _, pkg := range listPackages(t, "./cmd/relayloom") {
		for _, dependency := range pkg.Imports {
			if strings.HasPrefix(dependency, "relayloom/internal/infrastructure/") {
				t.Errorf("%s imports %s, but the command must assemble through internal/desktop", pkg.ImportPath, dependency)
			}
		}
	}
}
