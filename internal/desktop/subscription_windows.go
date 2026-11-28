package desktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const subscriptionAddress = "127.0.0.1:47891"

type SubscriptionChange struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

type SubscriptionStatus struct {
	State string `json:"state"`
}

func (s *ConfigService) GetSubscriptionStatus(ctx context.Context, request GroupRequest) Result[SubscriptionStatus] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	entry, err := s.workspace.workspace.Subscription(ctx, request.ID)
	defer clear(entry.Token)
	if err != nil {
		return problem[SubscriptionStatus]("DELIVERY_UNAVAILABLE", "无法读取订阅状态。")
	}
	state := "disabled"
	if entry.Enabled {
		state = "enabled"
		if s.subscriptionServer == nil {
			state = "unavailable"
		}
	}
	return success(SubscriptionStatus{State: state})
}

func (s *ConfigService) GetSubscriptionURL(ctx context.Context, request GroupRequest) Result[string] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	entry, err := s.workspace.workspace.Subscription(ctx, request.ID)
	defer clear(entry.Token)
	if err != nil || !entry.Enabled || s.subscriptionServer == nil {
		return problem[string]("DELIVERY_UNAVAILABLE", "本机订阅当前不可用。")
	}
	return success("http://" + subscriptionAddress + "/s/" + base64.RawURLEncoding.EncodeToString(entry.Token))
}

func (s *ConfigService) SetSubscriptionEnabled(ctx context.Context, request SubscriptionChange) Result[bool] {
	return s.changeSubscription(ctx, request.ID, &request.Enabled, false)
}

func (s *ConfigService) ResetSubscriptionCredential(ctx context.Context, request GroupRequest) Result[bool] {
	return s.changeSubscription(ctx, request.ID, nil, true)
}

func (s *ConfigService) changeSubscription(ctx context.Context, id string, enabled *bool, rotate bool) Result[bool] {
	if !validUUID(id) {
		return problem[bool]("INVALID_INPUT", "目标标识无效。")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	workspace := s.workspace.workspace
	entry, err := workspace.Subscription(ctx, id)
	if err != nil {
		return problem[bool]("DELIVERY_UNAVAILABLE", "无法读取本机订阅。")
	}
	defer clear(entry.Token)
	if enabled != nil {
		entry.Enabled = *enabled
	}
	if rotate || len(entry.Token) == 0 {
		token := make([]byte, 32)
		defer clear(token)
		if _, err := rand.Read(token); err != nil {
			return problem[bool]("INTERNAL_ERROR", "无法生成订阅凭据。")
		}
		entry.Token = token
	}
	digest := sha256.Sum256(entry.Token)
	if err := workspace.SaveSubscription(ctx, id, entry, digest[:]); err != nil {
		return problem[bool]("DELIVERY_UNAVAILABLE", "无法保存本机订阅。")
	}
	return success(true)
}

func (s *ConfigService) startSubscriptions() {
	listener, err := net.Listen("tcp4", subscriptionAddress)
	if err != nil {
		return
	}
	server := s.subscriptionHTTP(subscriptionAddress)
	s.subscriptionServer = server
	go func() { _ = server.Serve(listener) }()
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
	if r.Host != address || !valid || len(token) != 43 || r.URL.RawPath != "" || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	secret, err := base64.RawURLEncoding.Strict().DecodeString(token)
	defer clear(secret)
	if err != nil || len(secret) != 32 {
		http.NotFound(w, r)
		return
	}
	content := s.subscriptionContent(r.Context(), secret)
	defer clear(content)
	if len(content) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(content)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(content)
	}
}

func (s *ConfigService) subscriptionContent(ctx context.Context, secret []byte) []byte {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	workspace := s.workspace.workspace
	digest := sha256.Sum256(secret)
	id, err := workspace.SubscriptionTarget(ctx, digest[:])
	if err != nil || id == "" {
		return nil
	}
	entry, err := workspace.Subscription(ctx, id)
	defer clear(entry.Token)
	if err != nil || !entry.Enabled || subtle.ConstantTimeCompare(entry.Token, secret) != 1 {
		return nil
	}
	state, err := workspace.GenerationState(ctx, id)
	if err != nil {
		return nil
	}
	return state.Artifact
}
