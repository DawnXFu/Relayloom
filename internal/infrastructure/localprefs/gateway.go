// Package localprefs persists machine-local preferences that must not travel
// with a workspace database. A restored workspace backup therefore never
// carries another machine's exposure settings; the local file decides what
// this machine does on its own network.
package localprefs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"relayloom/internal/domain/netaddr"
)

const (
	// ScopeLoopback keeps the delivery listener on 127.0.0.1 only, which is the
	// safe default for every machine.
	ScopeLoopback = "loopback"
	// ScopeAllIPv4 binds the same port on 0.0.0.0 for a legacy wildcard
	// deployment. Kept readable for v0.1.0 compatibility.
	ScopeAllIPv4 = "all_ipv4"
	// ScopeInterface binds one chosen IPv4 network adapter alongside 127.0.0.1.
	// Older builds (v0.1.0) do not recognize this scope and therefore fail
	// closed to loopback instead of silently widening exposure to 0.0.0.0.
	ScopeInterface = "interface"

	// gatewayFileName is the machine-local file inside the data directory. It
	// lives next to the workspace database, not inside it.
	gatewayFileName = "gateway-local.json"
	// gatewayVersion is the only schema version this build writes. A higher
	// version in the file comes from a newer build whose scope semantics may
	// differ, so it fails closed instead of being guessed at.
	gatewayVersion = 1
)

// ErrInvalidScope reports a scope value that is not loopback, all_ipv4, or
// interface. Load returns it while still handing back the safe default, so a
// caller can log the corruption and keep serving on loopback.
var ErrInvalidScope = errors.New("localprefs: invalid gateway scope")

// ErrInvalidHost reports a persisted external bind host that is not an empty
// string or a concrete non-loopback IPv4 address.
var ErrInvalidHost = errors.New("localprefs: invalid gateway host")

// GatewayPrefs is the machine-local part of the subscription gateway setting.
type GatewayPrefs struct {
	Version int    `json:"version"`
	Scope   string `json:"scope"`
	Host    string `json:"host,omitempty"`
}

// DefaultGatewayPrefs is the loopback-only preference a missing or unreadable
// file falls back to.
func DefaultGatewayPrefs() GatewayPrefs {
	return GatewayPrefs{Version: gatewayVersion, Scope: ScopeLoopback}
}

// Store reads and writes the gateway preference file in one data directory.
// The zero value is not usable; call NewGatewayStore. A Store is safe for
// concurrent use.
type Store struct {
	dir string
	mu  sync.Mutex
}

// NewGatewayStore returns a store backed by dataDir/gateway-local.json.
func NewGatewayStore(dataDir string) *Store {
	return &Store{dir: dataDir}
}

// Path is the absolute or relative location of the preference file.
func (s *Store) Path() string {
	return filepath.Join(s.dir, gatewayFileName)
}

// Load returns the stored preference. A missing file is not an error: it means
// this machine never opted in, so the loopback default is returned. A file that
// cannot be decoded, names an unsupported version or carries an unknown scope
// also returns the loopback default, together with the error, so the caller can
// log the failure and stay closed.
func (s *Store) Load(ctx context.Context) (GatewayPrefs, error) {
	if err := ctx.Err(); err != nil {
		return DefaultGatewayPrefs(), err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	content, err := os.ReadFile(filepath.Join(s.dir, gatewayFileName))
	if errors.Is(err, os.ErrNotExist) {
		return DefaultGatewayPrefs(), nil
	}
	if err != nil {
		return DefaultGatewayPrefs(), fmt.Errorf("localprefs: read gateway preferences: %w", err)
	}
	var prefs GatewayPrefs
	if err := json.Unmarshal(content, &prefs); err != nil {
		return DefaultGatewayPrefs(), fmt.Errorf("localprefs: decode gateway preferences: %w", err)
	}
	if prefs.Version > gatewayVersion {
		return DefaultGatewayPrefs(), fmt.Errorf("localprefs: unsupported gateway preferences version %d", prefs.Version)
	}
	if err := validatePrefs(prefs); err != nil {
		return DefaultGatewayPrefs(), err
	}
	prefs.Host = strings.TrimSpace(prefs.Host)
	prefs.Version = gatewayVersion
	return prefs, nil
}

// Save validates and stores the preference through a synced temporary file in
// the same directory, so a crash never leaves a half-written file and a reader
// never sees one. An existing file is replaced in place, which works on
// Windows because os.Rename uses MoveFileExW with MOVEFILE_REPLACE_EXISTING.
func (s *Store) Save(ctx context.Context, prefs GatewayPrefs) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validatePrefs(prefs); err != nil {
		return err
	}
	prefs.Host = strings.TrimSpace(prefs.Host)
	prefs.Version = gatewayVersion
	content, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return fmt.Errorf("localprefs: encode gateway preferences: %w", err)
	}
	content = append(content, '\n')
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.replace(content)
}

// replace writes content to a temporary file and moves it onto the preference
// path. The caller holds the lock.
func (s *Store) replace(content []byte) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return fmt.Errorf("localprefs: create data directory: %w", err)
	}
	temporary, err := os.CreateTemp(s.dir, gatewayFileName+".tmp-*")
	if err != nil {
		return fmt.Errorf("localprefs: create temporary file: %w", err)
	}
	name := temporary.Name()
	// The temporary file is gone after a successful rename; on every failure it
	// is removed so a rejected save leaves no residue behind.
	defer func() {
		_ = os.Remove(name)
	}()
	if _, err := temporary.Write(content); err != nil {
		return errors.Join(fmt.Errorf("localprefs: write gateway preferences: %w", err), temporary.Close())
	}
	if err := temporary.Sync(); err != nil {
		return errors.Join(fmt.Errorf("localprefs: sync gateway preferences: %w", err), temporary.Close())
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("localprefs: close gateway preferences: %w", err)
	}
	if err := os.Rename(name, filepath.Join(s.dir, gatewayFileName)); err != nil {
		return fmt.Errorf("localprefs: replace gateway preferences: %w", err)
	}
	return nil
}

func validateScope(scope string) error {
	switch scope {
	case ScopeLoopback, ScopeAllIPv4, ScopeInterface:
		return nil
	}
	return fmt.Errorf("%w: %q", ErrInvalidScope, scope)
}

func validatePrefs(prefs GatewayPrefs) error {
	if err := validateScope(prefs.Scope); err != nil {
		return err
	}
	trimmed := strings.TrimSpace(prefs.Host)
	if prefs.Scope == ScopeInterface {
		if !netaddr.IsConcreteExternalIPv4(trimmed) {
			return fmt.Errorf("%w: %q", ErrInvalidHost, prefs.Host)
		}
		return nil
	}
	if trimmed != "" && !netaddr.IsConcreteExternalIPv4(trimmed) {
		return fmt.Errorf("%w: %q", ErrInvalidHost, prefs.Host)
	}
	return nil
}
