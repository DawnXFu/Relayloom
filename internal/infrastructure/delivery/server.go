// Package delivery serves locally published artifacts over loopback HTTP.
//
// The server owns everything that needs syscalls: the TCP listener, the port
// retry policy and the HTTP routing with its bearer validation. Callers supply
// a Provider that resolves a validated bearer token into the artifact to serve,
// so transport services never import net or net/http themselves.
package delivery

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// ErrPortConflict reports that another process already holds the port.
var ErrPortConflict = errors.New("delivery: subscription port is already in use")

// ErrPortDenied reports that the account may not bind the port.
var ErrPortDenied = errors.New("delivery: subscription port is not permitted")

// ErrServerClosed reports that Bind ran after Shutdown permanently closed the server.
var ErrServerClosed = errors.New("delivery: subscription server is closed")

// ConflictError is the ErrPortConflict case after the bounded bind retry. It
// names the process holding the port when the platform can resolve one, so the
// caller can show the user which program to close instead of a bare "in use".
type ConflictError struct {
	Port  int
	Owner string
}

func (e *ConflictError) Error() string {
	if e.Owner == "" {
		return fmt.Sprintf("delivery: subscription port %d is already in use", e.Port)
	}
	return fmt.Sprintf("delivery: subscription port %d is held by %s", e.Port, e.Owner)
}

// Unwrap keeps errors.Is(err, ErrPortConflict) true for every caller that only
// branches on the sentinel.
func (e *ConflictError) Unwrap() error { return ErrPortConflict }

// Bind retries a handful of times before giving up, because the usual conflict
// is this program's own previous process still finishing its shutdown. The
// delays stay short enough that a real conflict is reported promptly.
const (
	bindAttempts = 4
	bindBackoff  = 60 * time.Millisecond
)

// Provider resolves a bearer token into the artifact to serve, its media type
// and an optional download filename. An empty payload serves 404. The provider
// runs after the request has passed host, method and token-shape validation.
type Provider func(ctx context.Context, token []byte) (content []byte, media string, filename string)

// Server is one loopback HTTP delivery endpoint. A Server is safe for concurrent
// use; Bind and Close may run while requests are being served.
type Server struct {
	provider Provider

	mu       sync.Mutex
	listener net.Listener
	http     *http.Server
	address  string
	port     int
	closed   bool
}

// NewServer returns a delivery server that asks provider for every payload.
func NewServer(provider Provider) *Server {
	return &Server{provider: provider}
}

// Endpoint is the loopback host:port a client uses to reach a bound port.
func Endpoint(port int) string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
}

// URL is the address one client reads a subscription from. The route prefix and
// the bearer encoding live here, beside the request validation that accepts
// them, so a URL the desktop shows always matches what a bound server serves.
func URL(port int, token []byte) string {
	return "http://" + Endpoint(port) + "/s/" + base64.RawURLEncoding.EncodeToString(token)
}

// Bind starts serving on the loopback address. Any previous listener is closed
// first. onStopped, when not nil, runs once if serving ends without Close.
func (s *Server) Bind(port int, onStopped func()) error {
	s.mu.Lock()
	alreadyClosed := s.closed
	s.mu.Unlock()
	if alreadyClosed {
		return ErrServerClosed
	}
	address := Endpoint(port)
	listener, err := listenWithRetry(port)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.serve(w, r, address)
	}), ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 4096,
		ErrorLog: log.New(io.Discard, "", 0)}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = listener.Close()
		return ErrServerClosed
	}
	previousListener, previousServer := s.listener, s.http
	s.listener, s.http, s.address, s.port = listener, server, address, port
	s.mu.Unlock()
	if previousListener != nil {
		_ = previousListener.Close()
	}
	if previousServer != nil {
		_ = previousServer.Close()
	}
	go func() {
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) || err == nil {
			return
		}
		s.mu.Lock()
		stopped := s.http == server
		if stopped {
			s.listener, s.http = nil, nil
		}
		s.mu.Unlock()
		if stopped && onStopped != nil {
			onStopped()
		}
	}()
	return nil
}

// Close stops serving without preventing a later Bind (used when moving ports).
// It is idempotent and safe to call before Bind.
func (s *Server) Close() {
	s.close(false)
}

// Shutdown permanently stops serving and prevents any concurrent or subsequent
// Bind from installing a new listener.
func (s *Server) Shutdown() {
	s.close(true)
}

func (s *Server) close(permanent bool) {
	s.mu.Lock()
	if permanent {
		s.closed = true
	}
	listener, server := s.listener, s.http
	s.listener, s.http = nil, nil
	s.mu.Unlock()
	if listener != nil {
		_ = listener.Close()
	}
	// Closing the HTTP server drops the idle keep-alive connections the
	// listener close would leave open, so a closed endpoint answers no further
	// request even from a client that already had a connection.
	if server != nil {
		_ = server.Close()
	}
}

// Listening reports whether a listener is currently serving.
func (s *Server) Listening() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listener != nil
}

// Port is the port of the current or most recent binding.
func (s *Server) Port() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.port
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request, address string) {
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
	content, media, filename := s.provider(r.Context(), secret)
	defer clear(content)
	if len(content) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", media)
	if disposition := contentDisposition(filename); disposition != "" {
		w.Header().Set("Content-Disposition", disposition)
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(content)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(content)
	}
}

func contentDisposition(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|', ';':
			return '_'
		}
		return r
	}, strings.TrimSpace(raw))
	cleaned = strings.Trim(cleaned, ". ")
	if cleaned == "" {
		return ""
	}
	ext := filepath.Ext(cleaned)
	stem := strings.TrimSuffix(cleaned, ext)
	var asciiStem strings.Builder
	for _, r := range stem {
		if r >= 0x20 && r <= 0x7E && r != '"' && r != '\\' && r != ';' {
			asciiStem.WriteRune(r)
		}
	}
	fallbackStem := strings.Trim(asciiStem.String(), ". ")
	if fallbackStem == "" {
		fallbackStem = "Relayloom"
	}
	var asciiExt strings.Builder
	for _, r := range ext {
		if r >= 0x20 && r <= 0x7E && r != '"' && r != '\\' && r != ';' {
			asciiExt.WriteRune(r)
		}
	}
	fallback := fallbackStem + asciiExt.String()
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, fallback, encodeRFC5987(cleaned))
}

func encodeRFC5987(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
