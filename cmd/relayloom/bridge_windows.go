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
		// Wails v3.0.0 object IDs 0 and 10 represent a bound service call
		// and its cancellation. Native dialogs are opened only by our services.
		if json.Unmarshal(body, &envelope) != nil || envelope.Object == nil || envelope.Method == nil ||
			(*envelope.Object != 0 && *envelope.Object != 10) || *envelope.Method != 0 {
			http.Error(w, "operation unavailable", http.StatusForbidden)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		next.ServeHTTP(w, r)
	})
}
