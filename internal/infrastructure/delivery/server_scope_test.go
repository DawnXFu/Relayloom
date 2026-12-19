package delivery

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"relayloom/internal/infrastructure/platform"
)

// fakeListener is a net.Listener that never touches a socket. Accept blocks
// until Close, which is exactly what http.Server.Serve expects, so a scope this
// machine must not bind for real (0.0.0.0 raises a firewall prompt) is still
// exercised through the whole bind path.
type fakeListener struct {
	address string
	closed  atomic.Bool
	done    chan struct{}
	once    sync.Once
}

func newFakeListener(address string) *fakeListener {
	return &fakeListener{address: address, done: make(chan struct{})}
}

func (l *fakeListener) Accept() (net.Conn, error) {
	<-l.done
	return nil, net.ErrClosed
}

func (l *fakeListener) Close() error {
	l.closed.Store(true)
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *fakeListener) Addr() net.Addr { return fakeAddr(l.address) }

type fakeAddr string

func (a fakeAddr) Network() string { return "tcp4" }

func (a fakeAddr) String() string { return string(a) }

// fakeNet records every bind attempt and hands out fakeListener values.
type fakeNet struct {
	mu sync.Mutex
	// previousClosed records, for each attempt, whether the listener handed out
	// by the attempt before it was already closed.
	previousClosed []bool
	networks       []string
	addresses      []string
	listeners      []*fakeListener
}

func (f *fakeNet) listen(network, address string) (net.Listener, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	closed := len(f.listeners) > 0 && f.listeners[len(f.listeners)-1].closed.Load()
	f.previousClosed = append(f.previousClosed, closed)
	f.networks = append(f.networks, network)
	f.addresses = append(f.addresses, address)
	listener := newFakeListener(address)
	f.listeners = append(f.listeners, listener)
	return listener, nil
}

func (f *fakeNet) snapshot() (networks, addresses []string, previousClosed []bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.networks...), append([]string(nil), f.addresses...), append([]bool(nil), f.previousClosed...)
}

// offlineServer returns a server whose binds are recorded instead of performed.
func offlineServer(t *testing.T, provider Provider) (*Server, *fakeNet) {
	t.Helper()
	netstub := &fakeNet{}
	server := NewServer(provider)
	server.listen = netstub.listen
	server.portOwners = func(int, bool) ([]platform.PortOwner, error) { return nil, nil }
	return server, netstub
}

func TestBindWithOptionsBindsTheRequestedScope(t *testing.T) {
	server, netstub := offlineServer(t, nil)
	t.Cleanup(server.Close)
	if err := server.BindWithOptions(BindOptions{Host: "0.0.0.0", Port: 27891, External: true}, nil); err != nil {
		t.Fatalf("bind to the external scope failed: %v", err)
	}
	networks, addresses, _ := netstub.snapshot()
	if len(networks) != 1 || networks[0] != "tcp4" {
		t.Fatalf("listen networks = %v, want one tcp4 listener", networks)
	}
	if len(addresses) != 1 || addresses[0] != "0.0.0.0:27891" {
		t.Fatalf("listen addresses = %v, want [0.0.0.0:27891]", addresses)
	}
	if !server.Listening() || server.Address() != "0.0.0.0:27891" || server.Port() != 27891 || !server.External() {
		t.Fatalf("binding reported listening=%v address=%q port=%d external=%v",
			server.Listening(), server.Address(), server.Port(), server.External())
	}
}

// TestBindKeepsTheLoopbackScope pins the wrapper every existing caller uses:
// Bind must stay a loopback bind with the strict host check.
func TestBindKeepsTheLoopbackScope(t *testing.T) {
	server, netstub := offlineServer(t, nil)
	t.Cleanup(server.Close)
	if err := server.Bind(7891, nil); err != nil {
		t.Fatalf("loopback bind failed: %v", err)
	}
	_, addresses, _ := netstub.snapshot()
	if len(addresses) != 1 || addresses[0] != Endpoint(7891) {
		t.Fatalf("listen addresses = %v, want [%s]", addresses, Endpoint(7891))
	}
	if server.External() || server.Address() != Endpoint(7891) {
		t.Fatalf("loopback bind reported address=%q external=%v", server.Address(), server.External())
	}
}

// TestBindWithOptionsClosesTheOldListenerFirst covers the scope move that must
// not report itself: closing before listening is what lets the same port go from
// 127.0.0.1 to 0.0.0.0 without a self-conflict.
func TestBindWithOptionsClosesTheOldListenerFirst(t *testing.T) {
	server, netstub := offlineServer(t, nil)
	t.Cleanup(server.Close)
	if err := server.Bind(27891, nil); err != nil {
		t.Fatalf("loopback bind failed: %v", err)
	}
	if err := server.BindWithOptions(BindOptions{Host: "0.0.0.0", Port: 27891, External: true}, nil); err != nil {
		t.Fatalf("external rebind on the same port failed: %v", err)
	}
	_, addresses, previousClosed := netstub.snapshot()
	if len(addresses) != 2 || addresses[0] != Endpoint(27891) || addresses[1] != "0.0.0.0:27891" {
		t.Fatalf("listen addresses = %v, want loopback then wildcard on the same port", addresses)
	}
	if !previousClosed[1] {
		t.Fatal("the loopback listener was still open when the wildcard bind started")
	}
	if !netstub.listeners[0].closed.Load() {
		t.Fatal("the loopback listener survived the rebind")
	}
}

func TestBindWithOptionsRejectsAnUnusableExternalHost(t *testing.T) {
	server, netstub := offlineServer(t, nil)
	t.Cleanup(server.Close)
	for _, host := range []string{
		"", " ", "bad host", "example.com", "example.com/path",
		"10.66.66.4:9999", "[::1]", "198.18.0.1", "255.255.255.255", "129.0.0.1\r\nX",
	} {
		err := server.BindWithOptions(BindOptions{Host: host, Port: 27891, External: true}, nil)
		if !errors.Is(err, ErrInvalidHost) {
			t.Fatalf("BindWithOptions(%q, external) = %v, want ErrInvalidHost", host, err)
		}
	}
	if _, addresses, _ := netstub.snapshot(); len(addresses) != 0 {
		t.Fatalf("a rejected host still opened %v", addresses)
	}
	if err := server.BindWithOptions(BindOptions{Host: "", Port: 27891}, nil); err != nil {
		t.Fatalf("empty host without external scope should fall back to loopback: %v", err)
	}
	_, addresses, _ := netstub.snapshot()
	if len(addresses) != 1 || addresses[0] != Endpoint(27891) {
		t.Fatalf("listen addresses = %v, want the loopback address", addresses)
	}
}

func TestBindWithOptionsRefusesAfterShutdown(t *testing.T) {
	server, netstub := offlineServer(t, nil)
	server.Shutdown()
	err := server.BindWithOptions(BindOptions{Host: "0.0.0.0", Port: 27891, External: true}, nil)
	if !errors.Is(err, ErrServerClosed) {
		t.Fatalf("BindWithOptions after Shutdown = %v, want ErrServerClosed", err)
	}
	if _, addresses, _ := netstub.snapshot(); len(addresses) != 0 {
		t.Fatalf("a closed server still opened %v", addresses)
	}
	if server.Listening() {
		t.Fatal("BindWithOptions after Shutdown installed a listener")
	}
}

func TestLoopbackHostPolicyAcceptsOnlyTheBoundAddress(t *testing.T) {
	policy := loopbackHostPolicy(Endpoint(27891))
	if !policy(Endpoint(27891)) {
		t.Fatal("loopback policy rejected the address it published")
	}
	for _, host := range []string{"", "localhost:27891", "0.0.0.0:27891", "10.66.66.4:27891", "127.0.0.1:7891", "127.0.0.1"} {
		if policy(host) {
			t.Fatalf("loopback policy accepted %q", host)
		}
	}
}

func TestExternalHostPolicyAcceptsProxyAndLANShapes(t *testing.T) {
	policy := externalHostPolicy()
	for _, host := range []string{
		"10.66.66.4:27891",
		"10.66.66.4",
		"192.168.1.20:27891",
		"0.0.0.0:27891",
		"127.0.0.1:27891",
		"gateway.example.com",
		"gateway.example.com:27891",
		"gateway.example.com.",
		"relayloom.lan",
		"localhost:27891",
		"xn--fiqs8s.example",
		"[::1]:27891",
		"[::1]",
		"[2001:db8::1]:27891",
		"2001:db8::1",
	} {
		if !policy(host) {
			t.Fatalf("external policy rejected %q", host)
		}
	}
	for _, host := range []string{
		"",
		" ",
		" 10.66.66.4:27891",
		"10.66.66.4:27891 ",
		"10.66.66.4\r\nX-Injected: 1",
		"exa\tmple.com",
		"example.com/path",
		"example.com\\path",
		"http://example.com",
		"example.com?x=1",
		":27891",
		"example.com:",
		"example.com:port",
		"example.com:70000",
		"999.999.999.999",
		"1.2.3.4.5",
		"exa_mple.com",
		"-example.com",
		"example-.com",
		"exa mple.com",
		"[::1",
		"[]",
		"example.com:27891:27891",
	} {
		if policy(host) {
			t.Fatalf("external policy accepted %q", host)
		}
	}
}

// TestExternalBindingAcceptsAProxyHostHeader drives the external policy through
// the real handler on a loopback socket: the Host header a reverse proxy or a
// LAN client sends is served, and a forged one is not.
func TestExternalBindingAcceptsAProxyHostHeader(t *testing.T) {
	secret := make([]byte, 32)
	secret[0] = 5
	// The payload is rebuilt per request: the handler clears what it wrote, so a
	// shared slice would be zeroed after the first response.
	provider := func(_ context.Context, token []byte) ([]byte, string, string) {
		if len(token) != len(secret) || token[0] != secret[0] {
			return nil, "", ""
		}
		return []byte("lan"), "application/octet-stream", ""
	}
	server := NewServer(provider)
	port := freePort(t)
	// The socket stays on loopback so the test never binds an external
	// interface; only the installed HostPolicy is the external one.
	if err := server.BindWithOptions(BindOptions{Host: "127.0.0.1", Port: port, External: true}, nil); err != nil {
		t.Fatalf("external binding failed: %v", err)
	}
	t.Cleanup(server.Close)
	for _, host := range []string{"10.66.66.4:" + strconv.Itoa(port), "gateway.example.com"} {
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, URL(port, secret), nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Host = host
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatalf("request with Host %q failed: %v", host, err)
		}
		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != http.StatusOK || string(body) != "lan" {
			t.Fatalf("Host %q returned %d %q, want 200", host, response.StatusCode, body)
		}
	}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, URL(port, secret), nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Host = "example.com/path"
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("forged Host request failed: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("forged Host returned %d, want 404", response.StatusCode)
	}
}

// fetchStatus performs one request and reports the parts the scope tests assert
// on, without touching testing.T so it may run on a goroutine.
func fetchStatus(ctx context.Context, method, url string) (status int, retryAfter string, body []byte, err error) {
	request, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return 0, "", nil, err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return 0, "", nil, err
	}
	defer response.Body.Close()
	content, err := io.ReadAll(response.Body)
	if err != nil {
		return 0, "", nil, err
	}
	return response.StatusCode, response.Header.Get("Retry-After"), content, nil
}

// TestDrainWaitsForInFlightRequests is the reason Drain exists: an endpoint that
// moves between scopes must finish the download already being read.
func TestDrainWaitsForInFlightRequests(t *testing.T) {
	secret := make([]byte, 32)
	secret[0] = 6
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseAll)
	provider := func(context.Context, []byte) ([]byte, string, string) {
		close(entered)
		<-release
		return []byte("finished"), "text/plain", ""
	}
	server, port := newBoundServer(t, provider)
	type response struct {
		status int
		body   string
		err    error
	}
	responses := make(chan response, 1)
	go func() {
		status, _, body, err := fetchStatus(t.Context(), http.MethodGet, URL(port, secret))
		responses <- response{status: status, body: string(body), err: err}
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the request never reached the provider")
	}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		server.Drain(t.Context())
	}()
	select {
	case <-drained:
		t.Fatal("Drain returned before the in-flight request finished")
	case <-time.After(200 * time.Millisecond):
	}
	releaseAll()
	select {
	case got := <-responses:
		if got.err != nil {
			t.Fatalf("in-flight request failed: %v", got.err)
		}
		if got.status != http.StatusOK || got.body != "finished" {
			t.Fatalf("in-flight request returned %d %q, want 200 finished", got.status, got.body)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the in-flight request did not finish after Drain")
	}
	select {
	case <-drained:
	case <-time.After(10 * time.Second):
		t.Fatal("Drain did not return after the request finished")
	}
	if server.Listening() {
		t.Fatal("Drain left the listener active")
	}
	// Drain detaches the binding without latching the server closed, so the next
	// scope can bind the same port.
	if err := server.Bind(port, nil); err != nil {
		t.Fatalf("bind after Drain failed: %v", err)
	}
}

// TestDrainGivesUpWhenTheContextExpires keeps a slow client from holding the
// scope move forever.
func TestDrainGivesUpWhenTheContextExpires(t *testing.T) {
	secret := make([]byte, 32)
	secret[0] = 7
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseAll)
	entered := make(chan struct{})
	provider := func(context.Context, []byte) ([]byte, string, string) {
		select {
		case <-entered:
		default:
			close(entered)
		}
		<-release
		return []byte("late"), "text/plain", ""
	}
	server, port := newBoundServer(t, provider)
	go func() { _, _, _, _ = fetchStatus(t.Context(), http.MethodGet, URL(port, secret)) }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the request never reached the provider")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	server.Drain(ctx)
	if server.Listening() {
		t.Fatal("Drain left the listener active")
	}
	// The expired drain must still leave the server bindable.
	if err := server.Bind(freePort(t), nil); err != nil {
		t.Fatalf("bind after an expired Drain failed: %v", err)
	}
}

// TestServeRejectsRequestsBeyondTheConcurrencyLimit pins the overflow answer: a
// burst beyond the limit is told to retry instead of queueing behind file reads.
func TestServeRejectsRequestsBeyondTheConcurrencyLimit(t *testing.T) {
	const excess = 8
	secret := make([]byte, 32)
	secret[0] = 8
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseAll)
	entered := make(chan struct{}, maxConcurrentRequests)
	var providerCalls atomic.Int64
	provider := func(context.Context, []byte) ([]byte, string, string) {
		providerCalls.Add(1)
		entered <- struct{}{}
		<-release
		return []byte("x"), "text/plain", ""
	}
	server, port := newBoundServer(t, provider)
	if server.Address() != Endpoint(port) {
		t.Fatalf("test server bound %q, want %q", server.Address(), Endpoint(port))
	}
	link := URL(port, secret)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	type result struct {
		status     int
		retryAfter string
		err        error
	}
	results := make(chan result, maxConcurrentRequests+excess)
	var wg sync.WaitGroup
	for range maxConcurrentRequests + excess {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, retryAfter, _, err := fetchStatus(ctx, http.MethodGet, link)
			results <- result{status: status, retryAfter: retryAfter, err: err}
		}()
	}
	rejected := 0
	for rejected < excess {
		select {
		case got := <-results:
			if got.err != nil {
				releaseAll()
				t.Fatalf("request failed: %v", got.err)
			}
			if got.status != http.StatusServiceUnavailable || got.retryAfter != "1" {
				releaseAll()
				t.Fatalf("overflow request returned %d with Retry-After %q, want 503 with Retry-After 1", got.status, got.retryAfter)
			}
			rejected++
		case <-ctx.Done():
			releaseAll()
			t.Fatal("the overflow requests never arrived")
		}
	}
	releaseAll()
	wg.Wait()
	close(results)
	served := 0
	for got := range results {
		if got.err != nil {
			t.Fatalf("request failed: %v", got.err)
		}
		if got.status == http.StatusOK {
			served++
		}
	}
	if served != maxConcurrentRequests {
		t.Fatalf("%d requests were served, want exactly %d", served, maxConcurrentRequests)
	}
	if calls := providerCalls.Load(); calls != int64(maxConcurrentRequests) {
		t.Fatalf("provider ran %d times, want %d", calls, maxConcurrentRequests)
	}
}

func TestPathMatchesTheRouteAServerServes(t *testing.T) {
	secret := make([]byte, 32)
	secret[0] = 12
	if got, want := Path(secret), "/s/"+base64.RawURLEncoding.EncodeToString(secret); got != want {
		t.Fatalf("Path = %q, want %q", got, want)
	}
	if got, want := URL(27891, secret), "http://"+Endpoint(27891)+Path(secret); got != want {
		t.Fatalf("URL = %q, want %q", got, want)
	}
}

func TestBindWithOptionsSingleNICZeroDowntimeSwapAndLoopbackReuse(t *testing.T) {
	server, netstub := offlineServer(t, nil)
	t.Cleanup(server.Close)
	if err := server.BindWithOptions(BindOptions{Host: "10.66.66.4", Port: 27891, External: true}, nil); err != nil {
		t.Fatalf("single-NIC bind failed: %v", err)
	}
	_, addresses, _ := netstub.snapshot()
	if len(addresses) != 2 || addresses[0] != "10.66.66.4:27891" || addresses[1] != "127.0.0.1:27891" {
		t.Fatalf("listen addresses = %v, want [10.66.66.4:27891 127.0.0.1:27891]", addresses)
	}
	if !server.Listening() || server.Address() != "10.66.66.4:27891" || !server.External() {
		t.Fatalf("binding reported listening=%v address=%q external=%v",
			server.Listening(), server.Address(), server.External())
	}

	// Switching to another NIC on the same port binds NIC B BEFORE closing NIC A
	// and keeps the companion 127.0.0.1 listener alive without interruption.
	if err := server.BindWithOptions(BindOptions{Host: "192.168.1.10", Port: 27891, External: true}, nil); err != nil {
		t.Fatalf("second single-NIC bind failed: %v", err)
	}
	if !netstub.listeners[0].closed.Load() {
		t.Fatal("previous external listener was not closed after swap")
	}
	if netstub.listeners[1].closed.Load() {
		t.Fatal("companion loopback listener was needlessly torn down during NIC swap")
	}
	_, addresses, _ = netstub.snapshot()
	if len(addresses) != 3 || addresses[2] != "192.168.1.10:27891" {
		t.Fatalf("listen addresses = %v, want only new external listener opened", addresses)
	}
}

func TestBindWithOptionsSingleNICSwapFailurePreservesWorkingNIC(t *testing.T) {
	server := NewServer(nil)
	t.Cleanup(server.Close)
	listeners := map[string]*fakeListener{}
	server.listen = func(_, address string) (net.Listener, error) {
		if address == "100.64.0.2:27891" {
			return nil, ErrPortDenied
		}
		l := newFakeListener(address)
		listeners[address] = l
		return l, nil
	}
	server.portOwners = func(int, bool) ([]platform.PortOwner, error) { return nil, nil }

	if err := server.BindWithOptions(BindOptions{Host: "192.168.1.10", Port: 27891, External: true}, nil); err != nil {
		t.Fatalf("initial bind failed: %v", err)
	}
	if err := server.BindWithOptions(BindOptions{Host: "100.64.0.2", Port: 27891, External: true}, nil); !errors.Is(err, ErrPortDenied) {
		t.Fatalf("failed swap error = %v, want ErrPortDenied", err)
	}
	if listeners["192.168.1.10:27891"].closed.Load() || listeners["127.0.0.1:27891"].closed.Load() {
		t.Fatal("failed NIC swap tore down the working NIC or loopback companion")
	}
	if !server.Listening() || server.Address() != "192.168.1.10:27891" || !server.External() {
		t.Fatalf("server state drifted after failed swap: listening=%v addr=%q ext=%v",
			server.Listening(), server.Address(), server.External())
	}
}

type failingAcceptListener struct {
	fakeListener
	fail chan error
}

func (l *failingAcceptListener) Accept() (net.Conn, error) {
	select {
	case err := <-l.fail:
		return nil, err
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func TestExternalStopKeepsCompanionLoopbackAlive(t *testing.T) {
	server := NewServer(nil)
	t.Cleanup(server.Close)
	ext := &failingAcceptListener{fakeListener: *newFakeListener("10.66.66.4:27891"), fail: make(chan error, 1)}
	lb := newFakeListener("127.0.0.1:27891")
	server.listen = func(_, address string) (net.Listener, error) {
		if address == "10.66.66.4:27891" {
			return ext, nil
		}
		return lb, nil
	}
	server.portOwners = func(int, bool) ([]platform.PortOwner, error) { return nil, nil }

	stopped := make(chan StopKind, 1)
	if err := server.BindWithOptionsStop(BindOptions{Host: "10.66.66.4", Port: 27891, External: true}, func(kind StopKind) {
		stopped <- kind
	}); err != nil {
		t.Fatalf("bind failed: %v", err)
	}
	ext.fail <- errors.New("adapter disconnected")

	select {
	case kind := <-stopped:
		if kind != StopExternal {
			t.Fatalf("stop kind = %q, want %q", kind, StopExternal)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for external stop callback")
	}
	if lb.closed.Load() {
		t.Fatal("companion loopback listener was closed when external adapter stopped")
	}
	if !server.Listening() || server.External() || server.Address() != Endpoint(27891) {
		t.Fatalf("after external drop: listening=%v external=%v address=%q",
			server.Listening(), server.External(), server.Address())
	}
}

func TestSingleNICConflictUsesHostScopedPortOwners(t *testing.T) {
	server := NewServer(nil)
	t.Cleanup(server.Close)
	server.listen = func(_, _ string) (net.Listener, error) {
		return nil, ErrPortConflict
	}
	var queriedHosts []string
	server.portOwnersForHost = func(port int, host string) ([]platform.PortOwner, error) {
		queriedHosts = append(queriedHosts, host)
		return []platform.PortOwner{{PID: 4242, Executable: "other.exe"}}, nil
	}

	err := server.BindWithOptions(BindOptions{Host: "10.66.66.4", Port: 27891, External: true}, nil)
	var conflict *ConflictError
	if !errors.As(err, &conflict) || conflict.Owner != "other.exe (PID 4242)" {
		t.Fatalf("err = %v, want ConflictError naming other.exe", err)
	}
	if len(queriedHosts) == 0 || queriedHosts[0] != "10.66.66.4" {
		t.Fatalf("queriedHosts = %v, want 10.66.66.4", queriedHosts)
	}
}

func TestBindWithOptionsSingleNICRollsBackExternalWhenLoopbackCompanionFails(t *testing.T) {
	server := NewServer(nil)
	t.Cleanup(server.Close)
	var externalListener *fakeListener
	server.listen = func(_, address string) (net.Listener, error) {
		if address == "10.66.66.4:27891" {
			externalListener = newFakeListener(address)
			return externalListener, nil
		}
		return nil, ErrPortDenied
	}
	server.portOwners = func(int, bool) ([]platform.PortOwner, error) { return nil, nil }
	err := server.BindWithOptions(BindOptions{Host: "10.66.66.4", Port: 27891, External: true}, nil)
	if err == nil {
		t.Fatal("expected error when companion loopback bind fails")
	}
	if externalListener == nil || !externalListener.closed.Load() {
		t.Fatal("external listener was leaked when companion loopback bind failed")
	}
	if server.Listening() {
		t.Fatal("server reported listening after failed dual bind")
	}
}

func TestDualSlotServesBothEndpointsWithDistinctHostPoliciesAndDrains(t *testing.T) {
	secret := make([]byte, 32)
	secret[0] = 9
	provider := func(_ context.Context, token []byte) ([]byte, string, string) {
		if len(token) != len(secret) || token[0] != secret[0] {
			return nil, "", ""
		}
		return []byte("ok"), "application/octet-stream", ""
	}
	server := NewServer(provider)
	t.Cleanup(server.Close)

	// Map both single-NIC and loopback slots onto real ephemeral loopback sockets
	// so real HTTP requests exercise both Host policies and Drain() end-to-end.
	var extRealAddr, lbRealAddr string
	server.listen = func(network, address string) (net.Listener, error) {
		l, err := net.Listen(network, "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		if address == "10.66.66.4:27891" {
			extRealAddr = l.Addr().String()
		} else {
			lbRealAddr = l.Addr().String()
		}
		return l, nil
	}
	server.portOwners = func(int, bool) ([]platform.PortOwner, error) { return nil, nil }

	if err := server.BindWithOptions(BindOptions{Host: "10.66.66.4", Port: 27891, External: true}, nil); err != nil {
		t.Fatalf("dual bind failed: %v", err)
	}

	// External slot accepts LAN/proxy Host headers.
	reqExt, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+extRealAddr+Path(secret), nil)
	if err != nil {
		t.Fatal(err)
	}
	reqExt.Host = "10.66.66.4:27891"
	respExt, err := http.DefaultClient.Do(reqExt)
	if err != nil {
		t.Fatalf("external slot request failed: %v", err)
	}
	respExt.Body.Close()
	if respExt.StatusCode != http.StatusOK {
		t.Fatalf("external slot status = %d, want 200", respExt.StatusCode)
	}

	// Companion loopback slot enforces strict 127.0.0.1:27891 Host policy.
	reqLBGood, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+lbRealAddr+Path(secret), nil)
	reqLBGood.Host = "127.0.0.1:27891"
	respLBGood, err := http.DefaultClient.Do(reqLBGood)
	if err != nil {
		t.Fatalf("loopback slot valid request failed: %v", err)
	}
	respLBGood.Body.Close()
	if respLBGood.StatusCode != http.StatusOK {
		t.Fatalf("loopback slot valid status = %d, want 200", respLBGood.StatusCode)
	}

	reqLBBad, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+lbRealAddr+Path(secret), nil)
	reqLBBad.Host = "10.66.66.4:27891"
	respLBBad, err := http.DefaultClient.Do(reqLBBad)
	if err != nil {
		t.Fatalf("loopback slot rejected request failed: %v", err)
	}
	respLBBad.Body.Close()
	if respLBBad.StatusCode != http.StatusNotFound {
		t.Fatalf("loopback slot with external Host returned %d, want 404", respLBBad.StatusCode)
	}

	drainCtx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	server.Drain(drainCtx)
	if server.Listening() {
		t.Fatal("server still reported listening after Drain")
	}
}
