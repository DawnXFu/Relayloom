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

	"relayloom/internal/domain/netaddr"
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
// on: "127.0.0.1" keeps the endpoint private to this machine, a concrete
// external IPv4 binds that single NIC alongside a companion 127.0.0.1 listener,
// and "0.0.0.0" exposes the legacy wildcard scope on every IPv4 interface.
// External must be true for any non-loopback scope.
//
// Security note: external listeners install externalHostPolicy(), which accepts
// syntactically valid IP literals and hostnames so mDNS/LAN names and reverse
// proxies work; request authorization is enforced by the 256-bit bearer token
// in /s/{token}. Loopback companion listeners always enforce strict
// loopbackHostPolicy("127.0.0.1:<port>").
type BindOptions struct {
	Host     string
	Port     int
	External bool
}

// StopKind distinguishes whether a listening failure took down the whole
// endpoint (loopback/wildcard) or only the external NIC listener while the
// companion 127.0.0.1 listener keeps serving.
type StopKind string

const (
	StopLoopback StopKind = "loopback"
	StopExternal StopKind = "external"
)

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

type activeBinding struct {
	host     string
	port     int
	listener net.Listener
	server   *http.Server
}

// Server is one HTTP delivery endpoint. A Server is safe for concurrent use;
// Bind and Close may run while requests are being served.
//
// Internally it manages two explicit listener slots:
//   - loopback: serves 127.0.0.1:<port> with strict loopbackHostPolicy.
//   - external: serves either a single external IPv4 NIC (<ip>:<port>) or the
//     legacy wildcard (0.0.0.0:<port>) with externalHostPolicy.
//
// Keeping the two slots independent lets a single-NIC switch bind NIC B before
// draining NIC A (zero-downtime cutover) and lets an external NIC drop degrade
// cleanly without interrupting local 127.0.0.1 clients.
type Server struct {
	provider Provider

	// listen, portOwners and portOwnersForHost are the syscall surface of a bind.
	// They are fields rather than direct calls so a bind for an interface this
	// machine must not touch in a test is still covered end to end.
	listen            func(network, address string) (net.Listener, error)
	portOwners        func(port int, allIPv4 bool) ([]platform.PortOwner, error)
	portOwnersForHost func(port int, host string) ([]platform.PortOwner, error)
	// hostPolicy, when set, replaces the policy a binding would install from its
	// scope. A caller that accepts further Host shapes supplies its own.
	hostPolicy HostPolicy

	mu        sync.Mutex
	loopback  *activeBinding
	external  *activeBinding
	onStopped func(StopKind)
	address   string
	port      int
	externalF bool
	closed    bool
	inflight  chan struct{}
}

// NewServer returns a delivery server that asks provider for every payload.
func NewServer(provider Provider) *Server {
	return &Server{
		provider:          provider,
		listen:            net.Listen,
		portOwnersForHost: platform.PortOwnersForHost,
		inflight:          make(chan struct{}, maxConcurrentRequests),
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

// BindWithOptions starts serving on the requested interface and port. It wraps
// BindWithOptionsStop for callers that do not distinguish external-only drops.
func (s *Server) BindWithOptions(opts BindOptions, onStopped func()) error {
	var wrapped func(StopKind)
	if onStopped != nil {
		wrapped = func(StopKind) { onStopped() }
	}
	return s.BindWithOptionsStop(opts, wrapped)
}

// validateBindHost checks that host is a valid IPv4 bind target rather than an
// arbitrary HTTP Host header value.
func validateBindHost(host string, external bool) (string, error) {
	trimmed := strings.TrimSpace(host)
	if !external {
		if trimmed == "" || trimmed == loopbackHost {
			return loopbackHost, nil
		}
		return "", ErrInvalidHost
	}
	if trimmed == "0.0.0.0" || trimmed == loopbackHost || netaddr.IsConcreteExternalIPv4(trimmed) {
		return trimmed, nil
	}
	return "", ErrInvalidHost
}

// BindWithOptionsStop starts serving on the requested interface and port and
// reports unexpected listener stops with their StopKind.
//
// For single-NIC external binds (a concrete non-loopback IPv4), a companion
// loopback listener on 127.0.0.1:<port> stays active alongside the external NIC.
// Switching between two concrete NICs on the same port binds the new NIC before
// closing the old one, so a failed bind leaves both the prior NIC and 127.0.0.1
// uninterrupted.
func (s *Server) BindWithOptionsStop(opts BindOptions, onStopped func(StopKind)) error {
	host, err := validateBindHost(opts.Host, opts.External)
	if err != nil {
		return err
	}
	address := net.JoinHostPort(host, strconv.Itoa(opts.Port))
	singleNIC := opts.External && netaddr.IsConcreteExternalIPv4(host)

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrServerClosed
	}
	customPolicy := s.hostPolicy
	inflight := s.inflight
	if inflight == nil {
		inflight = make(chan struct{}, maxConcurrentRequests)
		s.inflight = inflight
	}
	prevLoopback, prevExternal := s.loopback, s.external

	// Decide which existing listeners must be released before opening new ones
	// vs kept alive for zero-downtime reuse/rollback.
	var closeBefore []*activeBinding
	keepLoopback := false
	keepExternalDuringSwap := false
	switch {
	case !opts.External:
		// Disabling external access: always close external first; reuse an
		// existing loopback slot on the same port when already serving.
		if prevExternal != nil {
			closeBefore = append(closeBefore, prevExternal)
			s.external = nil
		}
		if prevLoopback != nil && prevLoopback.port == opts.Port && prevLoopback.host == loopbackHost {
			keepLoopback = true
		} else if prevLoopback != nil {
			closeBefore = append(closeBefore, prevLoopback)
			s.loopback = nil
		}
	case singleNIC:
		// Single-NIC external bind: reuse loopback on the same port, and when
		// switching from another concrete NIC on the same port, bind the new NIC
		// FIRST so a bind failure preserves the working NIC and loopback.
		if prevLoopback != nil && prevLoopback.port == opts.Port && prevLoopback.host == loopbackHost {
			keepLoopback = true
		} else if prevLoopback != nil {
			closeBefore = append(closeBefore, prevLoopback)
			s.loopback = nil
		}
		if prevExternal != nil {
			samePortDifferentNIC := prevExternal.port == opts.Port &&
				netaddr.IsConcreteExternalIPv4(prevExternal.host) &&
				prevExternal.host != host
			if samePortDifferentNIC && keepLoopback {
				keepExternalDuringSwap = true
			} else {
				closeBefore = append(closeBefore, prevExternal)
				s.external = nil
			}
		}
	default:
		// Wildcard 0.0.0.0 (or external loopback test binding): release both
		// previous slots before binding so 127.0.0.1 does not conflict with 0.0.0.0.
		if prevExternal != nil {
			closeBefore = append(closeBefore, prevExternal)
			s.external = nil
		}
		if prevLoopback != nil {
			closeBefore = append(closeBefore, prevLoopback)
			s.loopback = nil
		}
	}
	s.mu.Unlock()

	closeBindingSlice(closeBefore)

	extPolicy := customPolicy
	if extPolicy == nil {
		if opts.External {
			extPolicy = externalHostPolicy()
		} else {
			extPolicy = loopbackHostPolicy(address)
		}
	}
	lbPolicy := customPolicy
	if lbPolicy == nil {
		lbPolicy = loopbackHostPolicy(Endpoint(opts.Port))
	}

	var newLoopback *activeBinding
	var newExternal *activeBinding

	if !opts.External {
		if !keepLoopback {
			listener, bindErr := s.bindListener(loopbackHost, opts.Port, false)
			if bindErr != nil {
				return bindErr
			}
			newLoopback = &activeBinding{
				host:     loopbackHost,
				port:     opts.Port,
				listener: listener,
				server:   s.newHTTPServer(lbPolicy, inflight),
			}
		}
	} else {
		extListener, bindErr := s.bindListener(host, opts.Port, true)
		if bindErr != nil {
			return bindErr
		}
		newExternal = &activeBinding{
			host:     host,
			port:     opts.Port,
			listener: extListener,
			server:   s.newHTTPServer(extPolicy, inflight),
		}
		if singleNIC && !keepLoopback {
			lbListener, lbErr := s.bindListener(loopbackHost, opts.Port, false)
			if lbErr != nil {
				_ = extListener.Close()
				return lbErr
			}
			newLoopback = &activeBinding{
				host:     loopbackHost,
				port:     opts.Port,
				listener: lbListener,
				server:   s.newHTTPServer(lbPolicy, inflight),
			}
		}
	}

	var replaceAfter []*activeBinding
	s.mu.Lock()
	if !s.closed && (!opts.External || singleNIC) && s.loopback == nil && newLoopback == nil {
		// Companion loopback stopped unexpectedly while bindListener ran unlocked;
		// bind a fresh loopback listener before committing so 127.0.0.1 is never lost.
		s.mu.Unlock()
		lbListener, lbErr := s.bindListener(loopbackHost, opts.Port, false)
		if lbErr != nil {
			closeBindingSlice([]*activeBinding{newExternal})
			return lbErr
		}
		newLoopback = &activeBinding{
			host:     loopbackHost,
			port:     opts.Port,
			listener: lbListener,
			server:   s.newHTTPServer(lbPolicy, inflight),
		}
		s.mu.Lock()
	}
	if s.closed {
		s.mu.Unlock()
		closeBindingSlice([]*activeBinding{newExternal, newLoopback})
		return ErrServerClosed
	}
	if !opts.External {
		if s.external != nil {
			replaceAfter = append(replaceAfter, s.external)
			s.external = nil
		}
		if newLoopback != nil {
			if s.loopback != nil {
				replaceAfter = append(replaceAfter, s.loopback)
			}
			s.loopback = newLoopback
		}
	} else {
		if keepExternalDuringSwap && s.external != nil {
			replaceAfter = append(replaceAfter, s.external)
		} else if s.external != nil {
			replaceAfter = append(replaceAfter, s.external)
		}
		s.external = newExternal
		if singleNIC {
			if newLoopback != nil {
				if s.loopback != nil {
					replaceAfter = append(replaceAfter, s.loopback)
				}
				s.loopback = newLoopback
			}
		} else if s.loopback != nil {
			replaceAfter = append(replaceAfter, s.loopback)
			s.loopback = nil
		}
	}
	s.onStopped = onStopped
	s.address, s.port, s.externalF = address, opts.Port, opts.External
	s.mu.Unlock()

	if newExternal != nil {
		s.serveBinding(newExternal, true)
	}
	if newLoopback != nil {
		s.serveBinding(newLoopback, false)
	}
	closeBindingSlice(replaceAfter)
	return nil
}

func (s *Server) serveBinding(b *activeBinding, isExternal bool) {
	go func() {
		err := b.server.Serve(b.listener)
		if errors.Is(err, http.ErrServerClosed) || err == nil {
			return
		}
		var toClose []*activeBinding
		var callback func(StopKind)
		var kind StopKind
		s.mu.Lock()
		if isExternal {
			if s.external == b {
				toClose = append(toClose, b)
				s.external = nil
				callback = s.onStopped
				if s.loopback != nil {
					// Companion loopback stays alive: report an external-only
					// drop so the gateway degrades cleanly to loopback.
					s.address = Endpoint(s.loopback.port)
					s.externalF = false
					kind = StopExternal
				} else {
					kind = StopLoopback
				}
			}
		} else if s.loopback == b {
			toClose = append(toClose, b)
			s.loopback = nil
			if s.external != nil {
				toClose = append(toClose, s.external)
				s.external = nil
			}
			callback = s.onStopped
			kind = StopLoopback
		}
		s.mu.Unlock()
		closeBindingSlice(toClose)
		if callback != nil && kind != "" {
			callback(kind)
		}
	}()
}

func (s *Server) newHTTPServer(policy HostPolicy, inflight chan struct{}) *http.Server {
	return &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.serve(w, r, policy, inflight)
		}),
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       10 * time.Second,
		MaxHeaderBytes:    4096,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
}

// closeBinding marks the HTTP server shut down first (so Serve returns
// http.ErrServerClosed) and also closes the listener directly in case the Serve
// goroutine has not yet registered it with http.Server.
func closeBinding(b *activeBinding) {
	if b == nil {
		return
	}
	if b.server != nil {
		_ = b.server.Close()
	}
	if b.listener != nil {
		_ = b.listener.Close()
	}
}

func closeBindingSlice(bindings []*activeBinding) {
	for _, b := range bindings {
		closeBinding(b)
	}
}

// bindListener opens the listening socket for one scope, retrying and reclaiming
// as the port policy allows.
func (s *Server) bindListener(host string, port int, allIPv4 bool) (net.Listener, error) {
	s.mu.Lock()
	b := makeBinder(s.listen, s.portOwners, s.portOwnersForHost)
	s.mu.Unlock()
	return b.listenWithRetry(host, port, allIPv4)
}

// Drain stops accepting new connections and waits for the requests already in
// flight, so moving an endpoint between scopes never cuts a subscription
// download in half. It detaches the binding without latching the server closed,
// so the next scope may bind again; a ctx that expires drops what is left.
func (s *Server) Drain(ctx context.Context) {
	s.mu.Lock()
	var bindings []*activeBinding
	if s.external != nil {
		bindings = append(bindings, s.external)
		s.external = nil
	}
	if s.loopback != nil {
		bindings = append(bindings, s.loopback)
		s.loopback = nil
	}
	s.mu.Unlock()
	if len(bindings) == 0 {
		return
	}
	var wg sync.WaitGroup
	for _, b := range bindings {
		binding := b
		wg.Add(1)
		go func() {
			defer wg.Done()
			if binding.server == nil {
				if binding.listener != nil {
					_ = binding.listener.Close()
				}
				return
			}
			// Shutdown closes the listener and the idle connections itself. A context
			// that expires falls back to Close, so Drain never blocks past its deadline.
			if err := binding.server.Shutdown(ctx); err != nil {
				_ = binding.server.Close()
			}
		}()
	}
	wg.Wait()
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
	bindings := []*activeBinding{s.external, s.loopback}
	s.external, s.loopback = nil, nil
	s.mu.Unlock()
	// Closing the HTTP server drops the idle keep-alive connections the
	// listener close would leave open, so a closed endpoint answers no further
	// request even from a client that already had a connection.
	closeBindingSlice(bindings)
}

// Listening reports whether a listener is currently serving.
func (s *Server) Listening() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loopback != nil || s.external != nil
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
	return s.externalF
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
