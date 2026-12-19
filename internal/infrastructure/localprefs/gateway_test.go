package localprefs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// writeRaw seeds the preference file directly, so a test can describe a file
// this build would never write.
func writeRaw(t *testing.T, dataDir, content string) {
	t.Helper()
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, gatewayFileName), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestGatewayStoreMissingFileIsLoopbackWithoutError(t *testing.T) {
	store := NewGatewayStore(t.TempDir())
	prefs, err := store.Load(context.Background())
	if err != nil {
		t.Fatalf("missing file returned an error: %v", err)
	}
	if prefs.Version != 1 || prefs.Scope != ScopeLoopback {
		t.Fatalf("missing file returned %+v, want loopback version 1", prefs)
	}
}

func TestGatewayStoreRoundTripsAllIPv4(t *testing.T) {
	store := NewGatewayStore(t.TempDir())
	if err := store.Save(context.Background(), GatewayPrefs{Scope: ScopeAllIPv4}); err != nil {
		t.Fatalf("save all_ipv4: %v", err)
	}
	prefs, err := store.Load(context.Background())
	if err != nil {
		t.Fatalf("load all_ipv4: %v", err)
	}
	if prefs.Scope != ScopeAllIPv4 || prefs.Version != 1 {
		t.Fatalf("round trip returned %+v, want all_ipv4 version 1", prefs)
	}
}

func TestGatewayStoreOverwritesExistingFile(t *testing.T) {
	store := NewGatewayStore(t.TempDir())
	ctx := context.Background()
	if err := store.Save(ctx, GatewayPrefs{Scope: ScopeAllIPv4}); err != nil {
		t.Fatalf("save all_ipv4: %v", err)
	}
	if err := store.Save(ctx, GatewayPrefs{Scope: ScopeLoopback}); err != nil {
		t.Fatalf("overwrite with loopback: %v", err)
	}
	prefs, err := store.Load(ctx)
	if err != nil {
		t.Fatalf("load after overwrite: %v", err)
	}
	if prefs.Scope != ScopeLoopback {
		t.Fatalf("overwrite returned %+v, want loopback", prefs)
	}
	content, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if len(content) == 0 {
		t.Fatal("preference file is empty after overwrite")
	}
	// A rejected replace leaves its temporary file behind on some platforms;
	// nothing else may appear in the data directory.
	entries, err := os.ReadDir(filepath.Dir(store.Path()))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("data directory holds %d entries after save, want only the preference file", len(entries))
	}
}

func TestGatewayStoreCorruptedJSONFailsClosed(t *testing.T) {
	dataDir := t.TempDir()
	writeRaw(t, dataDir, `{"version":1,"scope":"all_ipv4"`)
	prefs, err := NewGatewayStore(dataDir).Load(context.Background())
	if err == nil {
		t.Fatal("corrupted file loaded without an error")
	}
	if prefs.Scope != ScopeLoopback {
		t.Fatalf("corrupted file returned scope %q, want loopback", prefs.Scope)
	}
}

func TestGatewayStoreUnknownScopeFailsClosed(t *testing.T) {
	dataDir := t.TempDir()
	writeRaw(t, dataDir, `{"version":1,"scope":"0.0.0.0"}`)
	prefs, err := NewGatewayStore(dataDir).Load(context.Background())
	if !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("unknown scope returned %v, want ErrInvalidScope", err)
	}
	if prefs.Scope != ScopeLoopback {
		t.Fatalf("unknown scope returned %q, want loopback", prefs.Scope)
	}
}

func TestGatewayStoreMissingScopeFailsClosed(t *testing.T) {
	dataDir := t.TempDir()
	writeRaw(t, dataDir, `{"version":1}`)
	prefs, err := NewGatewayStore(dataDir).Load(context.Background())
	if !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("missing scope returned %v, want ErrInvalidScope", err)
	}
	if prefs.Scope != ScopeLoopback {
		t.Fatalf("missing scope returned %q, want loopback", prefs.Scope)
	}
}

func TestGatewayStoreFutureVersionFailsClosed(t *testing.T) {
	dataDir := t.TempDir()
	writeRaw(t, dataDir, `{"version":2,"scope":"all_ipv4"}`)
	prefs, err := NewGatewayStore(dataDir).Load(context.Background())
	if err == nil {
		t.Fatal("future version loaded without an error")
	}
	if prefs.Scope != ScopeLoopback {
		t.Fatalf("future version returned %q, want loopback", prefs.Scope)
	}
}

func TestGatewayStoreRejectsInvalidScopeWithoutOverwriting(t *testing.T) {
	store := NewGatewayStore(t.TempDir())
	ctx := context.Background()
	if err := store.Save(ctx, GatewayPrefs{Scope: ScopeAllIPv4}); err != nil {
		t.Fatalf("save all_ipv4: %v", err)
	}
	if err := store.Save(ctx, GatewayPrefs{Scope: "0.0.0.0"}); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("invalid scope returned %v, want ErrInvalidScope", err)
	}
	prefs, err := store.Load(ctx)
	if err != nil {
		t.Fatalf("load after rejected save: %v", err)
	}
	if prefs.Scope != ScopeAllIPv4 {
		t.Fatalf("rejected save changed the stored scope to %q, want all_ipv4", prefs.Scope)
	}
}

func TestGatewayStoreCancelledContextDoesNothing(t *testing.T) {
	dataDir := t.TempDir()
	store := NewGatewayStore(dataDir)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := store.Save(ctx, GatewayPrefs{Scope: ScopeAllIPv4}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled save returned %v, want context.Canceled", err)
	}
	if _, err := os.Stat(store.Path()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled save wrote a file: %v", err)
	}
	if _, err := store.Load(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled load returned %v, want context.Canceled", err)
	}
}

func TestGatewayStoreConcurrentAccess(t *testing.T) {
	store := NewGatewayStore(t.TempDir())
	ctx := context.Background()
	var wait sync.WaitGroup
	for index := range 8 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			scope := ScopeLoopback
			if index%2 == 1 {
				scope = ScopeAllIPv4
			}
			if err := store.Save(ctx, GatewayPrefs{Scope: scope}); err != nil {
				t.Errorf("concurrent save: %v", err)
				return
			}
			if _, err := store.Load(ctx); err != nil {
				t.Errorf("concurrent load: %v", err)
			}
		}()
	}
	wait.Wait()
	prefs, err := store.Load(ctx)
	if err != nil {
		t.Fatalf("load after concurrent saves: %v", err)
	}
	if prefs.Scope != ScopeLoopback && prefs.Scope != ScopeAllIPv4 {
		t.Fatalf("concurrent saves stored %q", prefs.Scope)
	}
}

func TestGatewayStoreRoundTripsInterfaceScopeAndFailsClosedOnDowngrade(t *testing.T) {
	ctx := context.Background()
	store := NewGatewayStore(t.TempDir())
	if err := store.Save(ctx, GatewayPrefs{Scope: ScopeInterface, Host: "10.66.66.4"}); err != nil {
		t.Fatalf("save interface scope: %v", err)
	}
	prefs, err := store.Load(ctx)
	if err != nil {
		t.Fatalf("load interface scope: %v", err)
	}
	if prefs.Scope != ScopeInterface || prefs.Host != "10.66.66.4" {
		t.Fatalf("round trip returned %+v, want interface + 10.66.66.4", prefs)
	}
	// v0.1.0 only accepts "loopback" and "all_ipv4", so persisting "interface"
	// guarantees a downgrade fails closed to loopback instead of widening to 0.0.0.0.
	if prefs.Scope == ScopeAllIPv4 {
		t.Fatal("single-NIC preference must not reuse all_ipv4")
	}

	// ScopeInterface requires a concrete external IPv4 host (rejects empty, TUN, broadcast, loopback).
	for _, bad := range []string{"", "0.0.0.0", "127.0.0.1", "169.254.1.2", "198.18.0.1", "255.255.255.255", "::1", "not-an-ip"} {
		if err := store.Save(ctx, GatewayPrefs{Scope: ScopeInterface, Host: bad}); !errors.Is(err, ErrInvalidHost) {
			t.Fatalf("Save(interface, host=%q) = %v, want ErrInvalidHost", bad, err)
		}
	}
	for _, raw := range []string{
		`{"version":1,"scope":"interface"}`,
		`{"version":1,"scope":"interface","host":"127.0.0.1"}`,
		`{"version":1,"scope":"interface","host":"198.18.0.1"}`,
	} {
		corruptDir := t.TempDir()
		writeRaw(t, corruptDir, raw)
		loaded, err := NewGatewayStore(corruptDir).Load(ctx)
		if !errors.Is(err, ErrInvalidHost) {
			t.Fatalf("corrupt %s returned %v, want ErrInvalidHost", raw, err)
		}
		if loaded.Scope != ScopeLoopback || loaded.Host != "" {
			t.Fatalf("corrupt %s did not fail closed: %+v", raw, loaded)
		}
	}
}
