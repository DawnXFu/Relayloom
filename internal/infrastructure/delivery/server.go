// Package delivery serves locally published artifacts over HTTP.
//
// The server owns everything that needs syscalls: the TCP listener, the port
// retry policy and the HTTP routing with its bearer validation. Callers supply
// a Provider that resolves a validated bearer token into the artifact to serve,
// so transport services never import net or net/http themselves.
//
// One listener serves one scope: an endpoint bound to 127.0.0.1 stays private to
// this machine, an endpoint bound to 0.0.0.0 answers on every IPv4 interface.
// The scope is a BindOptions field rather than a second server type, so the
// routing, the port retry and the shutdown rules stay single-implementation.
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
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"relayloom/internal/infrastructure/platform"
)

// ErrPortConflict reports that another process already holds the port.
var ErrPortConflict = errors.New("delivery: subscription port is already in use")

// ErrPortDenied reports that the account may not bind the port.
var ErrPortDenied = errors.New("delivery: subscription port is not permitted")

// ErrServerClosed reports that Bind ran after Shutdown permanently closed the server.
var ErrServerClosed = errors.New("delivery: subscription server is closed")

// ErrInvalidHost reports a bind request whose host cannot be published: an
// external scope without a host, or one that is not a plain interface address.
var ErrInvalidHost = errors.New("delivery: invalid subscription bind host")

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

// loopbackHost is the default interface: the endpoint is reachable only from
// this machine.
const loopbackHost = "127.0.0.1"

// routePrefix is the path every subscription link starts with. It lives beside
// the request validation that demands it, so a published link cannot drift from
// the route that serves it.
const routePrefix = "/s/"

// maxConcurrentRequests bounds how many provider lookups one server runs at
// once. Each download holds a connection slot for as long as the client reads
// it, so an unbounded burst would starve the rest of the process.
const maxConcurrentRequests = 32

// Host header limits. A hostname is at most 253 bytes, each label 63, and a
// bracketed IPv6 literal plus its port needs a few bytes more.
const (
	maxHostnameLength      = 253
	maxHostnameLabelLength = 63
	maxHostWithPortLength  = 253 + len("[]:65535")
)

// BindOptions describes one delivery binding. Host is the interface to listen
// on: "127.0.0.1" keeps the endpoint private to this machine, "0.0.0.0" exposes
// it on every IPv4 interface. External must be true for a non-loopback host, so
// request validation switches to the policy that scope needs.
type BindOptions struct {
	Host     string
	Port     int
	External bool
}

// HostPolicy decides whether the Host header of an incoming request addresses
// this server. It is the extension point that keeps the loopback rule and the
// external rule apart: a binding installs the policy its scope requires instead
// of the handler growing another conditional per scope.
type HostPolicy func(host string) bool

// loopbackHostPolicy accepts exactly the host:port the loopback binding
// published. Nothing else reaches the provider, so a DNS rebind or a forged
// Host header cannot read a subscription through the private listener.
func loopbackHostPolicy(expectedAddr string) HostPolicy {
	return func(host string) bool { return host == expectedAddr }
}

// externalHostPolicy accepts what an external client or a reverse proxy sends:
// an IPv4 or IPv6 address, a hostname, and either shape with an optional port.
// It rejects an empty value and anything carrying whitespace, control characters
// or a path separator, because those only appear in a forged or malformed Host.
func externalHostPolicy() HostPolicy {
	return func(host string) bool { return validExternalHost(host) }
}

func validExternalHost(host string) bool {
	if host == "" || len(host) > maxHostWithPortLength {
		return false
	}
	for _, r := range host {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == 0 || r == '/' || r == '\\' {
			return false
		}
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.IsValid()
	}
	if inner, ok := strings.CutPrefix(host, "["); ok {
		// A bracketed IPv6 literal without a port, for example [::1].
		if literal, closed := strings.CutSuffix(inner, "]"); closed {
			addr, err := netip.ParseAddr(literal)
			return err == nil && addr.IsValid() && addr.Is6()
		}
	}
	if name, port, err := net.SplitHostPort(host); err == nil {
		return validHostPort(port) && validExternalHostName(name)
	}
	return validExternalHostName(host)
}

// validExternalHostName accepts an address literal or a hostname. It also
// validates the host part of a Host header that carries a port.
func validExternalHostName(name string) bool {
	if name == "" {
		return false
	}
	if addr, err := netip.ParseAddr(name); err == nil {
		return addr.IsValid()
	}
	return validHostname(name)
}

func validHostPort(port string) bool {
	if port == "" || len(port) > 5 {
		return false
	}
	for i := 0; i < len(port); i++ {
		if port[i] < '0' || port[i] > '9' {
			return false
		}
	}
	number, err := strconv.Atoi(port)
	return err == nil && number >= 1 && number <= 65535
}

// validHostname checks the dotted-label shape a proxy or a LAN client sends. A
// name made only of digits and dots is a mistyped IPv4 literal, not a hostname.
func validHostname(name string) bool {
	name = strings.TrimSuffix(name, ".")
	if name == "" || len(name) > maxHostnameLength {
		return false
	}
	numericOnly := true
	for _, label := range strings.Split(name, ".") {
		if label == "" || len(label) > maxHostnameLabelLength {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			switch {
			case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
				numericOnly = false
			case c >= '0' && c <= '9', c == '-':
			default:
				return false
			}
		}
	}
	return !numericOnly
}

// Provider resolves a bearer token into the artifact to serve, its media type
// and an optional download filename. An empty payload serves 404. The provider
// runs after the request has passed host, method and token-shape validation.
type Provider func(ctx context.Context, token []byte) (content []byte, media string, filename string)

// Server is one HTTP delivery endpoint. A Server is safe for concurrent use;
// Bind and Close may run while requests are being served.
type Server struct {
	provider Provider

	// listen and portOwners are the syscall surface of a bind. They are fields
	// rather than direct calls so a bind for an interface this machine must not
	// touch in a test (0.0.0.0 raises a firewall prompt) is still covered end to
	// end.
	listen     func(network, address string) (net.Listener, error)
	portOwners func(port int, allIPv4 bool) ([]platform.PortOwner, error)
	// hostPolicy, when set, replaces the policy a binding would install from its
	// scope. A caller that accepts further Host shapes supplies its own.
	hostPolicy HostPolicy

	mu       sync.Mutex
	listener net.Listener
	http     *http.Server
	address  string
	port     int
	external bool
	closed   bool
	inflight chan struct{}
}

// NewServer returns a delivery server that asks provider for every payload.
func NewServer(provider Provider) *Server {
	return &Server{
		provider:   provider,
		listen:     net.Listen,
		portOwners: platform.PortOwnersForScope,
		inflight:   make(chan struct{}, maxConcurrentRequests),
	}
}

// Endpoint is the loopback host:port a client uses to reach a bound port.
func Endpoint(port int) string {
	return net.JoinHostPort(loopbackHost, strconv.Itoa(port))
}

// Path is the request path that carries one bearer token.
func Path(token []byte) string {
	return routePrefix + base64.RawURLEncoding.EncodeToString(token)
}

// URL is the address one client reads a subscription from. The route prefix and
// the bearer encoding live here, beside the request validation that accepts
// them, so a URL the desktop shows always matches what a bound server serves.
func URL(port int, token []byte) string {
	return "http://" + Endpoint(port) + Path(token)
}

// Bind starts serving on the loopback address. Any previous listener is closed
// first. onStopped, when not nil, runs once if serving ends without Close.
func (s *Server) Bind(port int, onStopped func()) error {
	return s.BindWithOptions(BindOptions{Host: loopbackHost, Port: port, External: false}, onStopped)
}

// BindWithOptions starts serving on the requested interface and port. Any
// previous listener is closed before the new one is bound, which is also what
// lets one port move from 127.0.0.1 to 0.0.0.0 without this program reporting
// itself as the process holding the port. onStopped, when not nil, runs once if
// serving ends without Close.
func (s *Server) BindWithOptions(opts BindOptions, onStopped func()) error {
	host := opts.Host
	if host == "" {
		if opts.External {
			return ErrInvalidHost
		}
		host = loopbackHost
	}
	if opts.External && !validExternalHost(host) {
		return ErrInvalidHost
	}
	address := net.JoinHostPort(host, strconv.Itoa(opts.Port))
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrServerClosed
	}
	policy := s.hostPolicy
	if policy == nil {
		if opts.External {
			policy = externalHostPolicy()
		} else {
			policy = loopbackHostPolicy(address)
		}
	}
	inflight := s.inflight
	if inflight == nil {
		inflight = make(chan struct{}, maxConcurrentRequests)
		s.inflight = inflight
	}
	previousListener, previousServer := s.listener, s.http
	s.listener, s.http = nil, nil
	s.mu.Unlock()
	// The previous binding is released before the new socket is opened, so a
	// bind on another scope can reuse the same port.
	if previousListener != nil {
		_ = previousListener.Close()
	}
	if previousServer != nil {
		_ = previousServer.Close()
	}
	listener, err := s.bindListener(host, opts.Port, opts.External)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.serve(w, r, policy, inflight)
	}), ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 4096,
		ErrorLog: log.New(io.Discard, "", 0)}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = listener.Close()
		return ErrServerClosed
	}
	// A binding that raced this one is superseded rather than leaked.
	racedListener, racedServer := s.listener, s.http
	s.listener, s.http = listener, server
	s.address, s.port, s.external = address, opts.Port, opts.External
	s.mu.Unlock()
	if racedListener != nil {
		_ = racedListener.Close()
	}
	if racedServer != nil {
		_ = racedServer.Close()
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

// bindListener opens the listening socket for one scope, retrying and reclaiming
// as the port policy allows.
func (s *Server) bindListener(host string, port int, allIPv4 bool) (net.Listener, error) {
	s.mu.Lock()
	binder := makeBinder(s.listen, s.portOwners)
	s.mu.Unlock()
	return binder.listenWithRetry(host, port, allIPv4)
}

// Drain stops accepting new connections and waits for the requests already in
// flight, so moving an endpoint between scopes never cuts a subscription
// download in half. It detaches the binding without latching the server closed,
// so the next scope may bind again; a ctx that expires drops what is left.
func (s *Server) Drain(ctx context.Context) {
	s.mu.Lock()
	listener, server := s.listener, s.http
	s.listener, s.http = nil, nil
	s.mu.Unlock()
	if server == nil {
		if listener != nil {
			_ = listener.Close()
		}
		return
	}
	// Shutdown closes the listener and the idle connections itself. A context
	// that expires falls back to Close, so Drain never blocks past its deadline.
	if err := server.Shutdown(ctx); err != nil {
		_ = server.Close()
	}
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

// Address is the host:port of the current or most recent binding.
func (s *Server) Address() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.address
}

// External reports whether the current or most recent binding serves beyond
// loopback.
func (s *Server) External() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.external
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request, policy HostPolicy, inflight chan struct{}) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	token, valid := strings.CutPrefix(r.URL.Path, routePrefix)
	if policy == nil || !policy(r.Host) || !valid || len(token) != 43 || r.URL.RawPath != "" || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.IsAbs() {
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
	// The provider is reached only with a slot in hand: a burst beyond the limit
	// is told to come back instead of queueing behind the requests in flight.
	select {
	case inflight <- struct{}{}:
		defer func() { <-inflight }()
	default:
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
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
