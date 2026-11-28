package spike

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

type fixtureRecord struct {
	Address string
	Token   string
	Data    string
	Enabled bool
}

func persistFixture(t *testing.T, path string, record fixtureRecord) {
	t.Helper()
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".next", data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".next", path); err != nil {
		t.Fatal(err)
	}
}

func startFixture(t *testing.T, path string) (*http.Server, <-chan error) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record fixtureRecord
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", record.Address)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{
		ReadHeaderTimeout: time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != record.Address || r.URL.RawQuery != "" || !record.Enabled ||
				subtle.ConstantTimeCompare([]byte(r.URL.EscapedPath()), []byte("/s/"+record.Token)) != 1 {
				http.NotFound(w, r)
				return
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Length", strconv.Itoa(len(record.Data)))
			if r.Method == http.MethodGet {
				_, _ = io.WriteString(w, record.Data)
			}
		}),
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return server, done
}

func TestReloadFixedAddress(t *testing.T) {
	provisional, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	record := fixtureRecord{Address: provisional.Addr().String(), Token: token(t), Data: "synthetic-artifact", Enabled: true}
	defer provisional.Close()
	path := filepath.Join(t.TempDir(), "fixture.json")
	persistFixture(t, path, record)
	if conflict, err := net.Listen("tcp4", record.Address); err == nil {
		conflict.Close()
		t.Fatal("expected fixed port conflict")
	}
	if err := provisional.Close(); err != nil {
		t.Fatal(err)
	}

	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	request := func(method, host, route string, wantStatus int, wantBody string) {
		t.Helper()
		req, err := http.NewRequest(method, "http://"+record.Address+route, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != wantStatus {
			t.Fatalf("%s got status %d want %d, read error %v", method, res.StatusCode, wantStatus, err)
		}
		if wantStatus == 200 && (string(body) != wantBody || res.ContentLength != int64(len(record.Data)) ||
			res.Header.Get("Cache-Control") != "no-store") {
			t.Fatalf("incorrect body or headers: %q %v", body, res.Header)
		}
	}

	stop := func(server *http.Server, done <-chan error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != http.ErrServerClosed {
			t.Fatal(err)
		}
	}

	old := "/s/" + record.Token
	server, done := startFixture(t, path)
	request("GET", record.Address, old, 200, record.Data)
	request("HEAD", record.Address, old, 200, "")
	request("POST", record.Address, old, 405, "")
	request("GET", "untrusted.invalid", old, 404, "")
	request("GET", record.Address, old+"?q=1", 404, "")
	request("GET", record.Address, "/api/v1/health", 404, "")
	stop(server, done)

	server, done = startFixture(t, path)
	request("GET", record.Address, old, 200, record.Data)
	stop(server, done)

	record.Enabled = false
	persistFixture(t, path, record)
	server, done = startFixture(t, path)
	request("GET", record.Address, old, 404, "")
	stop(server, done)

	record.Enabled = true
	persistFixture(t, path, record)
	server, done = startFixture(t, path)
	request("GET", record.Address, old, 200, record.Data)
	stop(server, done)

	record.Token = token(t)
	persistFixture(t, path, record)
	server, done = startFixture(t, path)
	request("GET", record.Address, old, 404, "")
	request("GET", record.Address, "/s/"+record.Token, 200, record.Data)
	stop(server, done)
	t.Log("fixed address reload, persisted disable/enable and rotation, GET/HEAD, Host and route isolation passed")
}
