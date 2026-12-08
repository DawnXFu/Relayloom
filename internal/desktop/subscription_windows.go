package desktop

import (
	"context"
	"errors"
	"strconv"

	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/application/delivery"
	"relayloom/internal/application/gateway"
	deliveryserver "relayloom/internal/infrastructure/delivery"
)

type SubscriptionChange struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

// SubscriptionStatus is the local subscription endpoint as the window renders
// it. State and Port are the pair every page already reads and keep their
// meaning: "enabled" with the port actually served, "unavailable" when nothing
// serves, and "disabled" for a credential the user turned off. The scope fields
// explain a gateway that serves less than was asked for — an external bind that
// fell back to loopback — and Diagnostic carries the remedy when nothing serves
// at all.
type SubscriptionStatus struct {
	State          string      `json:"state"`
	Port           int         `json:"port"`
	ConfiguredPort int         `json:"configuredPort,omitempty"`
	DesiredScope   string      `json:"desiredScope,omitempty"`
	ActualScope    string      `json:"actualScope,omitempty"`
	Warning        string      `json:"warning,omitempty"`
	Diagnostic     *Diagnostic `json:"diagnostic,omitempty"`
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
// yet, so the page always has a port to show.
func (s *ConfigService) GetSubscriptionServerStatus(ctx context.Context) Result[SubscriptionStatus] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	snapshot := s.gateway.Snapshot()
	if snapshot.ConfiguredPort == 0 {
		settings, err := s.workspace.workspace.Settings(ctx)
		if err != nil {
			return problemKey[SubscriptionStatus]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryPortReadFailed", nil)
		}
		snapshot.ConfiguredPort = settings.SubscriptionPort
	}
	return success(statusFromSnapshot(snapshot))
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
		return success(statusFromSnapshot(s.gateway.Snapshot()))
	}
	var snapshot gateway.Snapshot
	if current := s.gateway.Snapshot(); !current.Active {
		snapshot = s.gateway.Start(ctx, seq)
	} else {
		snapshot = s.gateway.Rebind(ctx, seq)
	}
	return success(statusFromSnapshot(snapshot))
}

// SetSubscriptionExternalAccess turns reachability from the local network on or
// off. Enabling persists the choice before it binds 0.0.0.0 and falls back to
// loopback when the firewall refuses the address; disabling closes the exposure
// first and writes the preference afterwards. The toggle runs without
// workspace.mu, because both directions drain and rebind the socket.
func (s *ConfigService) SetSubscriptionExternalAccess(ctx context.Context, enabled bool) Result[SubscriptionStatus] {
	seq, _ := s.deliverySequence(ctx)
	return success(statusFromSnapshot(s.gateway.SetExternalAccess(ctx, enabled, seq)))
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
