package gateway_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"relayloom/internal/application/gateway"
	"relayloom/internal/domain/netaddr"
)

// The fakes below stand in for the host's socket, port source and preference
// store. They record what the manager asked for, so a test can assert the order
// a scope switch depends on instead of only the snapshot it ends in.

// binding is one socket a fake listener has installed and not yet released.
type binding struct {
	spec gateway.BindSpec
	stop func(gateway.StopKind)
}

type fakeListener struct {
	mu        sync.Mutex
	ops       []string
	binds     []gateway.BindSpec
	failures  []gateway.BindError
	stoppers  []func(gateway.StopKind)
	live      *binding
	liveCount int
	overlaps  int
	drains    int
	shutdowns int
	// invalid records specs the manager should never build, so a test catches a
	// scope that skipped Valid.
	invalid []gateway.BindSpec
	// nilContext records a Drain called without a context: the manager must
	// always bound its drain.
	nilContext int
	// hook runs inside Bind before the socket is installed, which lets a test
	// hold one bind in flight.
	hook func(gateway.BindSpec)
	// fail injects a bind failure per spec.
	fail func(gateway.BindSpec) *gateway.BindError
}

func newFakeListener() *fakeListener { return &fakeListener{} }

func (f *fakeListener) Bind(spec gateway.BindSpec, onStopped func(gateway.StopKind)) *gateway.BindError {
	f.mu.Lock()
	isSamePortNICSwap := f.live != nil &&
		f.live.spec.Scope == gateway.ScopeInterface &&
		spec.Scope == gateway.ScopeInterface &&
		f.live.spec.Port == spec.Port &&
		f.live.spec.Host != spec.Host
	opPrefix := "bind "
	if isSamePortNICSwap {
		opPrefix = "swap "
	}
	f.ops = append(f.ops, opPrefix+describe(spec))
	f.binds = append(f.binds, spec)
	if !spec.Scope.Valid() {
		f.invalid = append(f.invalid, spec)
	}
	hook, fail := f.hook, f.fail
	f.mu.Unlock()
	// Run outside the lock: a blocked bind must not stop Shutdown from
	// releasing the listener.
	if hook != nil {
		hook(spec)
	}
	if fail != nil {
		if cause := fail(spec); cause != nil {
			f.mu.Lock()
			f.failures = append(f.failures, *cause)
			f.mu.Unlock()
			return cause
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.live != nil && !isSamePortNICSwap {
		// A second socket installed without draining the first: the port would
		// be leaked on a real listener.
		f.overlaps++
	}
	f.live = &binding{spec: spec, stop: onStopped}
	f.stoppers = append(f.stoppers, onStopped)
	f.liveCount++
	return nil
}

func (f *fakeListener) Drain(ctx context.Context) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, "drain")
	f.drains++
	if ctx == nil {
		f.nilContext++
	}
	f.live = nil
}

func (f *fakeListener) Shutdown() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, "shutdown")
	f.shutdowns++
	f.live = nil
}

func (f *fakeListener) setFail(fail func(gateway.BindSpec) *gateway.BindError) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = fail
}

func (f *fakeListener) setHook(hook func(gateway.BindSpec)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hook = hook
}

func (f *fakeListener) opLog() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.ops...)
}

func (f *fakeListener) tailOps(count int) []string {
	ops := f.opLog()
	if len(ops) < count {
		return ops
	}
	return ops[len(ops)-count:]
}

func (f *fakeListener) bindCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.binds)
}

func (f *fakeListener) kindsBound(scope gateway.BindScope) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	count := 0
	for _, spec := range f.binds {
		if spec.Scope == scope {
			count++
		}
	}
	return count
}

// liveSpec reports the socket the fake currently has installed, which is the
// single-listener invariant a host depends on.
func (f *fakeListener) liveSpec() (gateway.BindSpec, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.live == nil {
		return gateway.BindSpec{}, false
	}
	return f.live.spec, true
}

// stopper returns the callback of the nth bind, so a test can fire a report from
// a socket the manager has already replaced.
func (f *fakeListener) stopper(index int) func(gateway.StopKind) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if index < 0 || index >= len(f.stoppers) {
		return nil
	}
	return f.stoppers[index]
}

// requireInvariants asserts the two properties every lifecycle test shares: no
// bind ran without a drain before it, and no second socket was ever installed
// while one was live.
func (f *fakeListener) requireInvariants(t *testing.T) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.overlaps != 0 {
		t.Fatalf("%d bind(s) installed a socket while another was live", f.overlaps)
	}
	if len(f.invalid) != 0 {
		t.Fatalf("bound an invalid scope: %+v", f.invalid)
	}
	if f.nilContext != 0 {
		t.Fatalf("Drain called with a nil context %d time(s)", f.nilContext)
	}
	for index, op := range f.ops {
		if !strings.HasPrefix(op, "bind ") {
			continue
		}
		if index == 0 || f.ops[index-1] != "drain" {
			t.Fatalf("bind %q was not preceded by a drain: %v", op, f.ops)
		}
	}
}

type fakePorts struct {
	mu    sync.Mutex
	port  int
	err   error
	calls int
}

func newFakePorts(port int) *fakePorts { return &fakePorts{port: port} }

func (f *fakePorts) SubscriptionPort(context.Context) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return 0, f.err
	}
	return f.port, nil
}

func (f *fakePorts) set(port int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.port = port
}

func (f *fakePorts) setErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func (f *fakePorts) snapshot() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.port, f.calls
}

type fakeStore struct {
	mu      sync.Mutex
	policy  gateway.Policy
	loadErr error
	saveErr error
	saves   []gateway.Policy
	loads   int
}

func newFakeStore(scope gateway.BindScope) *fakeStore {
	return &fakeStore{policy: gateway.Policy{Scope: scope}}
}

func (f *fakeStore) Load(context.Context) (gateway.Policy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loads++
	if f.loadErr != nil {
		return gateway.Policy{}, f.loadErr
	}
	return f.policy, nil
}

func (f *fakeStore) Save(_ context.Context, policy gateway.Policy) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saves = append(f.saves, policy)
	if f.saveErr != nil {
		return f.saveErr
	}
	f.policy = policy
	return nil
}

func (f *fakeStore) setSaveErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saveErr = err
}

func (f *fakeStore) setLoadErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loadErr = err
}

func (f *fakeStore) saved() gateway.Policy {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.policy
}

func (f *fakeStore) saveCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.saves)
}

type fakeObserver struct {
	mu      sync.Mutex
	events  []gateway.Event
	manager *gateway.Manager
	// onEvent runs before the event is recorded, so a test can prove what an
	// observer is allowed to do while it is being notified.
	onEvent func(gateway.Event)
}

func (o *fakeObserver) OnGatewayEvent(event gateway.Event) {
	if o.onEvent != nil {
		o.onEvent(event)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.events = append(o.events, event)
}

func (o *fakeObserver) recorded() []gateway.Event {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]gateway.Event(nil), o.events...)
}

func (o *fakeObserver) kinds() []gateway.TransitionKind {
	events := o.recorded()
	kinds := make([]gateway.TransitionKind, 0, len(events))
	for _, event := range events {
		kinds = append(kinds, event.Kind)
	}
	return kinds
}

func (o *fakeObserver) last() gateway.Event {
	events := o.recorded()
	if len(events) == 0 {
		return gateway.Event{}
	}
	return events[len(events)-1]
}

type harness struct {
	t        *testing.T
	listener *fakeListener
	ports    *fakePorts
	store    *fakeStore
	observer *fakeObserver
	manager  *gateway.Manager
	ctx      context.Context
}

func newHarness(t *testing.T, port int, saved gateway.BindScope) *harness {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h := &harness{
		t:        t,
		listener: newFakeListener(),
		ports:    newFakePorts(port),
		store:    newFakeStore(saved),
		observer: &fakeObserver{},
		ctx:      ctx,
	}
	h.manager = gateway.NewManager(h.listener, h.ports, h.store, h.observer)
	h.observer.manager = h.manager
	t.Cleanup(h.manager.Shutdown)
	return h
}

func describe(spec gateway.BindSpec) string {
	return string(spec.Scope) + " " + strconv.Itoa(spec.Port)
}

// requireServing asserts one live socket serving the expected address.
func requireServing(t *testing.T, snapshot gateway.Snapshot, scope gateway.BindScope, port int) {
	t.Helper()
	if !snapshot.Active {
		t.Fatalf("snapshot is not active: %+v", snapshot)
	}
	if !snapshot.Listening {
		t.Fatalf("snapshot is not listening: %+v", snapshot)
	}
	if snapshot.ActualScope != scope {
		t.Fatalf("actual scope = %q, want %q: %+v", snapshot.ActualScope, scope, snapshot)
	}
	if snapshot.Port != port {
		t.Fatalf("listening port = %d, want %d: %+v", snapshot.Port, port, snapshot)
	}
	if snapshot.ConfiguredPort != port {
		t.Fatalf("configured port = %d, want %d: %+v", snapshot.ConfiguredPort, port, snapshot)
	}
	if snapshot.Issue != nil {
		t.Fatalf("unexpected issue: %v", snapshot.Issue)
	}
}

// requireSilent asserts no socket is serving.
func requireSilent(t *testing.T, snapshot gateway.Snapshot) {
	t.Helper()
	if snapshot.Listening {
		t.Fatalf("snapshot still listens: %+v", snapshot)
	}
	if snapshot.ActualScope != "" {
		t.Fatalf("actual scope = %q while not listening", snapshot.ActualScope)
	}
	if snapshot.Port != 0 {
		t.Fatalf("listening port = %d while not listening", snapshot.Port)
	}
}

// TestTypesAreUsableFromAHost pins the value types the transport maps onto its
// wire format, including the nil-error paths a host must survive.
func TestTypesAreUsableFromAHost(t *testing.T) {
	if !gateway.ScopeLoopback.Valid() || !gateway.ScopeAllIPv4.Valid() {
		t.Fatal("the two known scopes must be valid")
	}
	for _, scope := range []gateway.BindScope{"", "loopback ", "all", "all_ipv6"} {
		if scope.Valid() {
			t.Errorf("scope %q must not be valid", scope)
		}
	}
	cause := errors.New("address already in use")
	issue := &gateway.BindError{Kind: gateway.ErrKindConflict, Port: 1080, Owner: "mihomo.exe", Cause: cause}
	message := issue.Error()
	for _, want := range []string{"conflict", "1080", "mihomo.exe", "address already in use"} {
		if !strings.Contains(message, want) {
			t.Errorf("Error() = %q, want it to mention %q", message, want)
		}
	}
	if !errors.Is(issue, cause) {
		t.Error("Unwrap must expose the platform cause")
	}
	var nilIssue *gateway.BindError
	if nilIssue.Error() == "" {
		t.Error("a nil BindError must still render a message")
	}
	if nilIssue.Unwrap() != nil {
		t.Error("a nil BindError has no cause")
	}
	if gateway.WarningNone != "" {
		t.Errorf("WarningNone = %q, want the empty kind", gateway.WarningNone)
	}
}

// TestStartBindsTheSavedScope covers the ordinary lifecycle: start, a port
// change, external access on and off, with exactly one socket serving and no
// bind without a drain before it.
func TestStartBindsTheSavedScope(t *testing.T) {
	h := newHarness(t, 1080, gateway.ScopeLoopback)

	snapshot := h.manager.Start(h.ctx, "start-1")
	requireServing(t, snapshot, gateway.ScopeLoopback, 1080)
	if snapshot.DesiredScope != gateway.ScopeLoopback {
		t.Fatalf("desired scope = %q, want loopback", snapshot.DesiredScope)
	}
	if snapshot.Warning != gateway.WarningNone {
		t.Fatalf("warning = %q, want none", snapshot.Warning)
	}
	if spec, ok := h.listener.liveSpec(); !ok || spec.Scope != gateway.ScopeLoopback || spec.Port != 1080 {
		t.Fatalf("listener socket = %+v (live=%v), want loopback on 1080", spec, ok)
	}
	if kinds := h.observer.kinds(); len(kinds) != 1 || kinds[0] != gateway.EventStarted {
		t.Fatalf("events = %v, want one started event", kinds)
	}
	if seq := h.observer.last().Seq; seq != "start-1" {
		t.Fatalf("event seq = %q, want start-1", seq)
	}

	// A second Start while serving changes nothing.
	bindsBefore := h.listener.bindCount()
	h.manager.Start(h.ctx, "start-2")
	if h.listener.bindCount() != bindsBefore {
		t.Fatalf("a second Start rebound the gateway: %v", h.listener.tailOps(3))
	}

	// A port change rebinds on the port the host publishes now.
	h.ports.set(2080)
	snapshot = h.manager.Rebind(h.ctx, "port-change")
	requireServing(t, snapshot, gateway.ScopeLoopback, 2080)
	if spec, ok := h.listener.liveSpec(); !ok || spec.Port != 2080 {
		t.Fatalf("listener socket = %+v (live=%v), want port 2080", spec, ok)
	}
	if kind := h.observer.last().Kind; kind != gateway.EventRebound {
		t.Fatalf("last event = %q, want rebound", kind)
	}

	// External access on: same port, wider address.
	snapshot = h.manager.SetExternalAccess(h.ctx, true, "open")
	requireServing(t, snapshot, gateway.ScopeAllIPv4, 2080)
	if snapshot.DesiredScope != gateway.ScopeAllIPv4 {
		t.Fatalf("desired scope = %q, want all_ipv4", snapshot.DesiredScope)
	}
	if saved := h.store.saved(); saved.Scope != gateway.ScopeAllIPv4 {
		t.Fatalf("stored policy = %q, want all_ipv4", saved.Scope)
	}

	// External access off: back to loopback on the same port.
	snapshot = h.manager.SetExternalAccess(h.ctx, false, "close")
	requireServing(t, snapshot, gateway.ScopeLoopback, 2080)
	if saved := h.store.saved(); saved.Scope != gateway.ScopeLoopback {
		t.Fatalf("stored policy = %q, want loopback", saved.Scope)
	}

	h.listener.requireInvariants(t)
	if spec, ok := h.listener.liveSpec(); !ok || spec.Scope != gateway.ScopeLoopback {
		t.Fatalf("final socket = %+v (live=%v), want one loopback socket", spec, ok)
	}
	if h.listener.liveCount != 4 {
		t.Fatalf("live sockets installed = %d, want one per transition (4)", h.listener.liveCount)
	}
}

// TestSamePortScopeSwitchDrainsFirst pins the drain-then-bind order that keeps
// 127.0.0.1 and 0.0.0.0 from fighting over one port.
func TestSamePortScopeSwitchDrainsFirst(t *testing.T) {
	h := newHarness(t, 1080, gateway.ScopeLoopback)
	h.manager.Start(h.ctx, "start")

	h.manager.SetExternalAccess(h.ctx, true, "open")
	if got := h.listener.tailOps(2); len(got) != 2 || got[0] != "drain" || got[1] != "bind all_ipv4 1080" {
		t.Fatalf("opening external access did %v, want [drain, bind all_ipv4 1080]", got)
	}

	h.listener.mu.Lock()
	opsBeforeClose := len(h.listener.ops)
	drainsBeforeClose := h.listener.drains
	h.listener.mu.Unlock()
	h.manager.SetExternalAccess(h.ctx, false, "close")
	ops := h.listener.opLog()[opsBeforeClose:]
	if got := h.listener.tailOps(2); len(got) != 2 || got[0] != "drain" || got[1] != "bind loopback 1080" {
		t.Fatalf("closing external access did %v, want [drain, bind loopback 1080]", got)
	}
	if len(ops) != 2 {
		t.Fatalf("closing external access logged %v, want exactly one drain and one bind", ops)
	}
	if h.listener.drains != drainsBeforeClose+1 {
		t.Fatalf("drains = %d, want %d: the switch must drain the old socket exactly once",
			h.listener.drains, drainsBeforeClose+1)
	}
	h.listener.requireInvariants(t)
}

// TestExternalBindFailureFallsBackToLoopback covers the address another socket
// owns: the gateway keeps serving this machine and reports why.
func TestExternalBindFailureFallsBackToLoopback(t *testing.T) {
	h := newHarness(t, 1080, gateway.ScopeLoopback)
	conflict := &gateway.BindError{Kind: gateway.ErrKindConflict, Port: 1080, Owner: "system"}
	h.listener.setFail(func(spec gateway.BindSpec) *gateway.BindError {
		if spec.Scope == gateway.ScopeAllIPv4 {
			return conflict
		}
		return nil
	})
	h.manager.Start(h.ctx, "start")

	snapshot := h.manager.SetExternalAccess(h.ctx, true, "open")
	if !snapshot.Active || !snapshot.Listening {
		t.Fatalf("the gateway must keep serving after a failed external bind: %+v", snapshot)
	}
	if snapshot.DesiredScope != gateway.ScopeAllIPv4 {
		t.Fatalf("desired scope = %q, want all_ipv4", snapshot.DesiredScope)
	}
	if snapshot.ActualScope != gateway.ScopeLoopback {
		t.Fatalf("actual scope = %q, want the loopback fallback", snapshot.ActualScope)
	}
	if snapshot.Port != 1080 {
		t.Fatalf("port = %d, want the same port 1080", snapshot.Port)
	}
	if snapshot.Issue == nil || snapshot.Issue.Kind != gateway.ErrKindConflict || snapshot.Issue.Port != 1080 {
		t.Fatalf("issue = %+v, want the conflict on 1080", snapshot.Issue)
	}
	last := h.observer.last()
	if last.Kind != gateway.EventFallback {
		t.Fatalf("last event = %q, want fallback", last.Kind)
	}
	if last.Error == nil || last.Error.Kind != gateway.ErrKindConflict {
		t.Fatalf("fallback event error = %+v, want the conflict", last.Error)
	}
	if saved := h.store.saved(); saved.Scope != gateway.ScopeAllIPv4 {
		t.Fatalf("stored policy = %q, want all_ipv4: the choice is kept for a retry", saved.Scope)
	}
	if spec, ok := h.listener.liveSpec(); !ok || spec.Scope != gateway.ScopeLoopback || spec.Port != 1080 {
		t.Fatalf("listener socket = %+v (live=%v), want loopback on 1080", spec, ok)
	}

	// A retry while the address is still taken falls back again...
	snapshot = h.manager.Rebind(h.ctx, "retry-1")
	if snapshot.ActualScope != gateway.ScopeLoopback || snapshot.Issue == nil {
		t.Fatalf("a retry must fall back again while the address is taken: %+v", snapshot)
	}
	// ...and takes the external address once it is free.
	h.listener.setFail(nil)
	snapshot = h.manager.Rebind(h.ctx, "retry-2")
	requireServing(t, snapshot, gateway.ScopeAllIPv4, 1080)
	if snapshot.DesiredScope != gateway.ScopeAllIPv4 {
		t.Fatalf("desired scope = %q, want all_ipv4", snapshot.DesiredScope)
	}
	h.listener.requireInvariants(t)
}

// TestCloseFailureNeverRestoresExternalAccess pins the safety property of the
// off switch: when the loopback rebind fails, the gateway reports that nothing is
// listening and never goes back to 0.0.0.0.
func TestCloseFailureNeverRestoresExternalAccess(t *testing.T) {
	h := newHarness(t, 1080, gateway.ScopeLoopback)
	h.manager.Start(h.ctx, "start")
	h.manager.SetExternalAccess(h.ctx, true, "open")
	if snapshot := h.manager.Snapshot(); snapshot.ActualScope != gateway.ScopeAllIPv4 {
		t.Fatalf("setup did not open external access: %+v", snapshot)
	}
	bindsBefore := h.listener.kindsBound(gateway.ScopeAllIPv4)

	h.listener.setFail(func(spec gateway.BindSpec) *gateway.BindError {
		if spec.Scope == gateway.ScopeLoopback {
			return &gateway.BindError{Kind: gateway.ErrKindDenied, Port: spec.Port}
		}
		return nil
	})
	snapshot := h.manager.SetExternalAccess(h.ctx, false, "close")

	if snapshot.DesiredScope != gateway.ScopeLoopback {
		t.Fatalf("desired scope = %q, want loopback", snapshot.DesiredScope)
	}
	requireSilent(t, snapshot)
	if !snapshot.Active {
		t.Fatal("a failed close must leave the gateway active so it can retry")
	}
	if snapshot.Issue == nil || snapshot.Issue.Kind != gateway.ErrKindDenied {
		t.Fatalf("issue = %+v, want the denied loopback bind", snapshot.Issue)
	}
	if kind := h.observer.last().Kind; kind != gateway.EventFailed {
		t.Fatalf("last event = %q, want failed", kind)
	}
	if got := h.listener.kindsBound(gateway.ScopeAllIPv4); got != bindsBefore {
		t.Fatalf("all_ipv4 was bound %d more time(s) while closing external access", got-bindsBefore)
	}
	if _, live := h.listener.liveSpec(); live {
		t.Fatal("a socket is still installed after the close failed")
	}
	if saved := h.store.saved(); saved.Scope != gateway.ScopeLoopback {
		t.Fatalf("stored policy = %q, want loopback even though the bind failed", saved.Scope)
	}

	// The retry succeeds once the address is free again.
	h.listener.setFail(nil)
	snapshot = h.manager.Rebind(h.ctx, "retry")
	requireServing(t, snapshot, gateway.ScopeLoopback, 1080)
	h.listener.requireInvariants(t)
}

// TestCloseWithSaveFailureKeepsLoopbackAndWarns pins the order the off switch
// uses: exposure closes first, and a refused preference write only warns.
func TestCloseWithSaveFailureKeepsLoopbackAndWarns(t *testing.T) {
	h := newHarness(t, 1080, gateway.ScopeLoopback)
	h.manager.Start(h.ctx, "start")
	h.manager.SetExternalAccess(h.ctx, true, "open")

	h.store.setSaveErr(errors.New("disk full"))
	snapshot := h.manager.SetExternalAccess(h.ctx, false, "close")
	requireServing(t, snapshot, gateway.ScopeLoopback, 1080)
	if snapshot.DesiredScope != gateway.ScopeLoopback {
		t.Fatalf("desired scope = %q, want loopback", snapshot.DesiredScope)
	}
	if snapshot.Warning != gateway.WarningPolicyNotSaved {
		t.Fatalf("warning = %q, want %q", snapshot.Warning, gateway.WarningPolicyNotSaved)
	}
	if saved := h.store.saved(); saved.Scope != gateway.ScopeAllIPv4 {
		t.Fatalf("stored policy = %q, want the last successful write all_ipv4", saved.Scope)
	}
	if spec, ok := h.listener.liveSpec(); !ok || spec.Scope != gateway.ScopeLoopback {
		t.Fatalf("listener socket = %+v (live=%v), want loopback", spec, ok)
	}
	if got := h.observer.last().Snapshot.Warning; got != gateway.WarningPolicyNotSaved {
		t.Fatalf("event warning = %q, want the warning the transition recorded", got)
	}

	// A later write that lands clears the warning.
	h.store.setSaveErr(nil)
	snapshot = h.manager.SetExternalAccess(h.ctx, false, "close-again")
	requireServing(t, snapshot, gateway.ScopeLoopback, 1080)
	if snapshot.Warning != gateway.WarningNone {
		t.Fatalf("warning = %q, want it cleared after a successful save", snapshot.Warning)
	}
	if saved := h.store.saved(); saved.Scope != gateway.ScopeLoopback {
		t.Fatalf("stored policy = %q, want loopback", saved.Scope)
	}
	h.listener.requireInvariants(t)
}

// TestRapidTogglesSerialize runs the transitions from several goroutines while
// the window reads snapshots, and asserts the invariants hold: one socket, every
// bind drained first, and a consistent final snapshot.
func TestRapidTogglesSerialize(t *testing.T) {
	h := newHarness(t, 1080, gateway.ScopeLoopback)
	h.manager.Start(h.ctx, "start")

	stop := make(chan struct{})
	readerDone := make(chan struct{})
	var reads int
	go func() {
		defer close(readerDone)
		for {
			select {
			case <-stop:
				return
			default:
			}
			snapshot := h.manager.Snapshot()
			if snapshot.Listening != (snapshot.ActualScope != "") {
				t.Errorf("inconsistent snapshot: %+v", snapshot)
				return
			}
			if snapshot.Listening != (snapshot.Port != 0) {
				t.Errorf("inconsistent port: %+v", snapshot)
				return
			}
			reads++
		}
	}()

	var wg sync.WaitGroup
	for _, lane := range []bool{true, false} {
		wg.Add(1)
		go func(lane bool) {
			defer wg.Done()
			for index := 0; index < 10; index++ {
				h.manager.SetExternalAccess(h.ctx, lane, "toggle")
				h.manager.Rebind(h.ctx, "toggle")
			}
		}(lane)
	}
	wg.Wait()
	close(stop)
	<-readerDone
	if reads == 0 {
		t.Fatal("the reader never observed a snapshot")
	}

	snapshot := h.manager.Snapshot()
	if !snapshot.Listening || !snapshot.Active {
		t.Fatalf("the gateway stopped listening after rapid toggles: %+v", snapshot)
	}
	if snapshot.ActualScope != snapshot.DesiredScope {
		t.Fatalf("actual scope %q does not match desired %q: %+v", snapshot.ActualScope, snapshot.DesiredScope, snapshot)
	}
	if snapshot.Port != 1080 || snapshot.ConfiguredPort != 1080 {
		t.Fatalf("port = %d (configured %d), want 1080: %+v", snapshot.Port, snapshot.ConfiguredPort, snapshot)
	}
	if spec, ok := h.listener.liveSpec(); !ok || spec.Scope != snapshot.ActualScope {
		t.Fatalf("listener socket = %+v (live=%v), want %q", spec, ok, snapshot.ActualScope)
	}
	h.listener.requireInvariants(t)
}

// TestStaleStoppedCallbackIsIgnored pins the generation guard: a report from a
// socket the manager already drained must not touch the socket that replaced it.
func TestStaleStoppedCallbackIsIgnored(t *testing.T) {
	h := newHarness(t, 1080, gateway.ScopeLoopback)
	h.manager.Start(h.ctx, "start")
	stale := h.listener.stopper(0)
	if stale == nil {
		t.Fatal("the first bind captured no stop callback")
	}
	h.ports.set(2080)
	h.manager.Rebind(h.ctx, "port-change")
	current := h.listener.stopper(1)
	if current == nil {
		t.Fatal("the rebind captured no stop callback")
	}
	eventsBefore := len(h.observer.recorded())

	stale(gateway.StopLoopback)
	if got := len(h.observer.recorded()); got != eventsBefore {
		t.Fatalf("a stale stop callback emitted %d event(s)", got-eventsBefore)
	}
	snapshot := h.manager.Snapshot()
	requireServing(t, snapshot, gateway.ScopeLoopback, 2080)

	current(gateway.StopLoopback)
	events := h.observer.recorded()
	if len(events) != eventsBefore+1 {
		t.Fatalf("a current stop callback emitted %d events, want 1", len(events)-eventsBefore)
	}
	last := events[len(events)-1]
	if last.Kind != gateway.EventStopped {
		t.Fatalf("event = %q, want stopped", last.Kind)
	}
	if last.Seq != "" {
		t.Fatalf("an unexpected stop carries seq %q, want none", last.Seq)
	}
	snapshot = h.manager.Snapshot()
	requireSilent(t, snapshot)
	if !snapshot.Active {
		t.Fatal("an unexpected stop must leave the gateway active so Rebind retries")
	}
	if snapshot.Issue == nil || snapshot.Issue.Kind != gateway.ErrKindUnavailable {
		t.Fatalf("issue = %+v, want unavailable", snapshot.Issue)
	}
	if snapshot.DesiredScope != gateway.ScopeLoopback {
		t.Fatalf("desired scope = %q, want it untouched", snapshot.DesiredScope)
	}

	// A duplicate report from the same socket is ignored as well.
	eventsBefore = len(h.observer.recorded())
	current(gateway.StopLoopback)
	if got := len(h.observer.recorded()); got != eventsBefore {
		t.Fatalf("a duplicate stop callback emitted %d event(s)", got-eventsBefore)
	}

	// A retry restores service on the configured port.
	snapshot = h.manager.Rebind(h.ctx, "retry")
	requireServing(t, snapshot, gateway.ScopeLoopback, 2080)
	h.listener.requireInvariants(t)
}

// TestSuspendDrainsAndBlocksRebind covers the workspace restore window: the
// socket is drained, transitions wait, and nothing binds until the resume.
func TestSuspendDrainsAndBlocksRebind(t *testing.T) {
	h := newHarness(t, 1080, gateway.ScopeAllIPv4)
	snapshot := h.manager.Start(h.ctx, "start")
	requireServing(t, snapshot, gateway.ScopeAllIPv4, 1080)

	h.manager.Suspend(h.ctx)
	snapshot = h.manager.Snapshot()
	requireSilent(t, snapshot)
	if snapshot.Active {
		t.Fatal("a suspended gateway must not report itself active")
	}
	if _, live := h.listener.liveSpec(); live {
		t.Fatal("suspend left a socket installed")
	}
	if h.listener.drains == 0 {
		t.Fatal("suspend did not drain the listener")
	}
	if kind := h.observer.last().Kind; kind != gateway.EventSuspended {
		t.Fatalf("last event = %q, want suspended", kind)
	}

	// Every transition waits while suspended.
	bindsBefore := h.listener.bindCount()
	savesBefore := h.store.saveCount()
	h.ports.set(2080)
	if got := h.manager.Rebind(h.ctx, "during-suspend"); got.Listening || got.Active {
		t.Fatalf("Rebind served a suspended gateway: %+v", got)
	}
	if got := h.manager.SetExternalAccess(h.ctx, false, "during-suspend"); got.Listening {
		t.Fatalf("SetExternalAccess served a suspended gateway: %+v", got)
	}
	if got := h.manager.Start(h.ctx, "during-suspend"); got.Listening {
		t.Fatalf("Start served a suspended gateway: %+v", got)
	}
	if h.listener.bindCount() != bindsBefore {
		t.Fatalf("a suspended gateway bound %d socket(s)", h.listener.bindCount()-bindsBefore)
	}
	if h.store.saveCount() != savesBefore {
		t.Fatalf("a suspended gateway wrote %d policy row(s)", h.store.saveCount()-savesBefore)
	}

	// The restored workspace forces loopback and reads the restored port.
	snapshot = h.manager.ResumeAfterRestore(h.ctx, "restore")
	requireServing(t, snapshot, gateway.ScopeLoopback, 2080)
	if snapshot.DesiredScope != gateway.ScopeLoopback {
		t.Fatalf("desired scope = %q, want loopback after a restore", snapshot.DesiredScope)
	}
	if saved := h.store.saved(); saved.Scope != gateway.ScopeLoopback {
		t.Fatalf("stored policy = %q, want loopback after a restore", saved.Scope)
	}
	if spec, ok := h.listener.liveSpec(); !ok || spec.Scope != gateway.ScopeLoopback || spec.Port != 2080 {
		t.Fatalf("listener socket = %+v (live=%v), want loopback on the restored port 2080", spec, ok)
	}
	if kind := h.observer.last().Kind; kind != gateway.EventStarted {
		t.Fatalf("last event = %q, want started", kind)
	}
	h.listener.requireInvariants(t)
}

// TestResumeAfterRestoreReadsTheRestoredPortAndWarnsOnSave covers a restore that
// cannot persist the forced loopback: the socket still serves this machine.
func TestResumeAfterRestoreReadsTheRestoredPortAndWarnsOnSave(t *testing.T) {
	h := newHarness(t, 1080, gateway.ScopeLoopback)
	h.manager.Start(h.ctx, "start")
	h.manager.Suspend(h.ctx)
	h.ports.set(3080)
	h.store.setSaveErr(errors.New("locked"))
	snapshot := h.manager.ResumeAfterRestore(h.ctx, "restore")
	requireServing(t, snapshot, gateway.ScopeLoopback, 3080)
	if snapshot.Warning != gateway.WarningPolicyNotSaved {
		t.Fatalf("warning = %q, want %q", snapshot.Warning, gateway.WarningPolicyNotSaved)
	}
	h.listener.requireInvariants(t)
}

// TestShutdownPreventsFurtherBinding covers the quit path: no transition may
// install a socket afterwards, and a second Shutdown changes nothing.
func TestShutdownPreventsFurtherBinding(t *testing.T) {
	h := newHarness(t, 1080, gateway.ScopeLoopback)
	h.manager.Start(h.ctx, "start")
	stale := h.listener.stopper(0)

	h.manager.Shutdown()
	snapshot := h.manager.Snapshot()
	requireSilent(t, snapshot)
	if snapshot.Active {
		t.Fatal("a closed gateway must not report itself active")
	}
	if h.listener.shutdowns != 1 {
		t.Fatalf("listener shut down %d time(s), want 1", h.listener.shutdowns)
	}
	closedEvents := len(h.observer.recorded())
	if kind := h.observer.last().Kind; kind != gateway.EventClosed {
		t.Fatalf("last event = %q, want closed", kind)
	}

	h.manager.Shutdown()
	if h.listener.shutdowns != 1 {
		t.Fatalf("a second Shutdown shut the listener down %d time(s)", h.listener.shutdowns)
	}
	if got := len(h.observer.recorded()); got != closedEvents {
		t.Fatalf("a second Shutdown emitted %d event(s)", got-closedEvents)
	}

	bindsBefore := h.listener.bindCount()
	savesBefore := h.store.saveCount()
	for _, transition := range []struct {
		name string
		run  func()
	}{
		{"start", func() { h.manager.Start(h.ctx, "after-close") }},
		{"rebind", func() { h.manager.Rebind(h.ctx, "after-close") }},
		{"open", func() { h.manager.SetExternalAccess(h.ctx, true, "after-close") }},
		{"close", func() { h.manager.SetExternalAccess(h.ctx, false, "after-close") }},
		{"resume", func() { h.manager.ResumeAfterRestore(h.ctx, "after-close") }},
	} {
		transition.run()
		snapshot = h.manager.Snapshot()
		requireSilent(t, snapshot)
		if snapshot.Active {
			t.Fatalf("%s reactivated a closed gateway: %+v", transition.name, snapshot)
		}
	}
	h.manager.Suspend(h.ctx)
	if h.listener.bindCount() != bindsBefore {
		t.Fatalf("a closed gateway bound %d socket(s)", h.listener.bindCount()-bindsBefore)
	}
	if h.store.saveCount() != savesBefore {
		t.Fatalf("a closed gateway wrote %d policy row(s)", h.store.saveCount()-savesBefore)
	}

	stale(gateway.StopLoopback)
	if got := len(h.observer.recorded()); got != closedEvents {
		t.Fatalf("a stop callback after Shutdown emitted %d event(s)", got-closedEvents)
	}
	if _, live := h.listener.liveSpec(); live {
		t.Fatal("a socket is installed after Shutdown")
	}
}

// TestShutdownDuringBindDropsTheInstalledSocket covers the race the atomic latch
// exists for: quitting must return at once, and the bind that was in flight must
// not leave a socket behind.
func TestShutdownDuringBindDropsTheInstalledSocket(t *testing.T) {
	h := newHarness(t, 1080, gateway.ScopeLoopback)
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	h.listener.setHook(func(gateway.BindSpec) {
		once.Do(func() {
			close(entered)
			<-release
		})
	})

	started := make(chan gateway.Snapshot, 1)
	go func() { started <- h.manager.Start(h.ctx, "start-in-flight") }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Start never reached the listener")
	}

	quitted := make(chan struct{})
	go func() {
		h.manager.Shutdown()
		close(quitted)
	}()
	select {
	case <-quitted:
	case <-time.After(5 * time.Second):
		t.Fatal("Shutdown waited for the bind in flight")
	}

	close(release)
	var snapshot gateway.Snapshot
	select {
	case snapshot = <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("Start never returned after the bind completed")
	}
	requireSilent(t, snapshot)
	if snapshot.Active {
		t.Fatal("the in-flight start published an active gateway")
	}
	if got := h.manager.Snapshot(); got.Listening {
		t.Fatalf("the in-flight start left a listening snapshot: %+v", got)
	}
	if _, live := h.listener.liveSpec(); live {
		t.Fatal("the socket installed by the in-flight bind was not released")
	}
	for _, kind := range h.observer.kinds() {
		if kind == gateway.EventStarted {
			t.Fatal("an event reported a start that lost the race against Shutdown")
		}
	}
	if kind := h.observer.last().Kind; kind != gateway.EventClosed {
		t.Fatalf("last event = %q, want closed", kind)
	}
	h.listener.requireInvariants(t)
}

// TestObserverRunsOutsideLocks pins the notification contract: an observer may
// read the snapshot back and may even drive a transition, which is impossible
// while a lock is held around the callback.
func TestObserverRunsOutsideLocks(t *testing.T) {
	h := newHarness(t, 1080, gateway.ScopeLoopback)
	var nested sync.Once
	var nestedSnapshot gateway.Snapshot
	var observed gateway.Snapshot
	h.observer.onEvent = func(event gateway.Event) {
		// Snapshot takes the state read lock: it deadlocks unless the callback
		// runs outside stateMu.
		observed = h.observer.manager.Snapshot()
		if observed.Listening != event.Snapshot.Listening {
			t.Errorf("observer saw listening=%v for an event with listening=%v",
				observed.Listening, event.Snapshot.Listening)
		}
		// A transition takes opMu: it deadlocks unless the callback runs outside
		// opMu as well.
		nested.Do(func() { nestedSnapshot = h.observer.manager.Rebind(h.ctx, "from-observer") })
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		h.manager.Start(h.ctx, "start")
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Start deadlocked while notifying the observer")
	}
	if !observed.Active || !observed.Listening {
		t.Fatalf("the observer read %+v, want the started state", observed)
	}
	if !nestedSnapshot.Listening {
		t.Fatalf("a transition driven from an observer returned %+v", nestedSnapshot)
	}
	h.listener.requireInvariants(t)
}

// TestStartFallsBackToLoopbackWhenThePolicyIsUnusable pins the security default:
// a preference this package cannot read or understand never opens the port.
func TestStartFallsBackToLoopbackWhenThePolicyIsUnusable(t *testing.T) {
	t.Run("unreadable", func(t *testing.T) {
		h := newHarness(t, 1080, gateway.ScopeAllIPv4)
		h.store.setLoadErr(errors.New("corrupt"))
		snapshot := h.manager.Start(h.ctx, "start")
		requireServing(t, snapshot, gateway.ScopeLoopback, 1080)
		if snapshot.DesiredScope != gateway.ScopeLoopback {
			t.Fatalf("desired scope = %q, want loopback", snapshot.DesiredScope)
		}
	})
	t.Run("unknown scope", func(t *testing.T) {
		h := newHarness(t, 1080, gateway.BindScope("all_ipv6"))
		snapshot := h.manager.Start(h.ctx, "start")
		requireServing(t, snapshot, gateway.ScopeLoopback, 1080)
	})
	t.Run("unreadable port", func(t *testing.T) {
		h := newHarness(t, 1080, gateway.ScopeLoopback)
		h.ports.setErr(errors.New("no settings"))
		snapshot := h.manager.Start(h.ctx, "start")
		if snapshot.ConfiguredPort != 0 || snapshot.Port != 0 {
			t.Fatalf("ports = %d (configured %d), want 0 when the read fails",
				snapshot.Port, snapshot.ConfiguredPort)
		}
		if !snapshot.Listening {
			t.Fatalf("a failed port read must still bind: %+v", snapshot)
		}
	})
}

// TestExternalAccessBeforeStartRecordsIntent covers the window opened before the
// gateway starts: the choice is stored and the next Start honours it.
func TestExternalAccessBeforeStartRecordsIntent(t *testing.T) {
	h := newHarness(t, 1080, gateway.ScopeLoopback)
	snapshot := h.manager.SetExternalAccess(h.ctx, true, "open-early")
	if snapshot.Listening {
		t.Fatalf("external access bound a socket before Start: %+v", snapshot)
	}
	if snapshot.DesiredScope != gateway.ScopeAllIPv4 {
		t.Fatalf("desired scope = %q, want all_ipv4", snapshot.DesiredScope)
	}
	if saved := h.store.saved(); saved.Scope != gateway.ScopeAllIPv4 {
		t.Fatalf("stored policy = %q, want all_ipv4", saved.Scope)
	}
	if h.listener.bindCount() != 0 {
		t.Fatalf("SetExternalAccess bound %d socket(s) before Start", h.listener.bindCount())
	}
	snapshot = h.manager.Start(h.ctx, "start")
	requireServing(t, snapshot, gateway.ScopeAllIPv4, 1080)
	h.listener.requireInvariants(t)
}

// TestNewManagerIgnoresNilObserver pins that an optional observer is optional.
func TestNewManagerIgnoresNilObserver(t *testing.T) {
	listener := newFakeListener()
	ports := newFakePorts(1080)
	store := newFakeStore(gateway.ScopeLoopback)
	manager := gateway.NewManager(listener, ports, store, nil)
	defer manager.Shutdown()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	snapshot := manager.Start(ctx, "start")
	requireServing(t, snapshot, gateway.ScopeLoopback, 1080)
}

// TestFreshManagerReportsOurselfAsLoopbackBoundButInactive pins the zero state
// the window renders before the first Start.
func TestFreshManagerReportsLoopbackButInactive(t *testing.T) {
	h := newHarness(t, 1080, gateway.ScopeAllIPv4)
	snapshot := h.manager.Snapshot()
	if snapshot.Active || snapshot.Listening {
		t.Fatalf("a fresh gateway reports %+v", snapshot)
	}
	if snapshot.DesiredScope != gateway.ScopeLoopback {
		t.Fatalf("desired scope = %q, want loopback", snapshot.DesiredScope)
	}
	if snapshot.Issue != nil || snapshot.Warning != gateway.WarningNone {
		t.Fatalf("a fresh gateway reports issue=%v warning=%q", snapshot.Issue, snapshot.Warning)
	}
	if _, live := h.listener.liveSpec(); live {
		t.Fatal("a fresh gateway installed a socket")
	}
}

type fakeInterfaces struct {
	mu    sync.Mutex
	items []netaddr.ExternalInterface
}

func newFakeInterfaces(items ...netaddr.ExternalInterface) *fakeInterfaces {
	return &fakeInterfaces{items: append([]netaddr.ExternalInterface(nil), items...)}
}

func (f *fakeInterfaces) ListExternalInterfaces() []netaddr.ExternalInterface {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]netaddr.ExternalInterface(nil), f.items...)
}

func (f *fakeInterfaces) set(items ...netaddr.ExternalInterface) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items = append([]netaddr.ExternalInterface(nil), items...)
}

func newHarnessWithInterfaces(t *testing.T, port int, policy gateway.Policy, ifaces *fakeInterfaces) *harness {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	store := &fakeStore{policy: policy}
	h := &harness{
		t:        t,
		listener: newFakeListener(),
		ports:    newFakePorts(port),
		store:    store,
		observer: &fakeObserver{},
		ctx:      ctx,
	}
	h.manager = gateway.NewManagerWithOptions(
		h.listener,
		h.ports,
		h.store,
		gateway.WithInterfaceLister(ifaces),
		gateway.WithObserver(h.observer),
	)
	h.observer.manager = h.manager
	t.Cleanup(h.manager.Shutdown)
	return h
}

func TestSetExternalHostIdempotent(t *testing.T) {
	ifaces := newFakeInterfaces(
		netaddr.ExternalInterface{Name: "Tailscale", Address: "10.66.66.4"},
		netaddr.ExternalInterface{Name: "WLAN", Address: "192.168.1.10"},
	)
	h := newHarnessWithInterfaces(t, 27891, gateway.Policy{Scope: gateway.ScopeLoopback}, ifaces)
	h.manager.Start(h.ctx, "start")

	first, err := h.manager.SetExternalHost(h.ctx, "10.66.66.4", "nic-1")
	if err != nil {
		t.Fatalf("first SetExternalHost failed: %v", err)
	}
	requireServing(t, first, gateway.ScopeInterface, 27891)
	if first.ActualHost != "10.66.66.4" || first.DesiredHost != "10.66.66.4" {
		t.Fatalf("first = %+v, want host 10.66.66.4", first)
	}

	bindsBefore := h.listener.bindCount()
	drainsBefore := h.listener.drains
	savesBefore := h.store.saveCount()
	eventsBefore := len(h.observer.recorded())

	again, err := h.manager.SetExternalHost(h.ctx, "10.66.66.4", "nic-1-again")
	if err != nil {
		t.Fatalf("idempotent SetExternalHost failed: %v", err)
	}
	if again.ActualHost != "10.66.66.4" || again.ActualScope != gateway.ScopeInterface {
		t.Fatalf("again = %+v", again)
	}
	if h.listener.bindCount() != bindsBefore || h.listener.drains != drainsBefore || h.store.saveCount() != savesBefore || len(h.observer.recorded()) != eventsBefore {
		t.Fatalf("idempotent call caused work: binds=%d->%d drains=%d->%d saves=%d->%d events=%d->%d",
			bindsBefore, h.listener.bindCount(), drainsBefore, h.listener.drains, savesBefore, h.store.saveCount(), eventsBefore, len(h.observer.recorded()))
	}
	h.listener.requireInvariants(t)
}

func TestSwitchNICFailurePreservesPreviousNIC(t *testing.T) {
	ifaces := newFakeInterfaces(
		netaddr.ExternalInterface{Name: "Tailscale", Address: "10.66.66.4"},
		netaddr.ExternalInterface{Name: "WLAN", Address: "192.168.1.10"},
	)
	h := newHarnessWithInterfaces(t, 27891, gateway.Policy{Scope: gateway.ScopeLoopback}, ifaces)
	h.manager.Start(h.ctx, "start")

	first, err := h.manager.SetExternalHost(h.ctx, "10.66.66.4", "nic-1")
	if err != nil {
		t.Fatalf("bind NIC A failed: %v", err)
	}
	requireServing(t, first, gateway.ScopeInterface, 27891)

	h.listener.setFail(func(spec gateway.BindSpec) *gateway.BindError {
		if spec.Host == "192.168.1.10" {
			return &gateway.BindError{Kind: gateway.ErrKindConflict, Port: spec.Port, Owner: "other.exe (PID 99)"}
		}
		return nil
	})
	savesBefore := h.store.saveCount()
	drainsBefore := h.listener.drains

	after, bindErr := h.manager.SetExternalHost(h.ctx, "192.168.1.10", "nic-2-fail")
	if bindErr == nil || bindErr.Kind != gateway.ErrKindConflict {
		t.Fatalf("bindErr = %v, want conflict", bindErr)
	}
	requireServing(t, after, gateway.ScopeInterface, 27891)
	if after.ActualHost != "10.66.66.4" || after.DesiredHost != "10.66.66.4" {
		t.Fatalf("failed switch altered active NIC: %+v", after)
	}
	if h.store.saveCount() != savesBefore || h.store.saved().Host != "10.66.66.4" {
		t.Fatalf("failed switch altered saved policy: saves=%d->%d saved=%+v", savesBefore, h.store.saveCount(), h.store.saved())
	}
	if h.listener.drains != drainsBefore {
		t.Fatalf("failed NIC swap drained active NIC: drains=%d->%d", drainsBefore, h.listener.drains)
	}

	// Unlisted or invalid host also leaves NIC A untouched.
	if _, rejected := h.manager.SetExternalHost(h.ctx, "172.16.0.99", "unlisted"); rejected == nil || rejected.Kind != gateway.ErrKindUnavailable {
		t.Fatalf("unlisted host err = %v, want unavailable", rejected)
	}
	if _, rejected := h.manager.SetExternalHost(h.ctx, "127.0.0.1", "loopback"); rejected == nil || rejected.Kind != gateway.ErrKindUnavailable {
		t.Fatalf("loopback host err = %v, want unavailable", rejected)
	}
	if snap := h.manager.Snapshot(); snap.ActualHost != "10.66.66.4" || snap.ActualScope != gateway.ScopeInterface {
		t.Fatalf("rejected host altered snapshot: %+v", snap)
	}
	h.listener.requireInvariants(t)
}

func TestExternalStopDegradesToLoopbackFallback(t *testing.T) {
	ifaces := newFakeInterfaces(netaddr.ExternalInterface{Name: "WLAN", Address: "192.168.1.10"})
	h := newHarnessWithInterfaces(t, 27891, gateway.Policy{Scope: gateway.ScopeLoopback}, ifaces)
	h.manager.Start(h.ctx, "start")

	if _, err := h.manager.SetExternalHost(h.ctx, "192.168.1.10", "nic-1"); err != nil {
		t.Fatalf("bind NIC failed: %v", err)
	}
	stopper := h.listener.stopper(1)
	if stopper == nil {
		t.Fatal("missing stop callback for NIC bind")
	}

	// External slot drops while companion loopback remains serving.
	stopper(gateway.StopExternal)
	snap := h.manager.Snapshot()
	if !snap.Listening || snap.ActualScope != gateway.ScopeLoopback || snap.ActualHost != "127.0.0.1" || snap.Port != 27891 {
		t.Fatalf("after StopExternal snapshot = %+v, want listening loopback fallback", snap)
	}
	if snap.DesiredScope != gateway.ScopeInterface || snap.DesiredHost != "192.168.1.10" {
		t.Fatalf("after StopExternal desired = (%q, %q), want (interface, 192.168.1.10)", snap.DesiredScope, snap.DesiredHost)
	}
	if snap.Issue == nil || snap.Issue.Kind != gateway.ErrKindUnavailable {
		t.Fatalf("after StopExternal issue = %+v, want unavailable", snap.Issue)
	}
	if last := h.observer.last(); last.Kind != gateway.EventFallback {
		t.Fatalf("last event = %q, want fallback", last.Kind)
	}

	// If loopback subsequently drops too, the same generation still transitions to EventStopped.
	stopper(gateway.StopLoopback)
	requireSilent(t, h.manager.Snapshot())
	if last := h.observer.last(); last.Kind != gateway.EventStopped {
		t.Fatalf("after StopLoopback last event = %q, want stopped", last.Kind)
	}
	h.listener.requireInvariants(t)
}

func TestSetExternalAccessReusesRememberedHostAtomically(t *testing.T) {
	ifaces := newFakeInterfaces(
		netaddr.ExternalInterface{Name: "Tailscale", Address: "10.66.66.4"},
		netaddr.ExternalInterface{Name: "WLAN", Address: "192.168.1.10"},
	)
	h := newHarnessWithInterfaces(t, 27891, gateway.Policy{Scope: gateway.ScopeLoopback}, ifaces)
	h.manager.Start(h.ctx, "start")

	// First enable selects top-ranked interface.
	opened := h.manager.SetExternalAccess(h.ctx, true, "open-1")
	requireServing(t, opened, gateway.ScopeInterface, 27891)
	if opened.ActualHost != "10.66.66.4" {
		t.Fatalf("opened host = %q, want 10.66.66.4", opened.ActualHost)
	}

	// Switch to second NIC, then disable: DesiredHost is remembered.
	if _, err := h.manager.SetExternalHost(h.ctx, "192.168.1.10", "nic-2"); err != nil {
		t.Fatalf("switch to NIC 2 failed: %v", err)
	}
	closed := h.manager.SetExternalAccess(h.ctx, false, "off")
	requireServing(t, closed, gateway.ScopeLoopback, 27891)
	if closed.DesiredHost != "192.168.1.10" || closed.ActualHost != "127.0.0.1" {
		t.Fatalf("after disable = %+v", closed)
	}
	if saved := h.store.saved(); saved.Scope != gateway.ScopeLoopback || saved.Host != "192.168.1.10" {
		t.Fatalf("saved after disable = %+v, want loopback + 192.168.1.10", saved)
	}

	// Re-enabling while 192.168.1.10 is still present reuses it.
	reopened := h.manager.SetExternalAccess(h.ctx, true, "open-2")
	requireServing(t, reopened, gateway.ScopeInterface, 27891)
	if reopened.ActualHost != "192.168.1.10" {
		t.Fatalf("reopened host = %q, want remembered 192.168.1.10", reopened.ActualHost)
	}

	// Disable, remove 192.168.1.10 from detected interfaces, then re-enable: picks first available.
	h.manager.SetExternalAccess(h.ctx, false, "off-2")
	ifaces.set(netaddr.ExternalInterface{Name: "Tailscale", Address: "10.66.66.4"})
	reopenedFallback := h.manager.SetExternalAccess(h.ctx, true, "open-3")
	requireServing(t, reopenedFallback, gateway.ScopeInterface, 27891)
	if reopenedFallback.ActualHost != "10.66.66.4" {
		t.Fatalf("reopenedFallback host = %q, want 10.66.66.4", reopenedFallback.ActualHost)
	}

	// Restore resets both scope and remembered host.
	h.manager.Suspend(h.ctx)
	resumed := h.manager.ResumeAfterRestore(h.ctx, "restore")
	requireServing(t, resumed, gateway.ScopeLoopback, 27891)
	if resumed.DesiredHost != "" || resumed.ActualHost != "127.0.0.1" {
		t.Fatalf("resumed = %+v", resumed)
	}
	h.listener.requireInvariants(t)
}

func TestSetExternalAccessEmptyInterfacesFallsBackToLoopback(t *testing.T) {
	ifaces := newFakeInterfaces()
	h := newHarnessWithInterfaces(t, 27891, gateway.Policy{Scope: gateway.ScopeLoopback}, ifaces)
	h.manager.Start(h.ctx, "start")

	snap := h.manager.SetExternalAccess(h.ctx, true, "open-empty")
	if !snap.Listening || snap.ActualScope != gateway.ScopeLoopback || snap.ActualHost != "127.0.0.1" {
		t.Fatalf("empty interfaces must keep loopback serving, got %+v", snap)
	}
	if snap.DesiredScope != gateway.ScopeInterface || snap.Issue == nil || snap.Issue.Kind != gateway.ErrKindUnavailable {
		t.Fatalf("empty interfaces expected desired=interface + unavailable issue, got %+v", snap)
	}
	if h.listener.kindsBound(gateway.ScopeAllIPv4) != 0 {
		t.Fatal("empty interfaces must never widen to ScopeAllIPv4 (0.0.0.0)")
	}
	if last := h.observer.last(); last.Kind != gateway.EventFallback {
		t.Fatalf("last event = %q, want fallback", last.Kind)
	}
	h.listener.requireInvariants(t)
}

func TestStartLoadsPersistedInterfaceHostAndRebindsSingleNIC(t *testing.T) {
	ifaces := newFakeInterfaces(netaddr.ExternalInterface{Name: "Tailscale", Address: "10.66.66.4"})
	h := newHarnessWithInterfaces(t, 27891, gateway.Policy{Scope: gateway.ScopeInterface, Host: "10.66.66.4"}, ifaces)

	started := h.manager.Start(h.ctx, "start")
	requireServing(t, started, gateway.ScopeInterface, 27891)
	if started.ActualHost != "10.66.66.4" || started.DesiredHost != "10.66.66.4" {
		t.Fatalf("started = %+v", started)
	}

	h.ports.set(27900)
	rebound := h.manager.Rebind(h.ctx, "port-change")
	requireServing(t, rebound, gateway.ScopeInterface, 27900)
	if rebound.ActualHost != "10.66.66.4" || rebound.DesiredHost != "10.66.66.4" {
		t.Fatalf("rebound = %+v", rebound)
	}
	h.listener.requireInvariants(t)
}
