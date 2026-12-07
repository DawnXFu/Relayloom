package delivery

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"testing"
)

// stubProvider serves one fixed payload for one 32-byte bearer token.
type stubProvider struct {
	token    []byte
	content  []byte
	media    string
	filename string
}

func (p *stubProvider) provide(_ context.Context, token []byte) ([]byte, string, string) {
	if len(token) != len(p.token) || string(token) != string(p.token) {
		return nil, "", ""
	}
	return p.content, p.media, p.filename
}

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp4", Endpoint(0))
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

func newBoundServer(t *testing.T, provider Provider) (*Server, int) {
	t.Helper()
	server := NewServer(provider)
	port := freePort(t)
	if err := server.Bind(port, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	return server, port
}

func call(t *testing.T, ctx context.Context, method, url string) (int, http.Header, []byte) {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, response.Header, body
}

func TestServerServesProviderContentAndHeadsIt(t *testing.T) {
	ctx := t.Context()
	secret := make([]byte, 32)
	secret[0] = 7
	server, port := newBoundServer(t, (&stubProvider{token: secret, content: []byte("c3ludGhldGlj"), media: "text/plain; charset=utf-8", filename: "我的配置.yaml"}).provide)
	if !server.Listening() || server.Port() != port {
		t.Fatal("server did not report its binding")
	}
	base := "http://" + Endpoint(port) + "/s/" + base64.RawURLEncoding.EncodeToString(secret)
	status, headers, body := call(t, ctx, http.MethodGet, base)
	wantDisposition := `attachment; filename="Relayloom.yaml"; filename*=UTF-8''%E6%88%91%E7%9A%84%E9%85%8D%E7%BD%AE.yaml`
	if status != http.StatusOK || string(body) != "c3ludGhldGlj" || headers.Get("Content-Type") != "text/plain; charset=utf-8" ||
		headers.Get("Content-Disposition") != wantDisposition ||
		headers.Get("Cache-Control") != "no-store" || headers.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("GET returned %d %v %q", status, headers, body)
	}
	status, headers, body = call(t, ctx, http.MethodHead, base)
	if status != http.StatusOK || len(body) != 0 || headers.Get("Content-Length") != "12" {
		t.Fatalf("HEAD returned %d %v %q", status, headers, body)
	}
}

func TestServerRejectsForeignHostShapesAndMethods(t *testing.T) {
	ctx := t.Context()
	secret := make([]byte, 32)
	secret[0] = 9
	_, port := newBoundServer(t, (&stubProvider{token: secret, content: []byte("x"), media: "text/plain"}).provide)
	token := base64.RawURLEncoding.EncodeToString(secret)
	base := "http://" + Endpoint(port) + "/s/" + token
	unknown := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	for _, tc := range []struct {
		name   string
		method string
		url    string
		status int
	}{
		{"foreign host", http.MethodGet, "http://localhost:" + strconv.Itoa(port) + "/s/" + token, http.StatusNotFound},
		{"foreign path", http.MethodGet, "http://" + Endpoint(port) + "/other/" + token, http.StatusNotFound},
		{"query string", http.MethodGet, base + "?x=1", http.StatusNotFound},
		{"short token", http.MethodGet, "http://" + Endpoint(port) + "/s/" + token[:40], http.StatusNotFound},
		{"unknown token", http.MethodGet, "http://" + Endpoint(port) + "/s/" + unknown, http.StatusNotFound},
		{"write method", http.MethodPost, base, http.StatusMethodNotAllowed},
		{"write method unknown token", http.MethodPost, "http://" + Endpoint(port) + "/s/" + unknown, http.StatusMethodNotAllowed},
	} {
		status, headers, _ := call(t, ctx, tc.method, tc.url)
		if status != tc.status {
			t.Fatalf("%s: status=%d want=%d", tc.name, status, tc.status)
		}
		if headers.Get("Cache-Control") != "no-store" || headers.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s: missing hardening headers", tc.name)
		}
		if status == http.StatusMethodNotAllowed && headers.Get("Allow") != "GET, HEAD" {
			t.Fatalf("%s: missing Allow header", tc.name)
		}
	}
}

func TestServerReportsPortConflict(t *testing.T) {
	blocker, err := net.Listen("tcp4", Endpoint(0))
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	port := blocker.Addr().(*net.TCPAddr).Port
	server := NewServer(nil)
	if err := server.Bind(port, nil); !errors.Is(err, ErrPortConflict) {
		t.Fatalf("expected ErrPortConflict, got %v", err)
	}
	if server.Listening() {
		t.Fatal("failed bind left a listener behind")
	}
}

func TestServerCloseIsIdempotentAndSilent(t *testing.T) {
	stopped := 0
	server := NewServer(func(context.Context, []byte) ([]byte, string, string) { return nil, "", "" })
	port := freePort(t)
	if err := server.Bind(port, func() { stopped++ }); err != nil {
		t.Fatal(err)
	}
	server.Close()
	server.Close()
	if server.Listening() || stopped != 0 {
		t.Fatalf("close left state behind: listening=%v stopped=%d", server.Listening(), stopped)
	}
}

func TestServerRebindMovesTheEndpoint(t *testing.T) {
	server := NewServer(func(context.Context, []byte) ([]byte, string, string) { return []byte("x"), "text/plain", "" })
	first := freePort(t)
	if err := server.Bind(first, nil); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	second := freePort(t)
	if err := server.Bind(second, nil); err != nil {
		t.Fatal(err)
	}
	if server.Port() != second {
		t.Fatal("rebind did not move the port")
	}
	if _, err := net.Dial("tcp4", Endpoint(first)); err == nil {
		t.Fatal("old port still accepted connections")
	}
}

func TestServerShutdownLatchesAgainstBind(t *testing.T) {
	server := NewServer(func(context.Context, []byte) ([]byte, string, string) { return []byte("x"), "text/plain", "" })
	port := freePort(t)
	if err := server.Bind(port, nil); err != nil {
		t.Fatal(err)
	}
	server.Shutdown()
	if server.Listening() {
		t.Fatal("shutdown left listener active")
	}
	if err := server.Bind(freePort(t), nil); !errors.Is(err, ErrServerClosed) {
		t.Fatalf("expected ErrServerClosed after Shutdown, got %v", err)
	}
	if server.Listening() {
		t.Fatal("Bind after Shutdown installed a listener")
	}
}

func TestURLMatchesTheRouteAServerServes(t *testing.T) {
	ctx := t.Context()
	secret := make([]byte, 32)
	secret[0] = 11
	_, port := newBoundServer(t, (&stubProvider{token: secret, content: []byte("x"), media: "text/plain"}).provide)
	link := URL(port, secret)
	if want := "http://" + Endpoint(port) + "/s/" + base64.RawURLEncoding.EncodeToString(secret); link != want {
		t.Fatalf("URL = %q, want %q", link, want)
	}
	if status, _, body := call(t, ctx, http.MethodGet, link); status != http.StatusOK || string(body) != "x" {
		t.Fatalf("URL was not servable: %d %q", status, body)
	}
}
