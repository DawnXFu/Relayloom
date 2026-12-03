package desktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"
)

const subscriptionAddress = "127.0.0.1:47891"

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
	if err != nil || !entry.Enabled || s.subscriptionServer == nil {
		return problemKey[string]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryUnavailable2", nil)
	}
	return success("http://" + subscriptionEndpoint(s.subscriptionPort) + "/s/" + base64.RawURLEncoding.EncodeToString(entry.Token))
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
			return problemKey[bool]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryUnavailable3", nil)
		}
		if s.refreshingConfigs[owner] != nil {
			return configurationConflict[bool]("CONFIGURATION_UPDATING", "")
		}
	}
	entry, err := workspace.Subscription(ctx, id)
	if err != nil {
		return problemKey[bool]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryUnavailable3", nil)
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
		return problemKey[bool]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryUnavailable4", nil)
	}
	settings, _ := workspace.Settings(ctx)
	emitDelivery(strconv.FormatInt(settings.Revision, 10), id)
	return success(true)
}

func subscriptionEndpoint(port int) string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
}

func (s *ConfigService) GetSubscriptionServerStatus(ctx context.Context) Result[SubscriptionStatus] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[SubscriptionStatus]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryUnavailable5", nil)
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
		return problemKey[SubscriptionStatus]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryUnavailable6", nil)
	}
	s.subscriptionActive = true
	s.bindSubscriptions(settings.SubscriptionPort, strconv.FormatInt(settings.Revision, 10))
	return success(s.deliveryStatus())
}

func (s *ConfigService) deliveryStatus() SubscriptionStatus {
	status := SubscriptionStatus{State: "enabled", Port: s.subscriptionPort}
	if s.subscriptionServer == nil {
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
	if s.subscriptionServer != nil {
		if s.subscriptionPort == port {
			return
		}
		_ = s.subscriptionServer.Close()
		s.subscriptionServer = nil
	}
	s.subscriptionPort, s.subscriptionIssue = port, ""
	address := subscriptionEndpoint(port)
	listener, err := net.Listen("tcp4", address)
	if err != nil {
		s.subscriptionIssue = "DELIVERY_UNAVAILABLE"
		if errors.Is(err, windows.WSAEADDRINUSE) || errors.Is(err, windows.WSAEACCES) {
			s.subscriptionIssue = "SUBSCRIPTION_PORT_CONFLICT"
		}
		entry := activityEntry("warning", "system", "activity.subscription.startFailed", "activity.subscription.startFailedDetail",
			map[string]string{"port": strconv.Itoa(port), "reason": activityDetail(s.subscriptionIssue)})
		entry.Code = s.subscriptionIssue
		s.workspace.appendActivity(entry)
		emitDelivery(seq, "")
		return
	}
	server := s.subscriptionHTTP(address)
	s.subscriptionServer = server
	go func() {
		err := server.Serve(listener)
		if !errors.Is(err, http.ErrServerClosed) {
			s.workspace.mu.Lock()
			defer s.workspace.mu.Unlock()
			if s.subscriptionServer == server {
				s.subscriptionServer, s.subscriptionIssue = nil, "DELIVERY_UNAVAILABLE"
				stopped := activityEntry("warning", "system", "activity.subscription.stopped", "activity.subscription.stopped", nil)
				stopped.Code = "DELIVERY_UNAVAILABLE"
				s.workspace.appendActivity(stopped)
				emitDelivery(seq, "")
			}
		}
	}()
	s.workspace.recordActivityKey("info", "system", "activity.subscription.started", "activity.subscription.startedDetail",
		map[string]string{"port": strconv.Itoa(port)})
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

func (s *ConfigService) subscriptionHTTP(address string) *http.Server {
	return &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.serveSubscription(w, r, address)
	}), ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 4096,
		ErrorLog: log.New(io.Discard, "", 0)}
}

func (s *ConfigService) serveSubscription(w http.ResponseWriter, r *http.Request, address string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	token, valid := strings.CutPrefix(r.URL.Path, "/s/")
	if r.Host != address || !valid || len(token) != 43 || r.URL.RawPath != "" || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.IsAbs() {
		http.NotFound(w, r)
		return
	}
	secret, err := base64.RawURLEncoding.Strict().DecodeString(token)
	defer clear(secret)
	if err != nil || len(secret) != 32 {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	content, media := s.subscriptionContent(r.Context(), secret)
	defer clear(content)
	if len(content) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", media)
	w.Header().Set("Content-Length", strconv.Itoa(len(content)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(content)
	}
}

func (s *ConfigService) subscriptionContent(ctx context.Context, secret []byte) ([]byte, string) {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	workspace := s.workspace.workspace
	digest := sha256.Sum256(secret)
	id, err := workspace.SubscriptionTarget(ctx, digest[:])
	if err != nil || id == "" {
		return nil, ""
	}
	entry, err := workspace.Subscription(ctx, id)
	defer clear(entry.Token)
	if err != nil || !entry.Enabled || subtle.ConstantTimeCompare(entry.Token, secret) != 1 {
		return nil, ""
	}
	format, err := workspace.TargetFormat(ctx, id)
	if err != nil {
		return nil, ""
	}
	delivery, found := deliveryFormatFor(format)
	if !found {
		return nil, ""
	}
	state, err := workspace.GenerationState(ctx, id)
	if err != nil {
		return nil, ""
	}
	return state.Artifact, delivery.media
}
