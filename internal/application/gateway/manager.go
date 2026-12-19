package gateway

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"relayloom/internal/domain/netaddr"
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
	listener   Listener
	ports      PortReader
	store      PolicyStore
	interfaces InterfaceLister
	observers  []Observer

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

// ManagerOption configures optional collaborators on a gateway Manager.
type ManagerOption func(*Manager)

// WithInterfaceLister supplies the host's external network-interface lister so
// Manager owns single-NIC selection and remembered-host reuse atomically.
func WithInterfaceLister(lister InterfaceLister) ManagerOption {
	return func(m *Manager) {
		m.interfaces = lister
	}
}

// WithObserver registers a lifecycle event observer. Nil observers are ignored.
func WithObserver(observer Observer) ManagerOption {
	return func(m *Manager) {
		if observer != nil {
			m.observers = append(m.observers, observer)
		}
	}
}

// NewManager assembles the state machine over the host's ports. The listener,
// the port source and the store are required; observers may be added, and a nil
// observer is ignored so a host can pass an optional collaborator.
func NewManager(listener Listener, ports PortReader, store PolicyStore, observers ...Observer) *Manager {
	opts := make([]ManagerOption, 0, len(observers))
	for _, observer := range observers {
		if observer != nil {
			opts = append(opts, WithObserver(observer))
		}
	}
	return NewManagerWithOptions(listener, ports, store, opts...)
}

// NewManagerWithOptions assembles the state machine with optional collaborators
// such as InterfaceLister and lifecycle observers.
func NewManagerWithOptions(listener Listener, ports PortReader, store PolicyStore, opts ...ManagerOption) *Manager {
	manager := &Manager{listener: listener, ports: ports, store: store}
	for _, opt := range opts {
		if opt != nil {
			opt(manager)
		}
	}
	manager.state = Snapshot{DesiredScope: ScopeLoopback}
	return manager
}

// Interfaces returns the ranked concrete external IPv4 interfaces currently
// available on the host. It runs without holding opMu or stateMu.
func (m *Manager) Interfaces() []netaddr.ExternalInterface {
	if m.interfaces == nil {
		return nil
	}
	return m.interfaces.ListExternalInterfaces()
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

// SetExternalAccess turns external access on or off. When an InterfaceLister is
// configured, enabling atomically picks the remembered interface host if still
// present or the top-ranked detected interface and binds ScopeInterface (falling
// back to loopback without widening to 0.0.0.0 if no interface is available).
// Disabling closes the exposure first — the socket is drained and rebound to
// 127.0.0.1 before anything is written — because a policy write that fails must
// never leave the gateway reachable from the network.
func (m *Manager) SetExternalAccess(ctx context.Context, enabled bool, seq string) Snapshot {
	ctx = useContext(ctx)
	m.opMu.Lock()
	events := m.setExternalAccessLocked(ctx, enabled, seq)
	snapshot := m.snapshot()
	m.opMu.Unlock()
	m.emit(events)
	return snapshot
}

// SetExternalHost binds external access to one concrete IPv4 interface address.
// If already serving another concrete interface on the same port, the swap runs
// without tearing down the active interface first: a failed bind leaves the
// previous interface and saved policy intact and returns the bind error.
func (m *Manager) SetExternalHost(ctx context.Context, host string, seq string) (Snapshot, *BindError) {
	ctx = useContext(ctx)
	m.opMu.Lock()
	events, bindErr := m.setExternalHostLocked(ctx, host, seq, true)
	snapshot := m.snapshot()
	m.opMu.Unlock()
	m.emit(events)
	return snapshot, bindErr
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
		state.ActualHost = ""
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
		state.DesiredHost = policy.Host
		state.ConfiguredPort = port
	})
	return m.apply(ctx, seq, policy.Scope, policy.Host, port, EventStarted)
}

// setExternalAccessLocked is SetExternalAccess without locking or notification.
func (m *Manager) setExternalAccessLocked(ctx context.Context, enabled bool, seq string) []Event {
	if m.closed.Load() || m.suspended {
		return nil
	}
	state := m.currentState()
	if !enabled {
		rememberedHost := ""
		if netaddr.IsConcreteExternalIPv4(state.DesiredHost) {
			rememberedHost = strings.TrimSpace(state.DesiredHost)
		}
		if !state.Active {
			m.updateState(func(s *Snapshot) {
				s.DesiredScope = ScopeLoopback
				s.DesiredHost = rememberedHost
			})
			m.persistPolicy(ctx, Policy{Scope: ScopeLoopback, Host: rememberedHost})
			return nil
		}
		if state.Warning == WarningNone && state.Listening && state.DesiredScope == ScopeLoopback && state.ActualScope == ScopeLoopback && state.ActualHost == "127.0.0.1" && state.Port == state.ConfiguredPort && state.Issue == nil {
			return nil
		}
		// Closing exposure comes first and does not depend on the write.
		m.updateState(func(s *Snapshot) {
			s.DesiredScope = ScopeLoopback
			s.DesiredHost = rememberedHost
		})
		events := m.apply(ctx, seq, ScopeLoopback, "", state.ConfiguredPort, EventRebound)
		m.persistPolicy(ctx, Policy{Scope: ScopeLoopback, Host: rememberedHost})
		return m.stamp(events)
	}
	if m.interfaces != nil {
		detected := m.interfaces.ListExternalInterfaces()
		if len(detected) == 0 {
			return m.fallbackNoInterfacesLocked(ctx, seq)
		}
		chosen := pickDetectedHost(detected, state.DesiredHost)
		events, _ := m.setExternalHostLocked(ctx, chosen, seq, false)
		return events
	}
	// Legacy headless path when no InterfaceLister is configured: preserve
	// ScopeAllIPv4 (0.0.0.0) semantics.
	if !state.Active {
		m.updateState(func(s *Snapshot) {
			s.DesiredScope = ScopeAllIPv4
			s.DesiredHost = ""
		})
		m.persistPolicy(ctx, Policy{Scope: ScopeAllIPv4})
		return nil
	}
	m.updateState(func(s *Snapshot) {
		s.DesiredScope = ScopeAllIPv4
		s.DesiredHost = ""
	})
	m.persistPolicy(ctx, Policy{Scope: ScopeAllIPv4})
	return m.apply(ctx, seq, ScopeAllIPv4, "", state.ConfiguredPort, EventRebound)
}

// setExternalHostLocked is SetExternalHost without locking or notification.
func (m *Manager) setExternalHostLocked(ctx context.Context, host string, seq string, checkDetected bool) ([]Event, *BindError) {
	trimmed := strings.TrimSpace(host)
	state := m.currentState()
	if m.closed.Load() {
		return nil, &BindError{Kind: ErrKindClosed, Port: state.ConfiguredPort}
	}
	if m.suspended {
		return nil, &BindError{Kind: ErrKindUnavailable, Port: state.ConfiguredPort}
	}
	if !netaddr.IsConcreteExternalIPv4(trimmed) {
		return nil, &BindError{Kind: ErrKindUnavailable, Port: state.ConfiguredPort}
	}
	if checkDetected && m.interfaces != nil {
		detected := m.interfaces.ListExternalInterfaces()
		if !hasDetectedHost(detected, trimmed) {
			return nil, &BindError{Kind: ErrKindUnavailable, Port: state.ConfiguredPort}
		}
	}
	if state.Active && state.Listening && state.DesiredScope == ScopeInterface && state.ActualScope == ScopeInterface && state.DesiredHost == trimmed && state.ActualHost == trimmed && state.Port == state.ConfiguredPort && state.Issue == nil && state.Warning == WarningNone {
		return nil, nil
	}
	if !state.Active {
		m.updateState(func(s *Snapshot) {
			s.DesiredScope = ScopeInterface
			s.DesiredHost = trimmed
		})
		m.persistPolicy(ctx, Policy{Scope: ScopeInterface, Host: trimmed})
		return nil, nil
	}
	// Zero-downtime single-NIC swap on the same port: bind NIC B before closing
	// NIC A so a failed switch preserves NIC A, loopback, and saved prefs.
	if state.Listening && state.ActualScope == ScopeInterface && state.Port == state.ConfiguredPort && state.ActualHost != trimmed {
		prevGen, closed := m.generationSnapshot()
		if closed {
			return nil, &BindError{Kind: ErrKindClosed, Port: state.ConfiguredPort}
		}
		candGen := prevGen + 1
		cause := m.listener.Bind(BindSpec{Scope: ScopeInterface, Host: trimmed, Port: state.ConfiguredPort}, m.stoppedCallback(candGen))
		if cause != nil {
			return nil, cause
		}
		snapshot, ok := m.publishWithGeneration(candGen, func(s *Snapshot) {
			s.Listening = true
			s.DesiredScope = ScopeInterface
			s.DesiredHost = trimmed
			s.ActualScope = ScopeInterface
			s.ActualHost = trimmed
			s.Port = state.ConfiguredPort
			s.Issue = nil
		})
		if !ok {
			m.listener.Shutdown()
			return nil, &BindError{Kind: ErrKindClosed, Port: state.ConfiguredPort}
		}
		m.persistPolicy(ctx, Policy{Scope: ScopeInterface, Host: trimmed})
		return m.stamp([]Event{{Kind: EventRebound, Seq: seq, Snapshot: snapshot}}), nil
	}
	m.updateState(func(s *Snapshot) {
		s.DesiredScope = ScopeInterface
		s.DesiredHost = trimmed
	})
	m.persistPolicy(ctx, Policy{Scope: ScopeInterface, Host: trimmed})
	events := m.apply(ctx, seq, ScopeInterface, trimmed, state.ConfiguredPort, EventRebound)
	var bindErr *BindError
	if len(events) > 0 && events[len(events)-1].Error != nil {
		bindErr = events[len(events)-1].Error
	}
	return events, bindErr
}

// fallbackNoInterfacesLocked handles enabling external access when no concrete
// external IPv4 interface is currently available, keeping loopback serving
// without widening to 0.0.0.0 or writing an invalid policy.
func (m *Manager) fallbackNoInterfacesLocked(ctx context.Context, seq string) []Event {
	state := m.currentState()
	if !state.Active {
		return nil
	}
	issue := &BindError{Kind: ErrKindUnavailable, Port: state.ConfiguredPort}
	if state.Listening && state.ActualScope == ScopeLoopback && state.Port == state.ConfiguredPort {
		snapshot, ok := m.publish(func(s *Snapshot) {
			s.DesiredScope = ScopeInterface
			s.ActualScope = ScopeLoopback
			s.ActualHost = "127.0.0.1"
			s.Issue = issue
		})
		if !ok {
			return nil
		}
		return []Event{{Kind: EventFallback, Seq: seq, Snapshot: snapshot, Error: issue}}
	}
	m.updateState(func(s *Snapshot) {
		s.DesiredScope = ScopeInterface
	})
	fallback := m.install(ctx, BindSpec{Scope: ScopeLoopback, Port: state.ConfiguredPort})
	if fallback == nil {
		snapshot, ok := m.publish(func(s *Snapshot) {
			s.Listening = true
			s.ActualScope = ScopeLoopback
			s.ActualHost = "127.0.0.1"
			s.Port = state.ConfiguredPort
			s.Issue = issue
		})
		if !ok {
			m.listener.Shutdown()
			return nil
		}
		return []Event{{Kind: EventFallback, Seq: seq, Snapshot: snapshot, Error: issue}}
	}
	snapshot, ok := m.publish(func(s *Snapshot) {
		s.Listening = false
		s.ActualScope = ""
		s.ActualHost = ""
		s.Port = 0
		s.Issue = fallback
	})
	if !ok {
		return nil
	}
	return []Event{{Kind: EventFailed, Seq: seq, Snapshot: snapshot, Error: fallback}}
}

// rebindLocked is Rebind without the locking or the notification.
func (m *Manager) rebindLocked(ctx context.Context, seq string) []Event {
	state := m.currentState()
	if m.closed.Load() || m.suspended || !state.Active {
		return nil
	}
	port := m.readPort(ctx, state.ConfiguredPort)
	m.updateState(func(s *Snapshot) { s.ConfiguredPort = port })
	desiredHost := state.DesiredHost
	if state.DesiredScope == ScopeInterface && !netaddr.IsConcreteExternalIPv4(desiredHost) {
		if m.interfaces != nil {
			if detected := m.interfaces.ListExternalInterfaces(); len(detected) > 0 {
				desiredHost = detected[0].Address
				m.updateState(func(s *Snapshot) { s.DesiredHost = desiredHost })
				m.persistPolicy(ctx, Policy{Scope: ScopeInterface, Host: desiredHost})
			} else {
				return m.fallbackNoInterfacesLocked(ctx, seq)
			}
		}
	}
	expectedHost := actualHostFor(state.DesiredScope, desiredHost)
	if state.Listening && state.ActualScope == state.DesiredScope && state.ActualHost == expectedHost && state.Port == port {
		return nil
	}
	return m.apply(ctx, seq, state.DesiredScope, desiredHost, port, EventRebound)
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
		state.ActualHost = ""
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
	m.persistPolicy(ctx, Policy{Scope: ScopeLoopback})
	port := m.readPort(ctx, m.currentState().ConfiguredPort)
	m.updateState(func(state *Snapshot) {
		state.Active = true
		state.DesiredScope = ScopeLoopback
		state.DesiredHost = ""
		state.ConfiguredPort = port
	})
	return m.stamp(m.apply(ctx, seq, ScopeLoopback, "", port, EventStarted))
}

// apply drains the installed socket and binds the wanted scope, falling back to
// loopback when an external bind fails. It runs with opMu held and never
// notifies: the events it returns are emitted once the lock is released.
func (m *Manager) apply(ctx context.Context, seq string, scope BindScope, host string, port int, kind TransitionKind) []Event {
	if m.closed.Load() {
		return nil
	}
	bindHost := ""
	if scope.IsExternal() {
		bindHost = strings.TrimSpace(host)
	}
	var cause *BindError
	if scope == ScopeInterface && !netaddr.IsConcreteExternalIPv4(bindHost) {
		cause = &BindError{Kind: ErrKindUnavailable, Port: port}
	} else {
		cause = m.install(ctx, BindSpec{Scope: scope, Host: bindHost, Port: port})
	}
	if cause == nil {
		actualHost := actualHostFor(scope, bindHost)
		snapshot, ok := m.publish(func(state *Snapshot) {
			state.Listening = true
			state.ActualScope = scope
			state.ActualHost = actualHost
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
	if scope.IsExternal() {
		// The address is usually taken by a firewall or by the same port on
		// another adapter, so keep serving this machine and report both scopes
		// in the snapshot the event carries.
		fallback := m.install(ctx, BindSpec{Scope: ScopeLoopback, Port: port})
		if fallback == nil {
			snapshot, ok := m.publish(func(state *Snapshot) {
				state.Listening = true
				state.ActualScope = ScopeLoopback
				state.ActualHost = "127.0.0.1"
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
		state.ActualHost = ""
		state.Port = 0
		state.Issue = cause
	})
	if !ok {
		return nil
	}
	return []Event{{Kind: EventFailed, Seq: seq, Snapshot: snapshot, Error: cause}}
}

func actualHostFor(scope BindScope, host string) string {
	if !scope.IsExternal() {
		return "127.0.0.1"
	}
	if trimmed := strings.TrimSpace(host); trimmed != "" {
		return trimmed
	}
	return "0.0.0.0"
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
func (m *Manager) stoppedCallback(generation uint64) func(StopKind) {
	return func(kind StopKind) { m.handleStopped(generation, kind) }
}

// handleStopped publishes an unexpected stop. A report from a retired socket, or
// one that arrives while the gateway is suspended or closed, is dropped: the
// socket that made it is not the one serving any more. When only the external
// single-NIC listener stops while loopback remains alive, the gateway degrades
// cleanly to EventFallback on 127.0.0.1 instead of reporting not listening.
func (m *Manager) handleStopped(generation uint64, kind StopKind) {
	if m.closed.Load() {
		return
	}
	m.opMu.Lock()
	if m.closed.Load() || m.suspended || generation != m.currentGeneration() {
		m.opMu.Unlock()
		return
	}
	state := m.currentState()
	if kind == StopExternal && state.Listening && state.ActualScope == ScopeInterface {
		issue := &BindError{Kind: ErrKindUnavailable, Port: state.Port}
		snapshot, ok := m.publish(func(s *Snapshot) {
			s.Listening = true
			s.ActualScope = ScopeLoopback
			s.ActualHost = "127.0.0.1"
			s.Issue = issue
		})
		m.opMu.Unlock()
		if !ok {
			return
		}
		m.emit([]Event{{Kind: EventFallback, Snapshot: snapshot, Error: issue}})
		return
	}
	// Retire the reporting socket so a second report from it is ignored, then
	// publish the loss. The desired scope is untouched: Rebind retries it.
	m.bump()
	issue := &BindError{Kind: ErrKindUnavailable, Port: state.ConfiguredPort}
	snapshot, ok := m.publish(func(s *Snapshot) {
		s.Listening = false
		s.ActualScope = ""
		s.ActualHost = ""
		s.Port = 0
		s.Issue = issue
	})
	m.opMu.Unlock()
	if !ok {
		// The publish was refused because Shutdown won; the closed event is the
		// one observers need, and this one is dropped.
		return
	}
	m.emit([]Event{{Kind: EventStopped, Snapshot: snapshot, Error: issue}})
}

// loadPolicy reads the saved scope and optional host, treating a failed read,
// unknown scope, or missing/invalid host on ScopeInterface as loopback.
func (m *Manager) loadPolicy(ctx context.Context) Policy {
	policy, err := m.store.Load(ctx)
	if err != nil || !policy.Scope.Valid() || !ValidExternalHost(policy.Host) {
		return Policy{Scope: ScopeLoopback}
	}
	trimmedHost := strings.TrimSpace(policy.Host)
	if policy.Scope == ScopeInterface && !netaddr.IsConcreteExternalIPv4(trimmedHost) {
		return Policy{Scope: ScopeLoopback}
	}
	return Policy{Scope: policy.Scope, Host: trimmedHost}
}

// persistPolicy writes the scope and host and records whether the write landed.
// A refused write is a warning, never a rollback: the socket already serves the
// scope the user asked for, and re-exposing the gateway to match a stale
// preference would be worse than a preference that is one save behind.
func (m *Manager) persistPolicy(ctx context.Context, policy Policy) {
	err := m.store.Save(ctx, policy)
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

// publishWithGeneration atomically commits a new generation and state snapshot
// unless the gateway has closed.
func (m *Manager) publishWithGeneration(generation uint64, apply func(*Snapshot)) (Snapshot, bool) {
	m.stateMu.Lock()
	if m.closed.Load() {
		snapshot := cloneSnapshot(m.state)
		m.stateMu.Unlock()
		return snapshot, false
	}
	m.generation = generation
	apply(&m.state)
	snapshot := cloneSnapshot(m.state)
	m.stateMu.Unlock()
	return snapshot, true
}

// generationSnapshot returns the current generation and closed latch atomically.
func (m *Manager) generationSnapshot() (uint64, bool) {
	m.stateMu.RLock()
	generation := m.generation
	closed := m.closed.Load()
	m.stateMu.RUnlock()
	return generation, closed
}

// pickDetectedHost reuses rememberedHost when still present among detected
// external interfaces, otherwise returning the top-ranked detected interface.
func pickDetectedHost(detected []netaddr.ExternalInterface, rememberedHost string) string {
	trimmed := strings.TrimSpace(rememberedHost)
	if trimmed != "" && hasDetectedHost(detected, trimmed) {
		return trimmed
	}
	return detected[0].Address
}

func hasDetectedHost(detected []netaddr.ExternalInterface, host string) bool {
	for _, iface := range detected {
		if iface.Address == host {
			return true
		}
	}
	return false
}

// useContext keeps a nil context from panicking inside context.WithTimeout. A
// host that passes nothing means "no deadline".
func useContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
