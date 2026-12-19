package desktop

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"relayloom/internal/application/gateway"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	deliveryserver "relayloom/internal/infrastructure/delivery"
	"relayloom/internal/infrastructure/sqlite"
)

// gatewayFixture is one open workspace with the shared services production
// assembles, wired to a fake subscription listener and port source so a scope
// test never opens a wildcard socket and never writes a machine-local file.
type gatewayFixture struct {
	workspace *sqlite.Workspace
	host      *WorkspaceService
	service   *ConfigService
	listener  *fakeGatewayListener
	ports     *fakeGatewayPort
	store     *fakeGatewayPolicyStore
}

func newGatewayFixture(t *testing.T) *gatewayFixture {
	t.Helper()
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	host := NewWorkspaceService(workspace)
	fixture := &gatewayFixture{
		workspace: workspace,
		host:      host,
		service:   NewConfigService(host),
		listener:  &fakeGatewayListener{},
		ports:     &fakeGatewayPort{port: 40201},
		store:     &fakeGatewayPolicyStore{scope: gateway.ScopeLoopback},
	}
	fixture.service.listInterfaces = func() []deliveryserver.ExternalInterface {
		return []deliveryserver.ExternalInterface{
			{Name: "WLAN", Address: "192.168.1.10"},
			{Name: "Tailscale", Address: "100.64.0.2"},
		}
	}
	useGateway(t, fixture.service, fixture.listener, fixture.ports, fixture.store)
	t.Cleanup(func() {
		_ = fixture.service.ServiceShutdown()
		_ = workspace.Close()
	})
	return fixture
}

// useRealSocketAndStoredPort wires the fixture's real delivery server, which
// serves loopback only, over the port stored in the workspace.
func (f *gatewayFixture) useRealSocketAndStoredPort(t *testing.T) {
	t.Helper()
	useGateway(t, f.service, gatewayListenerAdapter{server: f.service.subscriptions},
		gatewayPortReaderAdapter{workspace: f.workspace}, f.store)
}

// TestSetSubscriptionExternalAccessExposesThenReturnsToLoopback covers the two
// directions of the toggle. Enabling persists the choice and binds the wildcard
// scope; disabling drains that socket and binds loopback again before it writes,
// so a refused preference write can never leave the endpoint exposed.
func TestSetSubscriptionExternalAccessExposesThenReturnsToLoopback(t *testing.T) {
	ctx := t.Context()
	fixture := newGatewayFixture(t)
	if snapshot := fixture.service.gateway.Start(ctx, "0"); !snapshot.Listening {
		t.Fatalf("gateway did not start: %+v", snapshot)
	}

	status := requireGenerationResult(t, fixture.service.SetSubscriptionExternalAccess(ctx, true))
	if status.State != "enabled" || status.DesiredScope != "interface" || status.ActualScope != "interface" ||
		status.ActualHost != "192.168.1.10" || status.Port != 40201 || status.ConfiguredPort != 40201 || status.Diagnostic != nil {
		t.Fatalf("external status = %+v", status)
	}
	if last := fixture.listener.lastBind(); last.Scope != gateway.ScopeInterface || last.Host != "192.168.1.10" || last.Port != 40201 {
		t.Fatalf("last bind = %+v, want interface 192.168.1.10 on 40201", last)
	}
	if scope := fixture.store.currentScope(); scope != gateway.ScopeInterface {
		t.Fatalf("persisted scope = %q, want interface", scope)
	}

	status = requireGenerationResult(t, fixture.service.SetSubscriptionExternalAccess(ctx, false))
	if status.State != "enabled" || status.DesiredScope != "loopback" || status.ActualScope != "loopback" {
		t.Fatalf("loopback status = %+v", status)
	}
	if last := fixture.listener.lastBind(); last.Scope != gateway.ScopeLoopback {
		t.Fatalf("last bind = %+v, want loopback", last)
	}
	if scope := fixture.store.currentScope(); scope != gateway.ScopeLoopback {
		t.Fatalf("persisted scope = %q, want loopback", scope)
	}
	if fixture.listener.drainCount() == 0 {
		t.Fatal("the toggle did not drain the previous socket")
	}
}

// TestSetSubscriptionExternalAccessFallsBackWhenTheExternalBindFails covers the
// locked-down machine: 0.0.0.0 is refused, loopback keeps serving, and the
// window shows a warning instead of an outage.
func TestSetSubscriptionExternalAccessFallsBackWhenTheExternalBindFails(t *testing.T) {
	ctx := t.Context()
	fixture := newGatewayFixture(t)
	fixture.listener.fail = func(spec gateway.BindSpec) *gateway.BindError {
		if spec.Scope.IsExternal() {
			return &gateway.BindError{Kind: gateway.ErrKindDenied, Port: spec.Port}
		}
		return nil
	}
	if snapshot := fixture.service.gateway.Start(ctx, "0"); !snapshot.Listening {
		t.Fatalf("gateway did not start on loopback: %+v", snapshot)
	}

	status := requireGenerationResult(t, fixture.service.SetSubscriptionExternalAccess(ctx, true))
	if status.State != "enabled" {
		t.Fatalf("fallback status = %+v, want an enabled endpoint", status)
	}
	if status.DesiredScope != "interface" || status.ActualScope != "loopback" {
		t.Fatalf("status scopes = desired %q actual %q, want interface -> loopback", status.DesiredScope, status.ActualScope)
	}
	if status.Diagnostic == nil || status.Diagnostic.Severity != "warning" || status.Diagnostic.Code != "SUBSCRIPTION_PORT_DENIED" {
		t.Fatalf("fallback diagnostic = %+v", status.Diagnostic)
	}
	specs := fixture.listener.bindSpecs()
	if len(specs) == 0 || specs[len(specs)-1].Scope != gateway.ScopeLoopback {
		t.Fatalf("binds = %+v, want a final loopback bind after the refused external one", specs)
	}
}

// TestGetSubscriptionPathMatchesTheServedEndpoint pins the path a LAN client
// appends to the address it already reaches this machine on, and the refusal
// while nothing is listening.
func TestGetSubscriptionPathMatchesTheServedEndpoint(t *testing.T) {
	ctx := t.Context()
	fixture := newGatewayFixture(t)
	created := fixture.service.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name: "Path", Targets: []resources.Target{{Format: "uri_base64"}},
	}})
	if !created.OK {
		t.Fatal(created.Error)
	}
	id := created.Data.Targets[0].ID
	plan, err := fixture.workspace.PlanGeneration(ctx, id, 1, "synthetic", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.workspace.SaveGeneration(ctx, id, plan, generation.State{Artifact: []byte("c3ludGhldGlj")}); err != nil {
		t.Fatal(err)
	}
	requireGenerationResult(t, fixture.service.SetSubscriptionEnabled(ctx, SubscriptionChange{ID: id, Enabled: true}))

	if result := fixture.service.GetSubscriptionPath(ctx, GroupRequest{ID: id}); result.OK {
		t.Fatalf("a stopped gateway answered a path: %+v", *result.Data)
	}
	requireGenerationResult(t, fixture.service.RebindSubscriptionServer(ctx))
	path := *requireGenerationResult(t, fixture.service.GetSubscriptionPath(ctx, GroupRequest{ID: id}))
	entry, err := fixture.workspace.Subscription(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(entry.Token)
	if path != deliveryserver.Path(entry.Token) || !strings.HasPrefix(path, "/s/") || len(path) != 46 {
		t.Fatalf("path = %q, want the served route for the current credential", path)
	}
	requireGenerationResult(t, fixture.service.SetSubscriptionEnabled(ctx, SubscriptionChange{ID: id, Enabled: false}))
	if result := fixture.service.GetSubscriptionPath(ctx, GroupRequest{ID: id}); result.OK {
		t.Fatal("a disabled credential still answered a path")
	}
}

// TestSubscriptionServerStatusShowsTheConfiguredPortBeforeStart keeps the
// settings page useful on a fresh workspace: the gateway has not read a port
// yet, so the stored one is reported instead of zero.
func TestSubscriptionServerStatusShowsTheConfiguredPortBeforeStart(t *testing.T) {
	ctx := t.Context()
	fixture := newGatewayFixture(t)
	status := requireGenerationResult(t, fixture.service.GetSubscriptionServerStatus(ctx))
	if status.State != "unavailable" || status.Port != sqlite.DefaultSubscriptionPort ||
		status.ConfiguredPort != sqlite.DefaultSubscriptionPort || status.ActualScope != "" {
		t.Fatalf("status = %+v, want the stored port %d", status, sqlite.DefaultSubscriptionPort)
	}
}

// TestUpdateSettingsMovesTheGatewayToTheNewPort covers the settings path onto a
// live endpoint: the settings save calls the delivery hook outside its own lock
// and the gateway reads the new port back from the workspace.
func TestUpdateSettingsMovesTheGatewayToTheNewPort(t *testing.T) {
	ctx := t.Context()
	fixture := newGatewayFixture(t)
	fixture.useRealSocketAndStoredPort(t)
	first, second := freePort(t), freePort(t)
	settings := requireGenerationResult(t, fixture.host.GetSettings(ctx))
	updated := requireGenerationResult(t, fixture.host.UpdateSettings(ctx, SettingsUpdate{
		RefreshMinutes: settings.RefreshMinutes, SubscriptionPort: &first, ExpectedRevision: settings.Revision,
	}))
	requireGenerationResult(t, fixture.service.RebindSubscriptionServer(ctx))
	if snapshot := fixture.service.gateway.Snapshot(); !snapshot.Listening || snapshot.Port != first {
		t.Fatalf("gateway = %+v, want a listener on %d", snapshot, first)
	}

	_ = requireGenerationResult(t, fixture.host.UpdateSettings(ctx, SettingsUpdate{
		RefreshMinutes: updated.RefreshMinutes, SubscriptionPort: &second, ExpectedRevision: updated.Revision,
	}))
	snapshot := fixture.service.gateway.Snapshot()
	if !snapshot.Listening || snapshot.Port != second || snapshot.ActualScope != gateway.ScopeLoopback {
		t.Fatalf("gateway after the port change = %+v, want loopback on %d", snapshot, second)
	}
	if listener, err := net.Listen("tcp4", deliveryserver.Endpoint(first)); err != nil {
		t.Fatalf("the gateway still holds the old port %d: %v", first, err)
	} else if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestRestoreConfirmResumesDeliveryOnLoopbackAtTheRestoredPort covers the restore
// drain and the loopback reset together. The gateway is suspended before the
// database is replaced — so the drain waits for subscriber reads instead of
// serving rows that are about to disappear — and resumed afterwards on the
// restored port, with external access forced back off because the restored
// workspace is a different host.
func TestRestoreConfirmResumesDeliveryOnLoopbackAtTheRestoredPort(t *testing.T) {
	ctx := t.Context()
	fixture := newGatewayFixture(t)
	store := &fakeGatewayPolicyStore{scope: gateway.ScopeAllIPv4}
	useGateway(t, fixture.service, fixture.listener, gatewayPortReaderAdapter{workspace: fixture.workspace}, store)
	port := freePort(t)
	settings := requireGenerationResult(t, fixture.host.GetSettings(ctx))
	_ = requireGenerationResult(t, fixture.host.UpdateSettings(ctx, SettingsUpdate{
		RefreshMinutes: settings.RefreshMinutes, SubscriptionPort: &port, ExpectedRevision: settings.Revision,
	}))
	if snapshot := fixture.service.gateway.Start(ctx, "0"); !snapshot.Listening || snapshot.ActualScope != gateway.ScopeAllIPv4 {
		t.Fatalf("gateway did not serve the external scope: %+v", snapshot)
	}

	backup, err := os.CreateTemp(t.TempDir(), "restore-*.rlbk")
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	if err := fixture.workspace.Backup(ctx, backup); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	preview := requireGenerationResult(t, fixture.host.prepareRestore(ctx, backup))
	requireGenerationResult(t, fixture.host.RestoreConfirm(ctx, RestoreConfirmation{Token: preview.Token}))

	if fixture.listener.drainCount() == 0 {
		t.Fatal("the restore replaced the database without draining the subscription endpoint")
	}
	snapshot := fixture.service.gateway.Snapshot()
	if !snapshot.Listening || snapshot.ActualScope != gateway.ScopeLoopback || snapshot.DesiredScope != gateway.ScopeLoopback || snapshot.Port != port {
		t.Fatalf("gateway after the restore = %+v, want loopback on %d", snapshot, port)
	}
	if scope := store.currentScope(); scope != gateway.ScopeLoopback {
		t.Fatalf("restored preference = %q, want loopback", scope)
	}
}

// TestBackgroundServicesSuspendStopsEverythingInOrder pins the restore order:
// the writers stop first and the subscription endpoint is drained last, so the
// drain waits only for subscriber reads.
func TestBackgroundServicesSuspendStopsEverythingInOrder(t *testing.T) {
	var order []string
	services := &backgroundServices{
		refresh:                    func() { order = append(order, "refresh") },
		interrupt:                  func(context.Context) { order = append(order, "detection") },
		suspendDelivery:            func(context.Context) { order = append(order, "delivery") },
		delivery:                   func(int, string) { order = append(order, "rebind") },
		resumeDeliveryAfterRestore: func(string) { order = append(order, "resume") },
	}
	services.Suspend(t.Context())
	want := []string{"refresh", "detection", "delivery"}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("suspend order = %v, want %v", order, want)
	}

	var restored string
	services.resumeDeliveryAfterRestore = func(seq string) { restored = seq }
	services.ResumeDeliveryAfterRestore("42")
	if restored != "42" {
		t.Fatalf("resume hook received %q, want 42", restored)
	}

	// A workspace assembled without delivery hooks must not panic.
	var empty backgroundServices
	empty.Suspend(t.Context())
	empty.ResumeDeliveryAfterRestore("1")
	empty.RebindDelivery(27891, "1")
}

// TestDiagnosticsReportTheGatewayIssue keeps the collector reading the snapshot
// instead of the bind path: a failed bind is an error while nothing serves and a
// warning when loopback still serves.
func TestDiagnosticsReportTheGatewayIssue(t *testing.T) {
	ctx := t.Context()
	fixture := newGatewayFixture(t)
	fixture.listener.fail = func(spec gateway.BindSpec) *gateway.BindError {
		return &gateway.BindError{Kind: gateway.ErrKindConflict, Port: spec.Port, Owner: "other.exe (PID 7)"}
	}
	status := requireGenerationResult(t, fixture.service.RebindSubscriptionServer(ctx))
	if status.State != "unavailable" || status.Diagnostic == nil || status.Diagnostic.Severity != "error" {
		t.Fatalf("status = %+v", status)
	}
	if !hasDiagnostic(*requireGenerationResult(t, fixture.service.ListDiagnostics(ctx, DiagnosticQuery{})), "SUBSCRIPTION_PORT_CONFLICT", "error") {
		t.Fatal("a failed subscription bind is missing from the diagnostics view")
	}

	// The external address alone fails now, so loopback keeps serving and the
	// same failure is reported as a warning.
	fixture.listener.fail = func(spec gateway.BindSpec) *gateway.BindError {
		if spec.Scope.IsExternal() {
			return &gateway.BindError{Kind: gateway.ErrKindDenied, Port: spec.Port}
		}
		return nil
	}
	fallback := requireGenerationResult(t, fixture.service.SetSubscriptionExternalAccess(ctx, true))
	if fallback.State != "enabled" || fallback.Diagnostic == nil || fallback.Diagnostic.Severity != "warning" {
		t.Fatalf("fallback status = %+v", fallback)
	}
	if !hasDiagnostic(*requireGenerationResult(t, fixture.service.ListDiagnostics(ctx, DiagnosticQuery{})), "SUBSCRIPTION_PORT_DENIED", "warning") {
		t.Fatal("a loopback fallback is missing from the diagnostics view")
	}
}

// hasDiagnostic reports whether the rows carry one code at one severity.
func hasDiagnostic(rows []Diagnostic, code, severity string) bool {
	for _, row := range rows {
		if row.Code == code && row.Severity == severity && row.FieldPath == "subscriptionPort" {
			return true
		}
	}
	return false
}

// TestHostTrayStateReportsExternalAccess pins the native chrome contract: the
// tray advertises the address the socket really serves, not the one that was
// requested. The host is assembled by hand instead of through OpenHost, because
// Wails registers its event names once per process.
func TestHostTrayStateReportsExternalAccess(t *testing.T) {
	ctx := t.Context()
	fixture := newGatewayFixture(t)
	host := &Host{configService: fixture.service, workspaceService: fixture.host}
	listener, ports := &fakeGatewayListener{}, &fakeGatewayPort{port: 40301}
	useGateway(t, fixture.service, listener, ports, &fakeGatewayPolicyStore{scope: gateway.ScopeInterface, host: "100.64.0.2"})
	if snapshot := fixture.service.gateway.Start(ctx, "0"); !snapshot.Listening || snapshot.ActualScope != gateway.ScopeInterface {
		t.Fatalf("gateway did not serve the interface scope: %+v", snapshot)
	}
	state := host.TrayState(ctx)
	if !state.Listening || state.Port != 40301 || !state.ExternalAccess || state.BindHost != "100.64.0.2" {
		t.Fatalf("tray state = %+v, want interface listener 100.64.0.2 on 40301", state)
	}

	useGateway(t, fixture.service, listener, ports, &fakeGatewayPolicyStore{scope: gateway.ScopeAllIPv4})
	if snapshot := fixture.service.gateway.Start(ctx, "0"); !snapshot.Listening || snapshot.ActualScope != gateway.ScopeAllIPv4 {
		t.Fatalf("gateway did not serve the legacy external scope: %+v", snapshot)
	}
	state = host.TrayState(ctx)
	if !state.Listening || state.Port != 40301 || !state.ExternalAccess {
		t.Fatalf("tray state = %+v, want legacy external listener on 40301", state)
	}

	useGateway(t, fixture.service, listener, ports, &fakeGatewayPolicyStore{scope: gateway.ScopeLoopback})
	if snapshot := fixture.service.gateway.Start(ctx, "0"); !snapshot.Listening {
		t.Fatalf("gateway did not serve loopback: %+v", snapshot)
	}
	state = host.TrayState(ctx)
	if !state.Listening || state.Port != 40301 || state.ExternalAccess {
		t.Fatalf("tray state = %+v, want a loopback listener on 40301", state)
	}
}

func TestSetSubscriptionExternalHostSelectsSpecificNICAndBuildsLANURL(t *testing.T) {
	ctx := t.Context()
	fixture := newGatewayFixture(t)
	fixture.service.listInterfaces = func() []deliveryserver.ExternalInterface {
		return []deliveryserver.ExternalInterface{
			{Name: "WLAN", Address: "192.168.1.10"},
			{Name: "Tailscale", Address: "100.64.0.2"},
		}
	}
	created := fixture.service.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name: "LAN", Targets: []resources.Target{{Format: "uri_base64"}},
	}})
	if !created.OK || created.Data == nil || len(created.Data.Targets) != 1 {
		t.Fatalf("create config failed: %+v", created)
	}
	targetID := created.Data.Targets[0].ID
	_ = requireGenerationResult(t, fixture.service.SetSubscriptionEnabled(ctx, SubscriptionChange{ID: targetID, Enabled: true}))
	if snapshot := fixture.service.gateway.Start(ctx, "0"); !snapshot.Listening {
		t.Fatalf("gateway did not start: %+v", snapshot)
	}

	// Enabling external access auto-picks the highest-priority detected NIC.
	enabled := requireGenerationResult(t, fixture.service.SetSubscriptionExternalAccess(ctx, true))
	if enabled.ActualScope != "interface" || enabled.ActualHost != "192.168.1.10" || len(enabled.Interfaces) != 2 {
		t.Fatalf("enabled status = %+v, want actualScope=interface actualHost=192.168.1.10 + 2 interfaces", enabled)
	}
	if last := fixture.listener.lastBind(); last.Scope != gateway.ScopeInterface || last.Host != "192.168.1.10" {
		t.Fatalf("last bind = %+v, want interface 192.168.1.10", last)
	}

	// Switching to another NIC rebinds to that IP and updates the LAN subscription URL.
	switched := requireGenerationResult(t, fixture.service.SetSubscriptionExternalHost(ctx, "100.64.0.2"))
	if switched.ActualScope != "interface" || switched.ActualHost != "100.64.0.2" || switched.DesiredHost != "100.64.0.2" {
		t.Fatalf("switched status = %+v, want interface 100.64.0.2", switched)
	}
	if last := fixture.listener.lastBind(); last.Scope != gateway.ScopeInterface || last.Host != "100.64.0.2" {
		t.Fatalf("last bind = %+v, want interface 100.64.0.2", last)
	}
	lanURL := requireGenerationResult(t, fixture.service.GetSubscriptionLANURL(ctx, GroupRequest{ID: targetID}))
	path := requireGenerationResult(t, fixture.service.GetSubscriptionPath(ctx, GroupRequest{ID: targetID}))
	if want := "http://100.64.0.2:40201" + *path; *lanURL != want {
		t.Fatalf("LAN URL = %q, want %q", *lanURL, want)
	}

	// Failing switch to NIC A preserves active NIC B and returns a Problem.
	fixture.listener.fail = func(spec gateway.BindSpec) *gateway.BindError {
		if spec.Host == "192.168.1.10" {
			return &gateway.BindError{Kind: gateway.ErrKindConflict, Port: spec.Port, Owner: "other.exe (PID 77)"}
		}
		return nil
	}
	failedSwitch := fixture.service.SetSubscriptionExternalHost(ctx, "192.168.1.10")
	if failedSwitch.OK || failedSwitch.Error == nil || failedSwitch.Error.Code != "SUBSCRIPTION_PORT_CONFLICT" {
		t.Fatalf("failed switch = %+v, want SUBSCRIPTION_PORT_CONFLICT problem", failedSwitch)
	}
	fixture.listener.fail = nil
	if snap := fixture.service.gateway.Snapshot(); snap.ActualScope != gateway.ScopeInterface || snap.ActualHost != "100.64.0.2" {
		t.Fatalf("failed switch altered active NIC: %+v", snap)
	}

	// Invalid external hosts are rejected without mutating the listener.
	rejected := fixture.service.SetSubscriptionExternalHost(ctx, "127.0.0.1")
	if rejected.OK || rejected.Error == nil || rejected.Error.Code != "INVALID_INPUT" {
		t.Fatalf("invalid host result = %+v, want INVALID_INPUT", rejected)
	}

	// Disabling external access stops LAN URL hand-out and remembers 100.64.0.2;
	// re-enabling reuses 100.64.0.2 automatically.
	_ = requireGenerationResult(t, fixture.service.SetSubscriptionExternalAccess(ctx, false))
	if offline := fixture.service.GetSubscriptionLANURL(ctx, GroupRequest{ID: targetID}); offline.OK {
		t.Fatalf("LAN URL succeeded while external access disabled: %+v", offline)
	}
	reopened := requireGenerationResult(t, fixture.service.SetSubscriptionExternalAccess(ctx, true))
	if reopened.ActualScope != "interface" || reopened.ActualHost != "100.64.0.2" {
		t.Fatalf("reopened = %+v, want remembered 100.64.0.2", reopened)
	}
}

func TestGetSubscriptionServerStatusEnumeratesInterfacesWithoutWorkspaceLock(t *testing.T) {
	ctx := t.Context()
	fixture := newGatewayFixture(t)
	checked := false
	fixture.service.listInterfaces = func() []deliveryserver.ExternalInterface {
		if !fixture.host.mu.TryLock() {
			t.Fatal("GetSubscriptionServerStatus held workspace.mu while enumerating interfaces")
		}
		fixture.host.mu.Unlock()
		checked = true
		return []deliveryserver.ExternalInterface{{Name: "WLAN", Address: "192.168.1.10"}}
	}
	status := requireGenerationResult(t, fixture.service.GetSubscriptionServerStatus(ctx))
	if !checked || len(status.Interfaces) != 1 {
		t.Fatalf("checked=%v interfaces=%+v", checked, status.Interfaces)
	}
}

func TestSetSubscriptionExternalAccessWithNoInterfacesStaysOnLoopback(t *testing.T) {
	ctx := t.Context()
	fixture := newGatewayFixture(t)
	fixture.service.listInterfaces = func() []deliveryserver.ExternalInterface { return nil }
	if snapshot := fixture.service.gateway.Start(ctx, "0"); !snapshot.Listening {
		t.Fatalf("gateway did not start: %+v", snapshot)
	}
	status := requireGenerationResult(t, fixture.service.SetSubscriptionExternalAccess(ctx, true))
	if status.State != "enabled" || status.ActualScope != "loopback" || status.DesiredScope != "interface" || status.ActualHost != "127.0.0.1" {
		t.Fatalf("no-interface status = %+v, want enabled loopback fallback", status)
	}
	if status.Diagnostic == nil || status.Diagnostic.Severity != "warning" {
		t.Fatalf("no-interface diagnostic = %+v, want warning", status.Diagnostic)
	}
	// Submitting an unlisted host while already in loopback fallback must still
	// return an explicit Problem instead of silently succeeding.
	unlisted := fixture.service.SetSubscriptionExternalHost(ctx, "172.16.0.99")
	if unlisted.OK || unlisted.Error == nil || unlisted.Error.Code != "INVALID_INPUT" {
		t.Fatalf("unlisted host during fallback = %+v, want INVALID_INPUT", unlisted)
	}
}
