package desktop

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"relayloom/internal/application/gateway"
	"relayloom/internal/domain/netaddr"
	deliveryserver "relayloom/internal/infrastructure/delivery"
	"relayloom/internal/infrastructure/localprefs"
	"relayloom/internal/infrastructure/sqlite"
)

// This file is the composition-root glue between the subscription gateway use
// case and the desktop transport. The use case owns when a socket is bound,
// drained or released and what the window shows in between; the adapters below
// supply the socket, the configured port and the machine-local preference, and
// render the transitions into the activity log, the window event and the native
// tray.
//
// None of these adapters is called with workspace.mu held: the manager runs its
// binds and drains outside that lock, so a drain that waits for a subscriber's
// download never blocks a settings read, and the observer takes only the
// activity buffer's own lock.

// gatewayListenerAdapter is the one place the gateway meets the delivery
// server. The transport maps the scope onto the interface the server binds, so
// neither package has to know the other's address vocabulary.
type gatewayListenerAdapter struct{ server *deliveryserver.Server }

// gatewayBindOptions maps a scope onto the delivery address it serves. Loopback
// is the default for every value the gateway does not recognize: an unknown
// scope or an invalid ScopeInterface host must never widen the exposure.
func gatewayBindOptions(spec gateway.BindSpec) deliveryserver.BindOptions {
	options := deliveryserver.BindOptions{Host: "127.0.0.1", Port: spec.Port}
	switch spec.Scope {
	case gateway.ScopeInterface:
		host := strings.TrimSpace(spec.Host)
		if netaddr.IsConcreteExternalIPv4(host) {
			options.Host, options.External = host, true
		}
	case gateway.ScopeAllIPv4:
		options.Host, options.External = "0.0.0.0", true
	}
	return options
}

func (a gatewayListenerAdapter) Bind(spec gateway.BindSpec, onStopped func(gateway.StopKind)) *gateway.BindError {
	var stop func(deliveryserver.StopKind)
	if onStopped != nil {
		stop = func(kind deliveryserver.StopKind) {
			if kind == deliveryserver.StopExternal {
				onStopped(gateway.StopExternal)
				return
			}
			onStopped(gateway.StopLoopback)
		}
	}
	if err := a.server.BindWithOptionsStop(gatewayBindOptions(spec), stop); err != nil {
		return gatewayBindError(err, spec.Port)
	}
	return nil
}

// gatewayInterfaceListerAdapter bridges the host's network-interface enumeration
// into gateway.InterfaceLister without leaking OS networking into application/.
type gatewayInterfaceListerAdapter struct {
	list func() []deliveryserver.ExternalInterface
}

func (a gatewayInterfaceListerAdapter) ListExternalInterfaces() []netaddr.ExternalInterface {
	if a.list == nil {
		return deliveryserver.ListExternalInterfaces()
	}
	return a.list()
}

func (a gatewayListenerAdapter) Drain(ctx context.Context) { a.server.Drain(ctx) }

func (a gatewayListenerAdapter) Shutdown() { a.server.Shutdown() }

// gatewayBindError translates a delivery failure into the kind the gateway
// publishes. The window branches on the kind, never on the platform error, so
// the mapping lives beside the socket that produces it.
func gatewayBindError(err error, port int) *gateway.BindError {
	failure := &gateway.BindError{Kind: gateway.ErrKindUnavailable, Port: port, Cause: err}
	var conflict *deliveryserver.ConflictError
	switch {
	case errors.As(err, &conflict):
		failure.Kind = gateway.ErrKindConflict
		failure.Owner = conflict.Owner
		if conflict.Port > 0 {
			failure.Port = conflict.Port
		}
	case errors.Is(err, deliveryserver.ErrPortConflict):
		failure.Kind = gateway.ErrKindConflict
	case errors.Is(err, deliveryserver.ErrPortDenied):
		failure.Kind = gateway.ErrKindDenied
	case errors.Is(err, deliveryserver.ErrServerClosed):
		failure.Kind = gateway.ErrKindClosed
	}
	return failure
}

// gatewayPortReaderAdapter answers the gateway's port question from the stored
// settings. The gateway reads it on every start, rebind and resume, so a port
// the user moved while the socket was down is picked up without the transport
// remembering anything.
type gatewayPortReaderAdapter struct{ workspace *sqlite.Workspace }

func (a gatewayPortReaderAdapter) SubscriptionPort(ctx context.Context) (int, error) {
	settings, err := a.workspace.Settings(ctx)
	if err != nil {
		return 0, err
	}
	return settings.SubscriptionPort, nil
}

// errNoGatewayDataDir reports that this host has no application data directory,
// so a machine-local preference has nowhere to live. It is a failure rather
// than a silent fallback to the working directory, which would drop a file next
// to whatever directory the process happened to start in.
var errNoGatewayDataDir = errors.New("desktop: no data directory for gateway preferences")

// gatewayPolicyStoreAdapter persists the scope in the machine-local gateway
// preference file, which by design never travels with a workspace backup.
type gatewayPolicyStoreAdapter struct {
	store   *localprefs.Store
	dataDir string
}

func (a gatewayPolicyStoreAdapter) Load(ctx context.Context) (gateway.Policy, error) {
	if a.dataDir == "" || a.store == nil {
		return gateway.Policy{Scope: gateway.ScopeLoopback}, errNoGatewayDataDir
	}
	prefs, err := a.store.Load(ctx)
	scope := gateway.BindScope(prefs.Scope)
	host := strings.TrimSpace(prefs.Host)
	if !scope.Valid() || !gateway.ValidExternalHost(host) || (scope == gateway.ScopeInterface && !netaddr.IsConcreteExternalIPv4(host)) {
		scope = gateway.ScopeLoopback
		host = ""
	}
	return gateway.Policy{Scope: scope, Host: host}, err
}

func (a gatewayPolicyStoreAdapter) Save(ctx context.Context, policy gateway.Policy) error {
	if a.dataDir == "" || a.store == nil {
		return errNoGatewayDataDir
	}
	return a.store.Save(ctx, localprefs.GatewayPrefs{Scope: string(policy.Scope), Host: strings.TrimSpace(policy.Host)})
}

// gatewayObserver renders every gateway transition into the surfaces the
// desktop owns: the activity log, the window's delivery.changed event and the
// native tray. The gateway calls it with no lock of its own held, from whichever
// goroutine drove the transition, so it is safe for concurrent use and never
// blocks on long work.
type gatewayObserver struct {
	workspace *WorkspaceService
	notify    func(TrayState)
}

func (o gatewayObserver) OnGatewayEvent(event gateway.Event) {
	o.record(event)
	emitDelivery(event.Seq, "")
	o.notifyTray(event.Snapshot)
}

// record appends one activity entry per transition the user can act on. A
// suspended or closed gateway is a deliberate step of a restore or a quit, so it
// adds no log row the user has to read.
func (o gatewayObserver) record(event gateway.Event) {
	if o.workspace == nil {
		return
	}
	switch event.Kind {
	case gateway.EventStarted, gateway.EventRebound:
		o.workspace.recordActivityKey("info", "system", "activity.subscription.started",
			"activity.subscription.startedDetail", map[string]string{"port": strconv.Itoa(event.Snapshot.Port)})
	case gateway.EventFallback, gateway.EventFailed:
		o.workspace.appendActivity(gatewayFailureEntry(event))
	case gateway.EventStopped:
		stopped := activityEntry("warning", "system", "activity.subscription.stopped", "activity.subscription.stopped", nil)
		stopped.Code = subscriptionIssueFor(event.Error)
		o.workspace.appendActivity(stopped)
	}
}

// gatewayFailureEntry describes a bind that did not land. A fallback and a
// failure share the wording on purpose: both mean the address the user asked
// for is not served, and the snapshot's listening state tells the window which
// one it is. The dictionary has no separate fallback row yet, so the entry names
// the port and the reason the address could not be taken.
func gatewayFailureEntry(event gateway.Event) ActivityLogEntry {
	code := subscriptionIssueFor(event.Error)
	port := strconv.Itoa(event.Snapshot.ConfiguredPort)
	detailKey := "activity.subscription.startFailedDetail"
	params := map[string]string{"port": port, "reason": activityDetail(code)}
	if event.Error != nil && event.Error.Owner != "" {
		detailKey = "activity.subscription.startFailedOwner"
		params["owner"] = event.Error.Owner
		if event.Error.Port > 0 {
			params["port"] = strconv.Itoa(event.Error.Port)
		}
	}
	entry := activityEntry("warning", "system", "activity.subscription.startFailed", detailKey, params)
	entry.Code = code
	return entry
}

// notifyTray reports the listener state the tray shows. A failed bind still has
// a configured port worth displaying, so the port falls back to the configured
// one instead of a zero the tooltip would render as "no port".
func (o gatewayObserver) notifyTray(snapshot gateway.Snapshot) {
	if o.notify == nil {
		return
	}
	port := snapshot.Port
	if port == 0 {
		port = snapshot.ConfiguredPort
	}
	o.notify(TrayState{
		Listening:      snapshot.Listening,
		Port:           port,
		ExternalAccess: snapshot.ActualScope.IsExternal(),
		BindHost:       snapshot.ActualHost,
	})
}
