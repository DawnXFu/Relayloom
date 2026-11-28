package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDesktopBridgeBoundary(t *testing.T) {
	const valid = `{"object":0,"method":0,"args":{}}`
	for _, test := range []struct {
		name, host, origin, window, method, path, body string
		status                                         int
	}{
		{"named service transport", desktopHost, desktopOrigin, "1", "POST", "/wails/runtime", valid, 204},
		{"remote origin", desktopHost, "https://remote.invalid", "1", "POST", "/wails/runtime", valid, 403},
		{"missing origin", desktopHost, "", "1", "POST", "/wails/runtime", valid, 403},
		{"missing window", desktopHost, desktopOrigin, "", "POST", "/wails/runtime", valid, 403},
		{"different host", "wails.localhost.invalid", desktopOrigin, "1", "POST", "/wails/runtime", valid, 403},
		{"get runtime", desktopHost, desktopOrigin, "1", "GET", "/wails/runtime", valid, 405},
		{"native dialog operation", desktopHost, desktopOrigin, "1", "POST", "/wails/runtime", `{"object":5,"method":0}`, 403},
		{"generic browser operation", desktopHost, desktopOrigin, "1", "POST", "/wails/runtime", `{"object":9,"method":0}`, 403},
		{"stream route", desktopHost, desktopOrigin, "1", "POST", "/wails/stream", valid, 404},
		{"oversized body", desktopHost, desktopOrigin, "1", "POST", "/wails/runtime", strings.Repeat(" ", maxBridgeBody+1), 413},
		{"embedded assets", desktopHost, "", "1", "GET", "/", "", 204},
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
			request.Header.Set("Content-Type", "application/json")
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
