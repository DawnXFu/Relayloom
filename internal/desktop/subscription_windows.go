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

func (s *ConfigService) RebindSubscriptionServer(ctx context.Context) Result[SubscriptionStatus] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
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
		reason, impact, _ := diagnosticMessage(code)
		status.State = "unavailable"
		status.Diagnostic = &Diagnostic{ID: "delivery/" + code, Code: code, Severity: "error", Subject: "workspace", FieldPath: "subscriptionPort", Reason: reason, Impact: impact}
	}
	return status
}

// bindSubscriptions is called with the workspace lock held.
func (s *ConfigService) bindSubscriptions(port int, seq string) {
	if s.subscriptions.Listening() {
		if s.subscriptionPort == port {
			return
		}
		s.subscriptions.Close()
	}
	s.subscriptionPort, s.subscriptionIssue = port, ""
	if err := s.subscriptions.Bind(port, func() { s.subscriptionStopped(seq) }); err != nil {
		s.subscriptionIssue = "DELIVERY_UNAVAILABLE"
		if errors.Is(err, delivery.ErrPortConflict) || errors.Is(err, delivery.ErrPortDenied) {
			s.subscriptionIssue = "SUBSCRIPTION_PORT_CONFLICT"
		}
		entry := activityEntry("warning", "system", "activity.subscription.startFailed", "activity.subscription.startFailedDetail",
			map[string]string{"port": strconv.Itoa(port), "reason": activityDetail(s.subscriptionIssue)})
		entry.Code = s.subscriptionIssue
		s.workspace.appendActivity(entry)
		emitDelivery(seq, "")
		return
	}
	s.workspace.recordActivityKey("info", "system", "activity.subscription.started", "activity.subscription.startedDetail",
		map[string]string{"port": strconv.Itoa(port)})
	emitDelivery(seq, "")
}

// subscriptionStopped records a delivery server that ended without Close. The
// listener only calls it while this binding is still the current one.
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
