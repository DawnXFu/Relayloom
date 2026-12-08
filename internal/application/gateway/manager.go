package gateway

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// drainTimeout bounds one drain. A rebind releases the address before it binds
// again, so a single connection that never finishes must not hold the toggle,
// the suspend or the retry forever.
const drainTimeout = 5 * time.Second

// Manager is the subscription gateway state machine. It decides when the socket
// is bound, drained or released, and what the window sees in between; the
// listener does the socket work, the port source says where, and the policy
// store remembers the user's choice.
//
// The zero value is not usable: build one with NewManager.
type Manager struct {
	listener  Listener
	ports     PortReader
	store     PolicyStore
	observers []Observer

	// opMu serializes the lifecycle transitions: Start, SetExternalAccess,
	// Rebind, Suspend, ResumeAfterRestore and the unexpected-stop callback. It
	// is held across the listener and store calls, which is what makes a drain
	// and the bind that follows it one step for everybody else.
	opMu sync.Mutex

	// stateMu guards state and generation only. Every critical section under it
	// is a struct write, so Snapshot never waits for a bind, a drain or a
	// store write.
	stateMu sync.RWMutex
	state   Snapshot
	// generation identifies the socket currently installed. It advances on
	// every drain and bind, so a callback from an older socket is ignored.
	generation uint64

	// suspended reports that the gateway released its socket for a workspace
	// restore. It is guarded by opMu.
	suspended bool

	// closed is the permanent shutdown latch. It is atomic because Shutdown
	// must not wait for a bind retry that holds opMu.
	closed atomic.Bool
}

// NewManager assembles the state machine over the host's ports. The listener,
// the port source and the store are required; observers may be added, and a nil
// observer is ignored so a host can pass an optional collaborator.
func NewManager(listener Listener, ports PortReader, store PolicyStore, observers ...Observer) *Manager {
	manager := &Manager{listener: listener, ports: ports, store: store}
	manager.observers = make([]Observer, 0, len(observers))
	for _, observer := range observers {
		if observer != nil {
			manager.observers = append(manager.observers, observer)
		}
	}
	manager.state = Snapshot{DesiredScope: ScopeLoopback}
	return manager
}

// Snapshot returns the current state. It takes only the state read lock, so a
// window refresh never waits for a bind retry.
func (m *Manager) Snapshot() Snapshot {
	return m.snapshot()
}

// Start loads the saved scope and the configured port and binds the gateway.
// A missing, unreadable or invalid policy starts on loopback: a preference this
// package cannot read never opens the port to the network. A second Start while
// the gateway is already serving is a no-op; a Start after a failed binding
// retries it.
func (m *Manager) Start(ctx context.Context, seq string) Snapshot {
	ctx = useContext(ctx)
	m.opMu.Lock()
	events := m.startLocked(ctx, seq)
	snapshot := m.snapshot()
	m.opMu.Unlock()
	m.emit(events)
	return snapshot
}

// SetExternalAccess turns external access on or off. Enabling persists the
// choice and then binds 0.0.0.0, falling back to loopback when the external
// address cannot be taken. Disabling closes the exposure first — the socket is
// drained and rebound to 127.0.0.1 before anything is written — because a policy
// write that fails must never leave the gateway reachable from the network.
func (m *Manager) SetExternalAccess(ctx context.Context, enabled bool, seq string) Snapshot {
	ctx = useContext(ctx)
	m.opMu.Lock()
	events := m.setExternalAccessLocked(ctx, enabled, seq)
	snapshot := m.snapshot()
	m.opMu.Unlock()
	m.emit(events)
	return snapshot
}

// Rebind re-reads the port from the port source and binds the desired scope
// again. It is the retry path: after a failed external bind, after a socket that
// stopped, and after the host moved the subscription to another port. It does
// nothing while the gateway is closed, suspended or not started.
func (m *Manager) Rebind(ctx context.Context, seq string) Snapshot {
	ctx = useContext(ctx)
	m.opMu.Lock()
	events := m.rebindLocked(ctx, seq)
	snapshot := m.snapshot()
	m.opMu.Unlock()
	m.emit(events)
	return snapshot
}

// Suspend releases the socket for a workspace restore. The listener is drained
// so in-flight subscription reads finish first; because opMu stays taken for the
// length of the drain, a concurrent Rebind waits instead of binding over the
// workspace being replaced.
func (m *Manager) Suspend(ctx context.Context) {
	ctx = useContext(ctx)
	m.opMu.Lock()
	events := m.suspendLocked(ctx)
	m.opMu.Unlock()
	m.emit(events)
}

// ResumeAfterRestore binds the restored workspace. External access is forced
// back to loopback and saved as such: a restored workspace is a new host, and a
// stale preference must not re-expose it. The restored port is read from the
// port source, never from a value the caller kept.
func (m *Manager) ResumeAfterRestore(ctx context.Context, seq string) Snapshot {
	ctx = useContext(ctx)
	m.opMu.Lock()
	events := m.resumeLocked(ctx, seq)
	snapshot := m.snapshot()
	m.opMu.Unlock()
	m.emit(events)
	return snapshot
}

// Shutdown releases the socket and ends the gateway for good. It does not take
// opMu, so quitting is never blocked by a bind retry; a transition that is
// already inside one sees the latch, drops the socket it just installed and
// publishes nothing. Shutdown is idempotent, and no event follows the closed one.
func (m *Manager) Shutdown() {
	if !m.closed.CompareAndSwap(false, true) {
		return
	}
	// Retire before closing, so a stop report the listener raises on the way
	// down is already stale and cannot publish a second event.
	m.bump()
	m.listener.Shutdown()
	snapshot := m.updateState(func(state *Snapshot) {
		state.Active = false
		state.Listening = false
		state.ActualScope = ""
		state.Port = 0
	})
	m.emit([]Event{{Kind: EventClosed, Snapshot: snapshot}})
}

// startLocked is Start without the locking or the notification.
func (m *Manager) startLocked(ctx context.Context, seq string) []Event {
	if m.closed.Load() || m.suspended {
		// A suspended gateway is waiting for the workspace restore to finish;
		// only ResumeAfterRestore may bind it again.
		return nil
	}
	if state := m.currentState(); state.Active && state.Listening {
		return nil
	}
	policy := m.loadPolicy(ctx)
	port := m.readPort(ctx, m.currentState().ConfiguredPort)
	m.updateState(func(state *Snapshot) {
		state.Active = true
		state.DesiredScope = policy.Scope
		state.ConfiguredPort = port
	})
	return m.apply(ctx, seq, policy.Scope, port, EventStarted)
}

// setExternalAccessLocked is SetExternalAccess without the locking or the
// notification.
func (m *Manager) setExternalAccessLocked(ctx context.Context, enabled bool, seq string) []Event {
	if m.closed.Load() || m.suspended {
		return nil
	}
	scope := ScopeLoopback
	if enabled {
		scope = ScopeAllIPv4
	}
	state := m.currentState()
	if !state.Active {
		// Nothing is bound yet: remember the choice so the next Start honours
		// it, but install no socket.
		m.updateState(func(state *Snapshot) { state.DesiredScope = scope })
		m.persistPolicy(ctx, scope)
		return nil
	}
	if !enabled {
		// Closing exposure comes first and does not depend on the write. The
		// fallback scope is loopback, so there is nothing to fall back to: a
		// failed bind leaves the gateway not listening rather than exposed.
		m.updateState(func(state *Snapshot) { state.DesiredScope = scope })
		events := m.apply(ctx, seq, scope, state.ConfiguredPort, EventRebound)
		m.persistPolicy(ctx, scope)
		return m.stamp(events)
	}
	m.updateState(func(state *Snapshot) { state.DesiredScope = scope })
	m.persistPolicy(ctx, scope)
	return m.apply(ctx, seq, scope, state.ConfiguredPort, EventRebound)
}

// rebindLocked is Rebind without the locking or the notification.
func (m *Manager) rebindLocked(ctx context.Context, seq string) []Event {
	state := m.currentState()
	if m.closed.Load() || m.suspended || !state.Active {
		return nil
	}
	port := m.readPort(ctx, state.ConfiguredPort)
	m.updateState(func(state *Snapshot) { state.ConfiguredPort = port })
	if state.Listening && state.ActualScope == state.DesiredScope && state.Port == port {
		return nil
	}
	return m.apply(ctx, seq, state.DesiredScope, port, EventRebound)
}

// suspendLocked is Suspend without the locking or the notification.
func (m *Manager) suspendLocked(ctx context.Context) []Event {
	if m.closed.Load() || m.suspended {
		return nil
	}
	if !m.currentState().Active {
		return nil
	}
	m.suspended = true
	m.retire(ctx)
	snapshot := m.updateState(func(state *Snapshot) {
		state.Active = false
		state.Listening = false
		state.ActualScope = ""
		state.Port = 0
	})
	return []Event{{Kind: EventSuspended, Snapshot: snapshot}}
}

// resumeLocked is ResumeAfterRestore without the locking or the notification.
func (m *Manager) resumeLocked(ctx context.Context, seq string) []Event {
	if m.closed.Load() {
		return nil
	}
	m.suspended = false
	// Reset before binding, so a failed resume still leaves the restored
	// workspace private.
	m.persistPolicy(ctx, ScopeLoopback)
	port := m.readPort(ctx, m.currentState().ConfiguredPort)
	m.updateState(func(state *Snapshot) {
		state.Active = true
		state.DesiredScope = ScopeLoopback
		state.ConfiguredPort = port
	})
	return m.stamp(m.apply(ctx, seq, ScopeLoopback, port, EventStarted))
}

// apply drains the installed socket and binds the wanted scope, falling back to
// loopback when an external bind fails. It runs with opMu held and never
// notifies: the events it returns are emitted once the lock is released.
func (m *Manager) apply(ctx context.Context, seq string, scope BindScope, port int, kind TransitionKind) []Event {
	if m.closed.Load() {
		return nil
	}
	cause := m.install(ctx, BindSpec{Scope: scope, Port: port})
	if cause == nil {
		snapshot, ok := m.publish(func(state *Snapshot) {
			state.Listening = true
			state.ActualScope = scope
			state.Port = port
			state.Issue = nil
		})
		if !ok {
			// A shutdown raced the bind. Release the socket instead of
			// advertising one nobody may use.
			m.listener.Shutdown()
			return nil
		}
		return []Event{{Kind: kind, Seq: seq, Snapshot: snapshot}}
	}
	if scope == ScopeAllIPv4 {
		// The address is usually taken by a firewall or by the same port on
		// another adapter, so keep serving this machine and report both scopes
		// in the snapshot the event carries.
		fallback := m.install(ctx, BindSpec{Scope: ScopeLoopback, Port: port})
		if fallback == nil {
			snapshot, ok := m.publish(func(state *Snapshot) {
				state.Listening = true
				state.ActualScope = ScopeLoopback
				state.Port = port
				state.Issue = cause
			})
			if !ok {
				m.listener.Shutdown()
				return nil
			}
			return []Event{{Kind: EventFallback, Seq: seq, Snapshot: snapshot, Error: cause}}
		}
		// Report the attempt that decided the outcome: loopback is the address
		// the gateway cannot serve, so nothing is listening.
		cause = fallback
	}
	snapshot, ok := m.publish(func(state *Snapshot) {
		state.Listening = false
		state.ActualScope = ""
		state.Port = 0
		state.Issue = cause
	})
	if !ok {
		return nil
	}
	return []Event{{Kind: EventFailed, Seq: seq, Snapshot: snapshot, Error: cause}}
}

// install retires the installed socket and binds the wanted one. The drain
// always runs first, which is what lets 127.0.0.1 and 0.0.0.0 take turns on the
// same port instead of conflicting with each other. The bind is stamped with a
// fresh generation, so a report from the retired socket is ignored.
func (m *Manager) install(ctx context.Context, spec BindSpec) *BindError {
	m.retire(ctx)
	generation, closed := m.nextGeneration()
	if closed {
		return &BindError{Kind: ErrKindClosed, Port: spec.Port}
	}
	return m.listener.Bind(spec, m.stoppedCallback(generation))
}

// retire invalidates the callbacks of the installed socket and drains it. It
// runs with opMu held.
func (m *Manager) retire(ctx context.Context) {
	m.bump()
	drainCtx, cancel := context.WithTimeout(ctx, drainTimeout)
	m.listener.Drain(drainCtx)
	cancel()
}

// stoppedCallback returns the closure the listener calls when its socket stops
// on its own. The generation it captured decides whether the report still
// describes the socket this manager owns.
func (m *Manager) stoppedCallback(generation uint64) func() {
	return func() { m.handleStopped(generation) }
}

// handleStopped publishes an unexpected stop. A report from a retired socket, or
// one that arrives while the gateway is suspended or closed, is dropped: the
// socket that made it is not the one serving any more.
func (m *Manager) handleStopped(generation uint64) {
	if m.closed.Load() {
		return
	}
	m.opMu.Lock()
	if m.closed.Load() || m.suspended || generation != m.currentGeneration() {
		m.opMu.Unlock()
		return
	}
	// Retire the reporting socket so a second report from it is ignored, then
	// publish the loss. The desired scope is untouched: Rebind retries it.
	m.bump()
	issue := &BindError{Kind: ErrKindUnavailable, Port: m.currentState().ConfiguredPort}
	snapshot, ok := m.publish(func(state *Snapshot) {
		state.Listening = false
		state.ActualScope = ""
		state.Port = 0
		state.Issue = issue
	})
	m.opMu.Unlock()
	if !ok {
		// The publish was refused because Shutdown won; the closed event is the
		// one observers need, and this one is dropped.
		return
	}
	m.emit([]Event{{Kind: EventStopped, Snapshot: snapshot, Error: issue}})
}

// loadPolicy reads the saved scope, treating a failed read or an unknown value
// as loopback.
func (m *Manager) loadPolicy(ctx context.Context) Policy {
	policy, err := m.store.Load(ctx)
	if err != nil || !policy.Scope.Valid() {
		return Policy{Scope: ScopeLoopback}
	}
	return Policy{Scope: policy.Scope}
}

// persistPolicy writes the scope and records whether the write landed. A refused
// write is a warning, never a rollback: the socket already serves the scope the
// user asked for, and re-exposing the gateway to match a stale preference would
// be worse than a preference that is one save behind.
func (m *Manager) persistPolicy(ctx context.Context, scope BindScope) {
	err := m.store.Save(ctx, Policy{Scope: scope})
	m.updateState(func(state *Snapshot) {
		if err != nil {
			state.Warning = WarningPolicyNotSaved
			return
		}
		state.Warning = WarningNone
	})
}

// readPort asks the host for the current subscription port. A failed or
// nonsensical read keeps the last known port, so a retry still targets the
// address the host published instead of port zero.
func (m *Manager) readPort(ctx context.Context, fallback int) int {
	port, err := m.ports.SubscriptionPort(ctx)
	if err != nil || port <= 0 {
		return fallback
	}
	return port
}

// stamp refreshes the last event of a transition with the state that transition
// ended in, so a warning a later step recorded is visible to an observer that
// only reads the event.
func (m *Manager) stamp(events []Event) []Event {
	if len(events) == 0 {
		return events
	}
	events[len(events)-1].Snapshot = m.currentState()
	return events
}

// emit delivers the events of one transition. It is called after opMu and
// stateMu are released, so an observer may read Snapshot back, and it is called
// on the goroutine that drove the transition, so the ordering between a
// transition and its event holds for a sequential caller.
func (m *Manager) emit(events []Event) {
	if len(events) == 0 || len(m.observers) == 0 {
		return
	}
	for _, event := range events {
		event.Snapshot = cloneSnapshot(event.Snapshot)
		if event.Error != nil {
			issue := *event.Error
			event.Error = &issue
		}
		for _, observer := range m.observers {
			observer.OnGatewayEvent(event)
		}
	}
}

// snapshot reads the state under the read lock. The returned snapshot owns its
// Issue, so a caller cannot write through to the state.
func (m *Manager) snapshot() Snapshot {
	m.stateMu.RLock()
	snapshot := m.state
	m.stateMu.RUnlock()
	return cloneSnapshot(snapshot)
}

// currentState reads the state without cloneSnapshot. Callers copy the values
// they keep; the Issue pointer is shared and never written after construction.
func (m *Manager) currentState() Snapshot {
	m.stateMu.RLock()
	state := m.state
	m.stateMu.RUnlock()
	return state
}

// cloneSnapshot returns a snapshot whose Issue is its own, so a caller cannot
// mutate the state through a pointer it was handed.
func cloneSnapshot(snapshot Snapshot) Snapshot {
	if snapshot.Issue != nil {
		issue := *snapshot.Issue
		snapshot.Issue = &issue
	}
	return snapshot
}

// updateState applies one mutation and returns the resulting snapshot.
func (m *Manager) updateState(apply func(*Snapshot)) Snapshot {
	m.stateMu.Lock()
	apply(&m.state)
	snapshot := cloneSnapshot(m.state)
	m.stateMu.Unlock()
	return snapshot
}

// publish applies one mutation unless the gateway has closed. Both the check and
// the write happen under stateMu, which is what keeps a transition that raced
// Shutdown from resurrecting a released socket: whichever critical section comes
// second sees the latch, and Shutdown's section clears whatever landed first.
func (m *Manager) publish(apply func(*Snapshot)) (Snapshot, bool) {
	m.stateMu.Lock()
	if m.closed.Load() {
		snapshot := cloneSnapshot(m.state)
		m.stateMu.Unlock()
		return snapshot, false
	}
	apply(&m.state)
	snapshot := cloneSnapshot(m.state)
	m.stateMu.Unlock()
	return snapshot, true
}

// bump advances the generation, invalidating every callback still outstanding.
func (m *Manager) bump() {
	m.stateMu.Lock()
	m.generation++
	m.stateMu.Unlock()
}

// nextGeneration advances the generation and reports whether the gateway closed
// first, so a bind can be refused in the same critical section that stamped it.
func (m *Manager) nextGeneration() (uint64, bool) {
	m.stateMu.Lock()
	m.generation++
	generation := m.generation
	closed := m.closed.Load()
	m.stateMu.Unlock()
	return generation, closed
}

// currentGeneration reports the generation of the installed socket.
func (m *Manager) currentGeneration() uint64 {
	m.stateMu.RLock()
	generation := m.generation
	m.stateMu.RUnlock()
	return generation
}

// useContext keeps a nil context from panicking inside context.WithTimeout. A
// host that passes nothing means "no deadline".
func useContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
