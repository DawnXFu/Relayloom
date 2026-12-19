// Package gateway owns the subscription gateway lifecycle: which address the
// subscription endpoint listens on, whether a device outside this machine may
// reach it, and what the desktop shows as a result.
//
// It is transport and I/O free on purpose. The socket, the configured port and
// the saved preference arrive through the three narrow ports below, so a future
// Linux, macOS or Android host assembles the same state machine over its own
// listener and its own preference store. Nothing here opens a socket, a file or
// a database.
//
// Two locks keep a rebind from stalling the window. opMu serializes the
// lifecycle transitions, so two toggles cannot interleave a drain and a bind,
// and stateMu guards only the immutable snapshot and the bind generation, so
// Snapshot stays a plain read that never waits for a retry. Observers are
// notified after both locks are released, which is why a host observer may read
// the snapshot back without deadlocking itself.
//
// Every bind carries the generation it was installed under. A listener that
// stops later calls back through a closure that captured that generation, so a
// report from a drained socket cannot overwrite the state of the socket that
// replaced it.
package gateway

import (
	"context"
	"strconv"
	"strings"

	"relayloom/internal/domain/netaddr"
)

// BindScope is the address family the subscription endpoint is exposed on. It
// is persisted, so the spelling is part of the workspace format: keep it.
type BindScope string

const (
	// ScopeLoopback binds 127.0.0.1 only: the subscription is reachable from
	// this machine and invisible to the network.
	ScopeLoopback BindScope = "loopback"
	// ScopeAllIPv4 binds 0.0.0.0: a phone or another computer on the same
	// network can read the subscription too, which is why it is never the
	// default.
	ScopeAllIPv4 BindScope = "all_ipv4"
	// ScopeInterface binds one concrete non-loopback IPv4 interface address
	// alongside a companion 127.0.0.1 listener for local proxy clients.
	ScopeInterface BindScope = "interface"
)

// Valid reports whether the scope is one this package knows how to bind. A
// stored value that fails the check is treated as loopback, never as external
// access.
func (s BindScope) Valid() bool {
	return s == ScopeLoopback || s == ScopeAllIPv4 || s == ScopeInterface
}

// IsExternal reports whether the scope exposes the gateway beyond loopback.
func (s BindScope) IsExternal() bool {
	return s == ScopeInterface || s == ScopeAllIPv4
}

// ValidExternalHost reports whether host is either empty (wildcard or cleared
// remembered host) or a concrete non-loopback external IPv4 address suitable
// for single-NIC binding.
func ValidExternalHost(host string) bool {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" {
		return true
	}
	return netaddr.IsConcreteExternalIPv4(trimmed)
}

// StopKind identifies which listener slot stopped unexpectedly.
type StopKind string

const (
	// StopLoopback reports that the loopback listener (or sole socket) stopped.
	StopLoopback StopKind = "loopback"
	// StopExternal reports that only the external single-NIC listener stopped
	// while the companion loopback listener remains serving.
	StopExternal StopKind = "external"
)

// BindSpec is one address the listener is asked to serve. Port zero asks the
// listener for any free port; a host that publishes the port itself always
// passes the concrete value it read from PortReader. When Scope is
// ScopeInterface, Host is a concrete external IPv4 address bound alongside a
// companion 127.0.0.1 listener. When Scope is ScopeAllIPv4, it binds 0.0.0.0.
type BindSpec struct {
	Scope BindScope
	Host  string
	Port  int
}

// Policy is the scope and optional concrete external host the user chose, as
// the preference store keeps it. Only the scope and host are stored: the port
// belongs to the host, because it is chosen together with the other local
// endpoints the target configuration publishes.
type Policy struct {
	Scope BindScope
	Host  string
}

// BindErrorKind names why a bind did not produce a listening socket. The values
// are wire values: the transport maps them onto dictionary keys, so keep them.
type BindErrorKind string

const (
	// ErrKindConflict reports an address another socket already owns.
	ErrKindConflict BindErrorKind = "conflict"
	// ErrKindDenied reports a bind the operating system or its firewall
	// refused, which is what an external bind hits on a locked-down machine.
	ErrKindDenied BindErrorKind = "denied"
	// ErrKindClosed reports a bind attempted on a listener that was already
	// shut down, which is how a transition that lost the race against Shutdown
	// ends.
	ErrKindClosed BindErrorKind = "closed"
	// ErrKindUnavailable reports an address that is gone: the interface the
	// bind asked for disappeared, or the socket stopped after it had started.
	ErrKindUnavailable BindErrorKind = "unavailable"
)

// BindError is one failed binding, or one socket that stopped on its own. It
// carries the port and, when the platform reports it, the process that owns the
// address, so the window can tell the user what to close instead of "failed".
type BindError struct {
	Kind  BindErrorKind
	Port  int
	Owner string
	Cause error
}

// Error renders the failure for a log line. It is deliberately plain: the
// transport turns Kind into a localized message and never shows this text.
func (e *BindError) Error() string {
	if e == nil {
		return "subscription gateway: no bind error"
	}
	message := "subscription gateway: bind " + string(e.Kind)
	if e.Port > 0 {
		message += " on port " + strconv.Itoa(e.Port)
	}
	if e.Owner != "" {
		message += " (held by " + e.Owner + ")"
	}
	if e.Cause != nil {
		message += ": " + e.Cause.Error()
	}
	return message
}

// Unwrap exposes the platform error, so a host can test it with errors.Is
// without importing this package's kinds.
func (e *BindError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// WarningKind names a condition the user should know about that did not stop the
// gateway. The values are wire values: keep them.
type WarningKind string

const (
	// WarningNone reports nothing to warn about.
	WarningNone WarningKind = ""
	// WarningPolicyNotSaved reports that the socket already reflects the new
	// scope, but the preference store refused the write. The next start reads
	// the stale value, so the window says so now instead of silently flipping
	// external access back on.
	WarningPolicyNotSaved WarningKind = "policy_not_saved"
)

// Snapshot is the whole gateway state at one moment. Every task field is a value
// or a pointer to an immutable BindError, so a copy is a consistent view a host
// can render, cache or hand to another goroutine.
type Snapshot struct {
	// Active reports whether the gateway has been started and is neither
	// suspended nor closed. It stays true while a failed binding is waiting for
	// a retry.
	Active bool
	// Listening reports whether a socket is currently serving.
	Listening bool
	// DesiredScope is the scope the gateway is trying to serve: the saved
	// policy after a start, and the user's choice after a toggle.
	DesiredScope BindScope
	// ActualScope is the scope the socket really serves. It is empty when
	// nothing is listening, and differs from DesiredScope when an external bind
	// fell back to loopback.
	ActualScope BindScope
	// DesiredHost is the preferred external IPv4 interface address, or empty
	// when no specific interface was selected.
	DesiredHost string
	// ActualHost is the concrete host the socket really serves ("127.0.0.1",
	// a specific NIC IPv4 address, or "0.0.0.0"), and empty when not listening.
	ActualHost string
	// Port is the port the socket really listens on, and zero when nothing is
	// listening.
	Port int
	// ConfiguredPort is the latest port read from PortReader. It survives a
	// failed bind, so a retry targets the address the host last published.
	ConfiguredPort int
	// Issue is the failure behind a missing socket: a desired binding that did
	// not land, or a socket that stopped unexpectedly. It is nil while the
	// gateway serves what was asked for.
	Issue *BindError
	// Warning is a condition worth showing next to a working gateway, such as a
	// policy write that did not land.
	Warning WarningKind
}

// TransitionKind names the lifecycle transition an Event reports. The values are
// wire values: keep them.
type TransitionKind string

const (
	// EventStarted reports the first binding of a start or a resume.
	EventStarted TransitionKind = "started"
	// EventRebound reports a new socket serving the same desired scope, after a
	// port change or a retry.
	EventRebound TransitionKind = "rebound"
	// EventFallback reports that external access failed and loopback keeps
	// serving: Snapshot.DesiredScope and Snapshot.ActualScope differ.
	EventFallback TransitionKind = "fallback"
	// EventFailed reports that no socket is serving and Snapshot.Issue says
	// why.
	EventFailed TransitionKind = "failed"
	// EventStopped reports a socket that stopped on its own. It carries no
	// sequence, because no caller asked for it.
	EventStopped TransitionKind = "stopped"
	// EventSuspended reports that the gateway released its socket for a
	// workspace restore.
	EventSuspended TransitionKind = "suspended"
	// EventClosed reports the final release. No event follows it.
	EventClosed TransitionKind = "closed"
)

// Event is one transition, stamped with the snapshot it produced. The snapshot
// is the state after the transition, not a diff: an observer that missed an
// earlier event still renders correctly from this one.
type Event struct {
	Kind     TransitionKind
	Seq      string
	Snapshot Snapshot
	Error    *BindError
}

// Listener is the socket this package drives. The implementation owns the
// platform detail — the accept loop, the in-flight requests, the port it
// reported — and this package owns when each call happens.
//
// Bind must be safe to call after Drain and must report a failure instead of
// panicking when the address is taken. Shutdown must be idempotent and safe to
// call concurrently with Bind and Drain: a quit that races a bind retry must not
// wait for it.
type Listener interface {
	// Bind serves spec and calls onStopped once if a socket later stops
	// without Drain or Shutdown. onStopped may be called from another
	// goroutine and indicates whether the loopback or external slot stopped.
	Bind(spec BindSpec, onStopped func(StopKind)) *BindError
	// Drain stops accepting and waits for in-flight requests until they finish
	// or ctx expires. It releases the address, so a following Bind may reuse the
	// same port with a different scope.
	Drain(ctx context.Context)
	// Shutdown releases the socket immediately, without waiting for in-flight
	// requests.
	Shutdown()
}

// InterfaceLister enumerates concrete external IPv4 interfaces available on the
// host, already filtered and ranked by internal/domain/netaddr.
type InterfaceLister interface {
	ListExternalInterfaces() []netaddr.ExternalInterface
}

// PortReader is the host's port source: the settings repository while the
// gateway runs, and the restored workspace after a recovery. This package reads
// it on every start, rebind and resume so it never acts on a stale port.
type PortReader interface {
	SubscriptionPort(ctx context.Context) (int, error)
}

// PolicyStore persists the user's scope choice. A load failure is not fatal —
// this package falls back to loopback — and a save failure becomes a warning,
// because the socket already reflects what the user asked for.
type PolicyStore interface {
	Load(ctx context.Context) (Policy, error)
	Save(ctx context.Context, policy Policy) error
}

// Observer receives every transition after it has happened. It is called with no
// lock held, so it may read Snapshot back, render, or hand the event to the
// window; it must not block for long, because a transition waits for it.
//
// Observers may be called from the goroutine that drove the transition and, for
// an unexpected stop, from the listener's goroutine: an implementation has to be
// safe for concurrent use.
type Observer interface {
	OnGatewayEvent(event Event)
}
