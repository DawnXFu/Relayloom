package desktop

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/application/delivery"
	"relayloom/internal/application/gateway"
	"relayloom/internal/domain/netaddr"
	deliveryserver "relayloom/internal/infrastructure/delivery"
)

type SubscriptionChange struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

// NetworkInterface describes one active local IPv4 interface address that
// external devices can reach when bound.
type NetworkInterface struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

// SubscriptionStatus is the local subscription endpoint as the window renders
// it. State and Port are the pair every page already reads and keep their
// meaning: "enabled" with the port actually served, "unavailable" when nothing
// serves, and "disabled" for a credential the user turned off. The scope fields
// explain a gateway that serves less than was asked for — an external bind that
// fell back to loopback — and Diagnostic carries the remedy when nothing serves
// at all.
type SubscriptionStatus struct {
	State          string             `json:"state"`
	Port           int                `json:"port"`
	ConfiguredPort int                `json:"configuredPort,omitempty"`
	DesiredScope   string             `json:"desiredScope,omitempty"`
	ActualScope    string             `json:"actualScope,omitempty"`
	DesiredHost    string             `json:"desiredHost,omitempty"`
	ActualHost     string             `json:"actualHost,omitempty"`
	Interfaces     []NetworkInterface `json:"interfaces,omitempty"`
	Warning        string             `json:"warning,omitempty"`
	Diagnostic     *Diagnostic        `json:"diagnostic,omitempty"`
}

// statusFromSnapshot renders one gateway snapshot for the window. The severity
// separates the two shapes of a failed bind: nothing serving is an error, while
// a fallback next to a working loopback endpoint is a warning about the network
// the user asked for.
func statusFromSnapshot(snapshot gateway.Snapshot) SubscriptionStatus {
	status := SubscriptionStatus{
		State:          "unavailable",
		Port:           snapshot.ConfiguredPort,
		ConfiguredPort: snapshot.ConfiguredPort,
		DesiredScope:   string(snapshot.DesiredScope),
		ActualScope:    string(snapshot.ActualScope),
		DesiredHost:    snapshot.DesiredHost,
		ActualHost:     snapshot.ActualHost,
		Warning:        string(snapshot.Warning),
	}
	if snapshot.Listening {
		status.State, status.Port = "enabled", snapshot.Port
	}
	if snapshot.Issue != nil {
		code := subscriptionIssueFor(snapshot.Issue)
		severity := "error"
		if snapshot.Listening {
			severity = "warning"
		}
		reason, impact, action := diagnosticMessage(code)
		status.Diagnostic = &Diagnostic{
			ID: "delivery/" + code, Code: code, Severity: severity, Subject: "workspace",
			FieldPath: "subscriptionPort", Reason: reason, Impact: impact, Action: action,
		}
	}
	return status
}

func (s *ConfigService) detectedInterfaces() []NetworkInterface {
	raw := s.gateway.Interfaces()
	if raw == nil {
		raw = s.rawInterfaces()
	}
	if len(raw) == 0 {
		return nil
	}
	items := make([]NetworkInterface, len(raw))
	for i, iface := range raw {
		items[i] = NetworkInterface{Name: iface.Name, Address: iface.Address}
	}
	return items
}

func (s *ConfigService) serverStatusFromSnapshot(snapshot gateway.Snapshot) SubscriptionStatus {
	status := statusFromSnapshot(snapshot)
	status.Interfaces = s.detectedInterfaces()
	return status
}

func (s *ConfigService) GetSubscriptionStatus(ctx context.Context, request GroupRequest) Result[SubscriptionStatus] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	entry, failed := s.artifactDelivery.Credential(ctx, request.ID)
	defer clear(entry.Token)
	if failed != nil {
		return problemKey[SubscriptionStatus]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryUnavailable", nil)
	}
	status := statusFromSnapshot(s.gateway.Snapshot())
	if entry.Enabled {
		return success(status)
	}
	status.State = "disabled"
	return success(status)
}

func (s *ConfigService) GetSubscriptionURL(ctx context.Context, request GroupRequest) Result[string] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	entry, failed := s.artifactDelivery.Credential(ctx, request.ID)
	defer clear(entry.Token)
	snapshot := s.gateway.Snapshot()
	// A read failure, a disabled subscription and a closed listener all mean the
	// same thing to the user: there is no URL to hand out right now.
	if failed != nil || !entry.Enabled || !snapshot.Listening || snapshot.Port <= 0 {
		return problemKey[string]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryOffline", nil)
	}
	return success(deliveryserver.URL(snapshot.Port, entry.Token))
}

// GetSubscriptionPath returns the request path a client appends to the address
// it reaches this machine on. A phone joining over the LAN has a different host
// than the loopback URL, so the window shows the path the gateway really serves
// instead of an address that device cannot use.
func (s *ConfigService) GetSubscriptionPath(ctx context.Context, request GroupRequest) Result[string] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	entry, failed := s.artifactDelivery.Credential(ctx, request.ID)
	defer clear(entry.Token)
	snapshot := s.gateway.Snapshot()
	if failed != nil || !entry.Enabled || !snapshot.Listening || snapshot.Port <= 0 {
		return problemKey[string]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryOffline", nil)
	}
	return success(deliveryserver.Path(entry.Token))
}

// GetSubscriptionLANURL returns the complete subscription URL bound to the
// currently active external IPv4 interface. It refuses to hand out a URL when
// external access is off, fell back to loopback, or has no concrete IPv4 host.
func (s *ConfigService) GetSubscriptionLANURL(ctx context.Context, request GroupRequest) Result[string] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	entry, failed := s.artifactDelivery.Credential(ctx, request.ID)
	defer clear(entry.Token)
	snapshot := s.gateway.Snapshot()
	if failed != nil || !entry.Enabled || !snapshot.Listening || snapshot.Port <= 0 ||
		!snapshot.ActualScope.IsExternal() || !netaddr.IsConcreteExternalIPv4(snapshot.ActualHost) {
		return problemKey[string]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryOffline", nil)
	}
	return success(deliveryserver.URLForHost(snapshot.ActualHost, snapshot.Port, entry.Token))
}

func (s *ConfigService) SetSubscriptionEnabled(ctx context.Context, request SubscriptionChange) Result[bool] {
	return s.changeSubscription(ctx, delivery.Change{TargetID: request.ID, Enabled: &request.Enabled})
}

func (s *ConfigService) ResetSubscriptionCredential(ctx context.Context, request GroupRequest) Result[bool] {
	return s.changeSubscription(ctx, delivery.Change{TargetID: request.ID, Rotate: true})
}

// changeSubscription runs one credential change under the two guards it owes.
// The workspace mutex orders it against every other workspace write; the
// subscription guard keeps an in-flight HTTP read from serving a half-rotated
// credential. The guard is a leaf lock: nothing taken while holding it acquires
// the workspace mutex, so the order below cannot invert.
func (s *ConfigService) changeSubscription(ctx context.Context, change delivery.Change) Result[bool] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	s.subscriptionMu.Lock()
	defer s.subscriptionMu.Unlock()
	revision, failed := s.artifactDelivery.Change(ctx, change)
	if failed != nil {
		return deliveryFailure[bool](failed)
	}
	emitDelivery(strconv.FormatInt(revision, 10), change.TargetID)
	return success(true)
}

// refreshInFlight reports whether the configuration owning a target is being
// refreshed. The registry is transport state — it is not migrated into the use
// case, which only learns that a credential change must wait. It is read under
// the workspace mutex the caller already holds.
func (s *ConfigService) refreshInFlight(ctx context.Context, targetID string) (bool, error) {
	if len(s.refreshingConfigs) == 0 {
		return false, nil
	}
	owner, err := s.workspace.workspace.TargetOwner(ctx, targetID)
	if err != nil {
		return false, err
	}
	return s.refreshingConfigs[owner] != nil, nil
}

// GetSubscriptionServerStatus reports the endpoint for the settings page and the
// tray. It reads the gateway snapshot — a plain read that never waits for a bind
// retry — and falls back to the stored port while the gateway has not read one
// yet, so the page always has a port to show. OS interface enumeration always
// runs after workspace.mu is released.
func (s *ConfigService) GetSubscriptionServerStatus(ctx context.Context) Result[SubscriptionStatus] {
	snapshot := s.gateway.Snapshot()
	if snapshot.ConfiguredPort == 0 {
		s.workspace.mu.Lock()
		settings, err := s.workspace.workspace.Settings(ctx)
		s.workspace.mu.Unlock()
		if err != nil {
			return problemKey[SubscriptionStatus]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryPortReadFailed", nil)
		}
		snapshot.ConfiguredPort = settings.SubscriptionPort
	}
	return success(s.serverStatusFromSnapshot(snapshot))
}

// RebindSubscriptionServer re-arms delivery from the saved settings. It starts
// the gateway the first time and retries it afterwards, which is what the tray's
// "retry listener" row and the settings page ask for. The gateway call runs
// without workspace.mu: a start drains the socket and binds it again, and that
// drain waits for in-flight subscriber reads.
func (s *ConfigService) RebindSubscriptionServer(ctx context.Context) Result[SubscriptionStatus] {
	seq, problem := s.deliverySequence(ctx)
	if problem != nil {
		return Result[SubscriptionStatus]{Error: problem}
	}
	if s.shuttingDown.Load() {
		return success(s.serverStatusFromSnapshot(s.gateway.Snapshot()))
	}
	var snapshot gateway.Snapshot
	if current := s.gateway.Snapshot(); !current.Active {
		snapshot = s.gateway.Start(ctx, seq)
	} else {
		snapshot = s.gateway.Rebind(ctx, seq)
	}
	return success(s.serverStatusFromSnapshot(snapshot))
}

// SetSubscriptionExternalAccess turns reachability from the local network on or
// off. Adapter selection and remembered-host reuse are owned atomically by
// gateway.Manager; disabling closes the exposure first and writes the
// preference afterwards. The toggle runs without workspace.mu, because both
// directions drain and rebind the socket.
func (s *ConfigService) SetSubscriptionExternalAccess(ctx context.Context, enabled bool) Result[SubscriptionStatus] {
	seq, _ := s.deliverySequence(ctx)
	snapshot := s.gateway.SetExternalAccess(ctx, enabled, seq)
	return success(s.serverStatusFromSnapshot(snapshot))
}

// SetSubscriptionExternalHost rebinds external access to one specific local
// IPv4 interface address while keeping loopback reachable for local clients.
// When switching away from an already-working interface fails, the previous
// interface stays serving and this method returns the bind failure Problem.
func (s *ConfigService) SetSubscriptionExternalHost(ctx context.Context, host string) Result[SubscriptionStatus] {
	trimmed := strings.TrimSpace(host)
	if !netaddr.IsConcreteExternalIPv4(trimmed) {
		return problemKey[SubscriptionStatus]("INVALID_INPUT", "err.subscription.invalidExternalHost", nil)
	}
	seq, _ := s.deliverySequence(ctx)
	snapshot, bindErr := s.gateway.SetExternalHost(ctx, trimmed, seq)
	if bindErr != nil && !(snapshot.Listening && snapshot.ActualScope == gateway.ScopeInterface && snapshot.ActualHost == trimmed) {
		// If the host was rejected before touching the active interface (e.g.
		// unlisted adapter or NIC A -> failing NIC B preserved NIC A), surface
		// a localized Problem so the UI keeps the working NIC selected and
		// reports why the switch failed.
		if snapshot.Listening && snapshot.ActualScope == gateway.ScopeInterface {
			code := subscriptionIssueFor(bindErr)
			reason, _, _ := diagnosticMessage(code)
			return Result[SubscriptionStatus]{
				OK: false,
				Error: &Problem{
					Code:          code,
					Message:       reason,
					MessageKey:    "diag." + code + ".reason",
					FieldIssues:   []FieldIssue{},
					DiagnosticIDs: []string{"delivery/" + code},
					Retryable:     true,
				},
			}
		}
		if bindErr.Kind == gateway.ErrKindUnavailable && snapshot.DesiredHost != trimmed {
			return problemKey[SubscriptionStatus]("INVALID_INPUT", "err.subscription.invalidExternalHost", nil)
		}
	}
	return success(s.serverStatusFromSnapshot(snapshot))
}

// deliverySequence reads the workspace revision that stamps the next delivery
// event. Only this settings read needs workspace.mu; the gateway call that uses
// the sequence runs without it.
func (s *ConfigService) deliverySequence(ctx context.Context) (string, *Problem) {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return "", problemKey[SubscriptionStatus]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryPortReadFailed", nil).Error
	}
	return strconv.FormatInt(settings.Revision, 10), nil
}

// subscriptionIssueFor maps a bind failure to the diagnostic code the UI shows.
// A port held by another program and a port this account may not bind are
// different problems with different remedies, so they keep separate codes. It
// accepts both the gateway failure the observer carries and the raw delivery
// error the adapter translated, so the mapping has one owner.
func subscriptionIssueFor(err error) string {
	var failure *gateway.BindError
	if errors.As(err, &failure) && failure != nil {
		switch failure.Kind {
		case gateway.ErrKindDenied:
			return "SUBSCRIPTION_PORT_DENIED"
		case gateway.ErrKindConflict:
			return "SUBSCRIPTION_PORT_CONFLICT"
		}
		return "DELIVERY_UNAVAILABLE"
	}
	switch {
	case errors.Is(err, deliveryserver.ErrPortDenied):
		return "SUBSCRIPTION_PORT_DENIED"
	case errors.Is(err, deliveryserver.ErrPortConflict):
		return "SUBSCRIPTION_PORT_CONFLICT"
	}
	return "DELIVERY_UNAVAILABLE"
}

func (s *ConfigService) setTrayStateHook(fn func(TrayState)) {
	s.trayMu.Lock()
	defer s.trayMu.Unlock()
	s.onTrayStateChanged = fn
}

// notifyTrayState hands one listener state to the native tray. The hook runs on
// its own goroutine: a tray call may reach the platform main thread, and a
// gateway transition must never wait for the window. Writing the hook and
// reading it here are guarded by trayMu, because a transition may arrive from
// the listener's goroutine.
func (s *ConfigService) notifyTrayState(state TrayState) {
	s.trayMu.Lock()
	fn := s.onTrayStateChanged
	s.trayMu.Unlock()
	if fn != nil {
		go fn(state)
	}
}

func emitDelivery(seq, id string) {
	if app := application.Get(); app != nil {
		kind := "target"
		if id == "" {
			kind = "workspace"
		}
		app.Event.Emit("delivery.changed", ChangeEvent{Type: "delivery.changed", Seq: seq, SubjectKind: kind, SubjectID: id, TargetID: id})
	}
}

// subscriptionContent resolves one HTTP request. It deliberately takes only the
// subscription guard: every step below is a repository read, and serializing
// those reads against the workspace mutex made each subscriber poll wait for
// configuration edits, imports and diagnostics to finish.
func (s *ConfigService) subscriptionContent(ctx context.Context, secret []byte) ([]byte, string, string) {
	s.subscriptionMu.RLock()
	defer s.subscriptionMu.RUnlock()
	artifact, failed := s.artifactDelivery.Serve(ctx, secret)
	if failed != nil {
		return nil, "", ""
	}
	return artifact.Content, artifact.Media, artifact.Filename
}
