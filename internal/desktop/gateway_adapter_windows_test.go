package desktop

import (
	"context"
	"sync"
	"testing"

	"relayloom/internal/application/gateway"
	deliveryserver "relayloom/internal/infrastructure/delivery"
	"relayloom/internal/infrastructure/localprefs"
)

// The fakes below stand in for the host's socket, port source and preference
// store, so a desktop test can drive the subscription scopes without opening a
// socket — in particular without ever binding 0.0.0.0 — and without writing a
// machine-local file.

// fakeGatewayListener records every scope the gateway asked for and answers with
// the failure a test injects.
type fakeGatewayListener struct {
	mu        sync.Mutex
	binds     []gateway.BindSpec
	drains    int
	shutdowns int
	fail      func(gateway.BindSpec) *gateway.BindError
}

func (f *fakeGatewayListener) Bind(spec gateway.BindSpec, _ func(gateway.StopKind)) *gateway.BindError {
	f.mu.Lock()
	f.binds = append(f.binds, spec)
	fail := f.fail
	f.mu.Unlock()
	if fail != nil {
		return fail(spec)
	}
	return nil
}

func (f *fakeGatewayListener) Drain(context.Context) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.drains++
}

func (f *fakeGatewayListener) Shutdown() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shutdowns++
}

// bindSpecs returns the scopes the gateway asked to serve, in order.
func (f *fakeGatewayListener) bindSpecs() []gateway.BindSpec {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]gateway.BindSpec(nil), f.binds...)
}

// lastBind returns the most recent bind request, or a zero spec when none
// happened.
func (f *fakeGatewayListener) lastBind() gateway.BindSpec {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.binds) == 0 {
		return gateway.BindSpec{}
	}
	return f.binds[len(f.binds)-1]
}

func (f *fakeGatewayListener) drainCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.drains
}

// fakeGatewayPort answers the port question from memory, so a test moves the
// configured port without touching the settings row.
type fakeGatewayPort struct {
	mu   sync.Mutex
	port int
	err  error
}

func (f *fakeGatewayPort) SubscriptionPort(context.Context) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.port, f.err
}

func (f *fakeGatewayPort) setPort(port int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.port = port
}

func (f *fakeGatewayPort) currentPort() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.port
}

// fakeGatewayPolicyStore keeps the machine-local scope in memory and records
// every save, so a test can assert what the user asked for was persisted.
type fakeGatewayPolicyStore struct {
	mu    sync.Mutex
	scope gateway.BindScope
	host  string
	saves []gateway.BindScope
	err   error
}

func (f *fakeGatewayPolicyStore) Load(context.Context) (gateway.Policy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return gateway.Policy{Scope: f.scope, Host: f.host}, f.err
}

func (f *fakeGatewayPolicyStore) Save(_ context.Context, policy gateway.Policy) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saves = append(f.saves, policy.Scope)
	if f.err != nil {
		return f.err
	}
	f.scope = policy.Scope
	f.host = policy.Host
	return nil
}

func (f *fakeGatewayPolicyStore) currentScope() gateway.BindScope {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.scope
}

func (f *fakeGatewayPolicyStore) savedScopes() []gateway.BindScope {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]gateway.BindScope(nil), f.saves...)
}

// useGateway replaces the service's gateway with one running over the given
// listener, port source and store. Tests use it to keep every socket and every
// machine-local file out of the run; production assembles the same state
// machine from newConfigService.
func useGateway(t *testing.T, service *ConfigService, listener gateway.Listener, ports gateway.PortReader, store gateway.PolicyStore) *gateway.Manager {
	t.Helper()
	manager := gateway.NewManagerWithOptions(
		listener,
		ports,
		store,
		gateway.WithInterfaceLister(gatewayInterfaceListerAdapter{list: service.rawInterfaces}),
		gateway.WithObserver(gatewayObserver{workspace: service.workspace, notify: service.notifyTrayState}),
	)
	service.gateway = manager
	return manager
}

// prepareForTest keeps the real delivery listener but swaps the machine-local
// preference store for an in-memory one, so a test that binds loopback never
// writes gateway-local.json next to the source tree.
func (s *ConfigService) prepareForTest(t *testing.T) {
	t.Helper()
	useGateway(t, s, gatewayListenerAdapter{server: s.subscriptions},
		gatewayPortReaderAdapter{workspace: s.workspace.workspace},
		&fakeGatewayPolicyStore{scope: gateway.ScopeLoopback})
}

// TestGatewayBindOptionsMapsScopesNoSocketOpened pins the address each scope
// resolves to. The wildcard address is asserted on the options, never bound: a
// test that opened 0.0.0.0 would raise a firewall prompt on the machine running
// it.
func TestGatewayBindOptionsMapsScopesNoSocketOpened(t *testing.T) {
	cases := []struct {
		name     string
		spec     gateway.BindSpec
		host     string
		external bool
	}{
		{"loopback", gateway.BindSpec{Scope: gateway.ScopeLoopback, Port: 27891}, "127.0.0.1", false},
		{"all ipv4", gateway.BindSpec{Scope: gateway.ScopeAllIPv4, Port: 27891}, "0.0.0.0", true},
		{"single interface", gateway.BindSpec{Scope: gateway.ScopeInterface, Host: "10.66.66.4", Port: 27891}, "10.66.66.4", true},
		{"interface without host fails closed", gateway.BindSpec{Scope: gateway.ScopeInterface, Port: 27891}, "127.0.0.1", false},
		{"interface with loopback fails closed", gateway.BindSpec{Scope: gateway.ScopeInterface, Host: "127.0.0.1", Port: 27891}, "127.0.0.1", false},
		{"unknown scope fails closed", gateway.BindSpec{Scope: "everywhere", Port: 27891}, "127.0.0.1", false},
		{"empty scope fails closed", gateway.BindSpec{Port: 27891}, "127.0.0.1", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			options := gatewayBindOptions(tc.spec)
			if options.Host != tc.host || options.External != tc.external || options.Port != tc.spec.Port {
				t.Fatalf("options = %+v, want host %q external %v port %d", options, tc.host, tc.external, tc.spec.Port)
			}
		})
	}
}

// TestGatewayBindErrorMapsDeliveryFailures pins the translation the window
// branches on: a conflict names the port and its owner, a refused external bind
// is denied, and a closed server is a lost race against shutdown rather than an
// unavailable address.
func TestGatewayBindErrorMapsDeliveryFailures(t *testing.T) {
	cases := []struct {
		name  string
		err   error
		kind  gateway.BindErrorKind
		owner string
		port  int
		code  string
	}{
		{"conflict", deliveryserver.ErrPortConflict, gateway.ErrKindConflict, "", 27891, "SUBSCRIPTION_PORT_CONFLICT"},
		{"conflict with owner", &deliveryserver.ConflictError{Port: 27892, Owner: "other.exe (PID 7)"}, gateway.ErrKindConflict, "other.exe (PID 7)", 27892, "SUBSCRIPTION_PORT_CONFLICT"},
		{"denied", deliveryserver.ErrPortDenied, gateway.ErrKindDenied, "", 27891, "SUBSCRIPTION_PORT_DENIED"},
		{"closed", deliveryserver.ErrServerClosed, gateway.ErrKindClosed, "", 27891, "DELIVERY_UNAVAILABLE"},
		{"unavailable", context.DeadlineExceeded, gateway.ErrKindUnavailable, "", 27891, "DELIVERY_UNAVAILABLE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			failure := gatewayBindError(tc.err, 27891)
			if failure.Kind != tc.kind || failure.Owner != tc.owner || failure.Port != tc.port {
				t.Fatalf("failure = %+v, want kind %q owner %q port %d", failure, tc.kind, tc.owner, tc.port)
			}
			if failure.Cause == nil {
				t.Fatal("the platform error was dropped")
			}
			if code := subscriptionIssueFor(failure); code != tc.code {
				t.Fatalf("diagnostic code = %q, want %q", code, tc.code)
			}
		})
	}
}

// TestGatewayPolicyStoreNeedsADataDirectory keeps the machine-local file honest:
// a host without an application data directory fails the write instead of
// dropping gateway-local.json into whatever directory the process started in,
// and a load failure still resolves to loopback.
func TestGatewayPolicyStoreNeedsADataDirectory(t *testing.T) {
	store := gatewayPolicyStoreAdapter{store: nil, dataDir: ""}
	policy, err := store.Load(t.Context())
	if err == nil || policy.Scope != gateway.ScopeLoopback {
		t.Fatalf("load without a data directory = %+v, %v; want a loopback policy and an error", policy, err)
	}
	if err := store.Save(t.Context(), gateway.Policy{Scope: gateway.ScopeAllIPv4}); err == nil {
		t.Fatal("save without a data directory was accepted")
	}

	dir := t.TempDir()
	persisted := gatewayPolicyStoreAdapter{store: localprefs.NewGatewayStore(dir), dataDir: dir}
	if err := persisted.Save(t.Context(), gateway.Policy{Scope: gateway.ScopeInterface, Host: "10.66.66.4"}); err != nil {
		t.Fatal(err)
	}
	policy, err = persisted.Load(t.Context())
	if err != nil || policy.Scope != gateway.ScopeInterface || policy.Host != "10.66.66.4" {
		t.Fatalf("round trip = %+v, %v", policy, err)
	}
}

// TestGatewayObserverRendersEveryTransition covers the three surfaces one
// transition touches: an activity row the user can act on, the tray state and
// the window event. Suspending and closing are deliberate steps of a restore or
// a quit, so they add no log row.
func TestGatewayObserverRendersEveryTransition(t *testing.T) {
	workspace := &WorkspaceService{}
	var tray []TrayState
	observer := gatewayObserver{workspace: workspace, notify: func(state TrayState) { tray = append(tray, state) }}
	entries := func() []ActivityLogEntry {
		workspace.activity.mu.Lock()
		defer workspace.activity.mu.Unlock()
		return append([]ActivityLogEntry(nil), workspace.activity.entries...)
	}

	observer.OnGatewayEvent(gateway.Event{Kind: gateway.EventStarted, Seq: "3", Snapshot: gateway.Snapshot{
		Active: true, Listening: true, DesiredScope: gateway.ScopeLoopback, ActualScope: gateway.ScopeLoopback, Port: 27891, ConfiguredPort: 27891,
	}})
	started := entries()
	if len(started) != 1 || started[0].Level != "info" || started[0].TitleKey != "activity.subscription.started" ||
		started[0].Params["port"] != "27891" {
		t.Fatalf("started entry = %+v", started)
	}
	if len(tray) != 1 || !tray[0].Listening || tray[0].Port != 27891 || tray[0].ExternalAccess {
		t.Fatalf("tray after start = %+v", tray)
	}

	observer.OnGatewayEvent(gateway.Event{Kind: gateway.EventRebound, Snapshot: gateway.Snapshot{
		Active: true, Listening: true, DesiredScope: gateway.ScopeInterface, ActualScope: gateway.ScopeInterface, DesiredHost: "10.66.66.4", ActualHost: "10.66.66.4", Port: 27892, ConfiguredPort: 27892,
	}})
	if len(entries()) != 2 {
		t.Fatalf("rebound added %d entries, want 2 in total", len(entries()))
	}
	if last := tray[len(tray)-1]; !last.ExternalAccess || last.Port != 27892 || last.BindHost != "10.66.66.4" {
		t.Fatalf("tray after rebind = %+v", last)
	}

	observer.OnGatewayEvent(gateway.Event{
		Kind:     gateway.EventFallback,
		Snapshot: gateway.Snapshot{Active: true, Listening: true, DesiredScope: gateway.ScopeAllIPv4, ActualScope: gateway.ScopeLoopback, Port: 27892, ConfiguredPort: 27892, Issue: &gateway.BindError{Kind: gateway.ErrKindConflict, Port: 27892, Owner: "other.exe (PID 7)"}},
		Error:    &gateway.BindError{Kind: gateway.ErrKindConflict, Port: 27892, Owner: "other.exe (PID 7)"},
	})
	fallback := entries()[len(entries())-1]
	if fallback.Level != "warning" || fallback.Code != "SUBSCRIPTION_PORT_CONFLICT" || fallback.DetailKey != "activity.subscription.startFailedOwner" ||
		fallback.Params["owner"] != "other.exe (PID 7)" {
		t.Fatalf("fallback entry = %+v", fallback)
	}
	if last := tray[len(tray)-1]; !last.Listening || last.ExternalAccess {
		t.Fatalf("tray after fallback = %+v", last)
	}

	observer.OnGatewayEvent(gateway.Event{
		Kind:     gateway.EventFailed,
		Snapshot: gateway.Snapshot{Active: true, DesiredScope: gateway.ScopeLoopback, ConfiguredPort: 27893, Issue: &gateway.BindError{Kind: gateway.ErrKindDenied, Port: 27893}},
		Error:    &gateway.BindError{Kind: gateway.ErrKindDenied, Port: 27893},
	})
	failed := entries()[len(entries())-1]
	if failed.Code != "SUBSCRIPTION_PORT_DENIED" || failed.DetailKey != "activity.subscription.startFailedDetail" {
		t.Fatalf("failed entry = %+v", failed)
	}
	if last := tray[len(tray)-1]; last.Listening || last.Port != 27893 {
		t.Fatalf("tray after a failed bind = %+v", last)
	}

	observer.OnGatewayEvent(gateway.Event{Kind: gateway.EventStopped, Snapshot: gateway.Snapshot{
		Active: true, DesiredScope: gateway.ScopeLoopback, ConfiguredPort: 27893, Issue: &gateway.BindError{Kind: gateway.ErrKindUnavailable, Port: 27893},
	}})
	stopped := entries()[len(entries())-1]
	if stopped.Level != "warning" || stopped.TitleKey != "activity.subscription.stopped" || stopped.Code != "DELIVERY_UNAVAILABLE" {
		t.Fatalf("stopped entry = %+v", stopped)
	}

	before := len(entries())
	observer.OnGatewayEvent(gateway.Event{Kind: gateway.EventSuspended, Snapshot: gateway.Snapshot{DesiredScope: gateway.ScopeLoopback, ConfiguredPort: 27893}})
	observer.OnGatewayEvent(gateway.Event{Kind: gateway.EventClosed, Snapshot: gateway.Snapshot{DesiredScope: gateway.ScopeLoopback, ConfiguredPort: 27893}})
	if len(entries()) != before {
		t.Fatalf("suspended or closed added %d entries, want 0", len(entries())-before)
	}
}

// TestStatusFromSnapshotKeepsTheBackwardCompatiblePair pins the fields every
// existing page reads. State stays "enabled" whenever the gateway serves and
// Port is the port it really serves; a failed bind still reports the configured
// port so the settings page can offer a retry on it.
func TestStatusFromSnapshotKeepsTheBackwardCompatiblePair(t *testing.T) {
	listening := statusFromSnapshot(gateway.Snapshot{
		Active: true, Listening: true, DesiredScope: gateway.ScopeLoopback, ActualScope: gateway.ScopeLoopback, Port: 27891, ConfiguredPort: 27891,
	})
	if listening.State != "enabled" || listening.Port != 27891 || listening.ConfiguredPort != 27891 ||
		listening.DesiredScope != "loopback" || listening.ActualScope != "loopback" || listening.Diagnostic != nil {
		t.Fatalf("listening status = %+v", listening)
	}

	fallback := statusFromSnapshot(gateway.Snapshot{
		Active: true, Listening: true, DesiredScope: gateway.ScopeAllIPv4, ActualScope: gateway.ScopeLoopback, Port: 27891, ConfiguredPort: 27891,
		Issue: &gateway.BindError{Kind: gateway.ErrKindDenied, Port: 27891},
	})
	if fallback.State != "enabled" || fallback.ActualScope != "loopback" || fallback.DesiredScope != "all_ipv4" {
		t.Fatalf("fallback status = %+v", fallback)
	}
	if fallback.Diagnostic == nil || fallback.Diagnostic.Severity != "warning" || fallback.Diagnostic.Code != "SUBSCRIPTION_PORT_DENIED" ||
		fallback.Diagnostic.FieldPath != "subscriptionPort" {
		t.Fatalf("fallback diagnostic = %+v", fallback.Diagnostic)
	}

	offline := statusFromSnapshot(gateway.Snapshot{
		Active: true, DesiredScope: gateway.ScopeLoopback, ConfiguredPort: 27893,
		Issue: &gateway.BindError{Kind: gateway.ErrKindConflict, Port: 27893, Owner: "other.exe (PID 7)"},
	})
	if offline.State != "unavailable" || offline.Port != 27893 || offline.ConfiguredPort != 27893 || offline.ActualScope != "" {
		t.Fatalf("offline status = %+v", offline)
	}
	if offline.Diagnostic == nil || offline.Diagnostic.Severity != "error" || offline.Diagnostic.Code != "SUBSCRIPTION_PORT_CONFLICT" {
		t.Fatalf("offline diagnostic = %+v", offline.Diagnostic)
	}

	unsaved := statusFromSnapshot(gateway.Snapshot{DesiredScope: gateway.ScopeLoopback, Warning: gateway.WarningPolicyNotSaved})
	if unsaved.Warning != string(gateway.WarningPolicyNotSaved) {
		t.Fatalf("warning = %q, want %q", unsaved.Warning, gateway.WarningPolicyNotSaved)
	}
}
