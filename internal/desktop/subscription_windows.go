package desktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"

	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/infrastructure/delivery"
)

type SubscriptionChange struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

type SubscriptionStatus struct {
	State      string      `json:"state"`
	Port       int         `json:"port"`
	Diagnostic *Diagnostic `json:"diagnostic,omitempty"`
}

func (s *ConfigService) GetSubscriptionStatus(ctx context.Context, request GroupRequest) Result[SubscriptionStatus] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	entry, err := s.workspace.workspace.Subscription(ctx, request.ID)
	defer clear(entry.Token)
	if err != nil {
		return problemKey[SubscriptionStatus]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryUnavailable", nil)
	}
	status := s.deliveryStatus()
	if entry.Enabled {
		return success(status)
	}
	status.State = "disabled"
	return success(status)
}

func (s *ConfigService) GetSubscriptionURL(ctx context.Context, request GroupRequest) Result[string] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	entry, err := s.workspace.workspace.Subscription(ctx, request.ID)
	defer clear(entry.Token)
	if err != nil || !entry.Enabled || !s.subscriptions.Listening() {
		return problemKey[string]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryOffline", nil)
	}
	return success("http://" + delivery.Endpoint(s.subscriptionPort) + "/s/" + base64.RawURLEncoding.EncodeToString(entry.Token))
}

func (s *ConfigService) SetSubscriptionEnabled(ctx context.Context, request SubscriptionChange) Result[bool] {
	return s.changeSubscription(ctx, request.ID, &request.Enabled, false)
}

func (s *ConfigService) ResetSubscriptionCredential(ctx context.Context, request GroupRequest) Result[bool] {
	return s.changeSubscription(ctx, request.ID, nil, true)
}

func (s *ConfigService) changeSubscription(ctx context.Context, id string, enabled *bool, rotate bool) Result[bool] {
	if !validUUID(id) {
		return problemKey[bool]("INVALID_INPUT", "err.subscription.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	workspace := s.workspace.workspace
	if len(s.refreshingConfigs) != 0 {
		owner, err := workspace.TargetOwner(ctx, id)
		if err != nil {
			return problemKey[bool]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryReadFailed", nil)
		}
		if s.refreshingConfigs[owner] != nil {
			return configurationConflict[bool]("CONFIGURATION_UPDATING", "")
		}
	}
	// Hold the subscription guard while the credential changes so an in-flight
	// HTTP read never serves a half-rotated token. It is a leaf lock: nothing
	// taken while holding it acquires the workspace mutex.
	s.subscriptionMu.Lock()
	defer s.subscriptionMu.Unlock()
	entry, err := workspace.Subscription(ctx, id)
	if err != nil {
		return problemKey[bool]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryReadFailed", nil)
	}
	defer clear(entry.Token)
	if enabled != nil {
		entry.Enabled = *enabled
	}
	if rotate || len(entry.Token) == 0 {
		token := make([]byte, 32)
		defer clear(token)
		if _, err := rand.Read(token); err != nil {
			return problemKey[bool]("INTERNAL_ERROR", "err.subscription.internalError", nil)
		}
		entry.Token = token
	}
	digest := sha256.Sum256(entry.Token)
	if err := workspace.SaveSubscription(ctx, id, entry, digest[:]); err != nil {
		return problemKey[bool]("DELIVERY_UNAVAILABLE", "err.subscription.deliverySaveFailed", nil)
	}
	settings, _ := workspace.Settings(ctx)
	emitDelivery(strconv.FormatInt(settings.Revision, 10), id)
	return success(true)
}

func (s *ConfigService) GetSubscriptionServerStatus(ctx context.Context) Result[SubscriptionStatus] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[SubscriptionStatus]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryPortReadFailed", nil)
	}
	status := s.deliveryStatus()
	status.Port = settings.SubscriptionPort
	return success(status)
}

// RebindSubscriptionServer re-arms delivery from the saved settings. It takes
// workspace.mu itself, so callers must not hold it, and it is a no-op after
// shutdown has latched the service closed.
func (s *ConfigService) RebindSubscriptionServer(ctx context.Context) Result[SubscriptionStatus] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	if s.shuttingDown.Load() {
		return success(s.deliveryStatus())
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[SubscriptionStatus]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryPortReadFailed", nil)
	}
	s.subscriptionActive = true
	s.bindSubscriptions(settings.SubscriptionPort, strconv.FormatInt(settings.Revision, 10))
	return success(s.deliveryStatus())
}

func (s *ConfigService) deliveryStatus() SubscriptionStatus {
	status := SubscriptionStatus{State: "enabled", Port: s.subscriptionPort}
	if !s.subscriptions.Listening() {
		code := s.subscriptionIssue
		if code == "" {
			code = "DELIVERY_UNAVAILABLE"
		}
		reason, impact, action := diagnosticMessage(code)
		status.State = "unavailable"
		status.Diagnostic = &Diagnostic{ID: "delivery/" + code, Code: code, Severity: "error", Subject: "workspace", FieldPath: "subscriptionPort", Reason: reason, Impact: impact, Action: action}
	}
	return status
}

// bindSubscriptions binds the loopback listener. The caller must hold
// workspace.mu: it reads the workspace-owned subscription state, records
// activity, and can reenter the workspace through the stop callback. Callers
// are rebindDelivery, RebindSubscriptionServer and tests.
//
// It refuses to bind once prepareShutdown has latched the service closed, so a
// settings change racing shutdown cannot reopen a port the process already
// released.
func (s *ConfigService) bindSubscriptions(port int, seq string) {
	if s.shuttingDown.Load() {
		return
	}
	if s.subscriptions.Listening() {
		if s.subscriptionPort == port {
			return
		}
		s.subscriptions.Close()
	}
	s.subscriptionPort, s.subscriptionIssue = port, ""
	if err := s.subscriptions.Bind(port, func() { s.subscriptionStopped(seq) }); err != nil {
		s.subscriptionIssue = subscriptionIssueFor(err)
		params := map[string]string{"port": strconv.Itoa(port), "reason": activityDetail(s.subscriptionIssue)}
		detailKey := "activity.subscription.startFailedDetail"
		var conflict *delivery.ConflictError
		if errors.As(err, &conflict) && conflict.Owner != "" {
			params["owner"] = conflict.Owner
			detailKey = "activity.subscription.startFailedOwner"
		}
		entry := activityEntry("warning", "system", "activity.subscription.startFailed", detailKey, params)
		entry.Code = s.subscriptionIssue
		s.workspace.appendActivity(entry)
		emitDelivery(seq, "")
		return
	}
	s.workspace.recordActivityKey("info", "system", "activity.subscription.started", "activity.subscription.startedDetail",
		map[string]string{"port": strconv.Itoa(port)})
	emitDelivery(seq, "")
}

// subscriptionIssueFor maps a bind failure to the diagnostic code the UI shows.
// A port held by another program and a port this account may not bind are
// different problems with different remedies, so they keep separate codes.
func subscriptionIssueFor(err error) string {
	switch {
	case errors.Is(err, delivery.ErrPortDenied):
		return "SUBSCRIPTION_PORT_DENIED"
	case errors.Is(err, delivery.ErrPortConflict):
		return "SUBSCRIPTION_PORT_CONFLICT"
	}
	return "DELIVERY_UNAVAILABLE"
}

// subscriptionStopped records a delivery server that ended without Close. The
// listener only calls it while this binding is still the current one. It runs on
// the delivery goroutine and takes workspace.mu itself: bindSubscriptions calls
// it through the Bind stop callback while holding that lock, which is why the
// callback is asynchronous rather than inline.
func (s *ConfigService) subscriptionStopped(seq string) {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	s.subscriptionIssue = "DELIVERY_UNAVAILABLE"
	stopped := activityEntry("warning", "system", "activity.subscription.stopped", "activity.subscription.stopped", nil)
	stopped.Code = "DELIVERY_UNAVAILABLE"
	s.workspace.appendActivity(stopped)
	emitDelivery(seq, "")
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
	workspace := s.workspace.workspace
	digest := sha256.Sum256(secret)
	id, err := workspace.SubscriptionTarget(ctx, digest[:])
	if err != nil || id == "" {
		return nil, "", ""
	}
	entry, err := workspace.Subscription(ctx, id)
	defer clear(entry.Token)
	if err != nil || !entry.Enabled || !delivery.TokensEqual(entry.Token, secret) {
		return nil, "", ""
	}
	format, configName, err := workspace.TargetDescriptor(ctx, id)
	if err != nil {
		return nil, "", ""
	}
	style, found := deliveryFormatFor(format)
	if !found {
		return nil, "", ""
	}
	state, err := workspace.GenerationState(ctx, id)
	if err != nil {
		return nil, "", ""
	}
	return state.Artifact, style.media, exportFilename(configName, style.extension)
}
