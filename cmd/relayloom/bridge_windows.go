package main

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"
)

const (
	desktopHost   = "wails.localhost"
	desktopOrigin = "http://" + desktopHost
	maxBridgeBody = 1 << 20
)

// Wails bridge wire contract, pinned to github.com/wailsapp/wails/v3 v3.0.0.
//
// The frontend runtime posts a JSON envelope to /wails/runtime whose "object"
// and "method" numeric ids are internal details of Wails v3, not a documented
// contract. In v3.0.0 a bound service call uses object 0 and a call cancellation
// uses object 10, both with method 0. Native dialogs and every other runtime
// operation are forbidden because this app opens dialogs only from its own
// services. If a Wails upgrade renumbers these ids this allow-list would start
// rejecting every legitimate call, so TestDesktopBridgeBoundary pins each value
// and the comment must be bumped together with a verified upgrade.
const (
	bridgeObjectCall   = 0
	bridgeObjectCancel = 10
	bridgeMethodCall   = 0
)

func desktopAssets(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		if r.Host != desktopHost || r.Header.Get("X-Wails-Window-Id") == "" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/wails/") || r.URL.Path == "/wails/runtime.js" {
			next.ServeHTTP(w, r)
			return
		}
		if r.URL.Path != "/wails/runtime" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("Origin") != desktopOrigin || r.Header.Get("X-Wails-Chunk-Id") != "" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || contentType != "application/json" {
			http.Error(w, "JSON body required", http.StatusUnsupportedMediaType)
			return
		}
		originalBody := r.Body
		defer originalBody.Close()
		body, err := io.ReadAll(http.MaxBytesReader(w, originalBody, maxBridgeBody))
		if err != nil {
			http.Error(w, "invalid request body", http.StatusRequestEntityTooLarge)
			return
		}
		var envelope struct {
			Object *int `json:"object"`
			Method *int `json:"method"`
		}
		if json.Unmarshal(body, &envelope) != nil || envelope.Object == nil || envelope.Method == nil ||
			(*envelope.Object != bridgeObjectCall && *envelope.Object != bridgeObjectCancel) ||
			*envelope.Method != bridgeMethodCall {
			http.Error(w, "operation unavailable", http.StatusForbidden)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		next.ServeHTTP(w, r)
	})
}
