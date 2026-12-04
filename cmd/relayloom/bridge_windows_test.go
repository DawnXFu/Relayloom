package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestDesktopBridgeBoundary both exercises the request guard and pins the
// Wails v3.0.0 object/method ids the allow-list hardcodes. A Wails upgrade that
// renumbers them fails the "call" and "cancel" cases below instead of silently
// breaking every bound-method call at runtime.
func TestDesktopBridgeBoundary(t *testing.T) {
	const (
		valid    = `{"object":0,"method":0,"args":{}}`
		cancel   = `{"object":10,"method":0}`
		jsonMime = "application/json"
	)
	for _, test := range []struct {
		name, host, origin, window, method, path, body, contentType, chunk string
		status                                                             int
	}{
		{"named service transport", desktopHost, desktopOrigin, "1", "POST", "/wails/runtime", valid, jsonMime, "", 204},
		{"call cancellation", desktopHost, desktopOrigin, "1", "POST", "/wails/runtime", cancel, jsonMime, "", 204},
		{"unknown method id", desktopHost, desktopOrigin, "1", "POST", "/wails/runtime", `{"object":0,"method":1}`, jsonMime, "", 403},
		{"missing object id", desktopHost, desktopOrigin, "1", "POST", "/wails/runtime", `{"method":0}`, jsonMime, "", 403},
		{"malformed envelope", desktopHost, desktopOrigin, "1", "POST", "/wails/runtime", `not json`, jsonMime, "", 403},
		{"chunked header", desktopHost, desktopOrigin, "1", "POST", "/wails/runtime", valid, jsonMime, "2", 403},
		{"non JSON body", desktopHost, desktopOrigin, "1", "POST", "/wails/runtime", valid, "text/plain", "", 415},
		{"remote origin", desktopHost, "https://remote.invalid", "1", "POST", "/wails/runtime", valid, jsonMime, "", 403},
		{"missing origin", desktopHost, "", "1", "POST", "/wails/runtime", valid, jsonMime, "", 403},
		{"missing window", desktopHost, desktopOrigin, "", "POST", "/wails/runtime", valid, jsonMime, "", 403},
		{"different host", "wails.localhost.invalid", desktopOrigin, "1", "POST", "/wails/runtime", valid, jsonMime, "", 403},
		{"get runtime", desktopHost, desktopOrigin, "1", "GET", "/wails/runtime", valid, jsonMime, "", 405},
		{"native dialog operation", desktopHost, desktopOrigin, "1", "POST", "/wails/runtime", `{"object":5,"method":0}`, jsonMime, "", 403},
		{"generic browser operation", desktopHost, desktopOrigin, "1", "POST", "/wails/runtime", `{"object":9,"method":0}`, jsonMime, "", 403},
		{"stream route", desktopHost, desktopOrigin, "1", "POST", "/wails/stream", valid, jsonMime, "", 404},
		{"oversized body", desktopHost, desktopOrigin, "1", "POST", "/wails/runtime", strings.Repeat(" ", maxBridgeBody+1), jsonMime, "", 413},
		{"embedded assets", desktopHost, "", "1", "GET", "/", "", jsonMime, "", 204},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := desktopAssets(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got, err := io.ReadAll(r.Body)
				if err != nil || string(got) != test.body {
					t.Errorf("forwarded body %q: %v", got, err)
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			request := httptest.NewRequest(test.method, "http://"+test.host+test.path, strings.NewReader(test.body))
			request.Header.Set("Origin", test.origin)
			request.Header.Set("X-Wails-Window-Id", test.window)
			request.Header.Set("Content-Type", test.contentType)
			if test.chunk != "" {
				request.Header.Set("X-Wails-Chunk-Id", test.chunk)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("status %d, expected %d", response.Code, test.status)
			}
			if policy := response.Header().Get("Content-Security-Policy"); !strings.Contains(policy, "frame-ancestors 'none'") {
				t.Fatalf("unexpected content security policy %q", policy)
			}
		})
	}
}

// TestBridgeContractIds pins the numeric ids documented on the bridge
// constants. Update bridge_windows.go and this test together after verifying a
// Wails upgrade.
func TestBridgeContractIds(t *testing.T) {
	if bridgeObjectCall != 0 || bridgeObjectCancel != 10 || bridgeMethodCall != 0 {
		t.Fatalf("bridge contract drifted from Wails v3.0.0: object call %d, cancel %d, method %d",
			bridgeObjectCall, bridgeObjectCancel, bridgeMethodCall)
	}
}
