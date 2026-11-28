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

func TestCoreDependencyDirection(t *testing.T) {
	cmd := exec.Command("go", "list", "-mod=readonly", "-json", "./internal/...")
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
	decoder := json.NewDecoder(strings.NewReader(string(output)))
	for {
		var pkg struct {
			ImportPath string
			Imports    []string
		}
		if err := decoder.Decode(&pkg); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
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
			ioDependency := dependency == "database/sql" || dependency == "net" || strings.HasPrefix(dependency, "net/") && dependency != "net/netip" && dependency != "net/url"
			if !localCore && (!standardLibrary || ioDependency) {
				t.Errorf("%s imports %s across a core layer boundary", pkg.ImportPath, dependency)
			}
		}
	}
}
