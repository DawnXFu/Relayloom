package sourceinput

import (
	"compress/gzip"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestConditionalRequestsRequireMatchingRequestContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"fixture"`)
		w.Header().Set("Subscription-Userinfo", "upload=10; download=20; total=100; expire=1893456000")
		if r.Header.Get("If-None-Match") == `"fixture"` || r.URL.Path == "/unexpected304" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		fmt.Fprint(w, ssURI)
	}))
	defer server.Close()
	key := make([]byte, 32)
	fetcher := NewFetcher()
	profile := RequestProfile{URL: server.URL + "/access?token=synthetic", Authorization: "Bearer fixture"}
	first := fetcher.Fetch(t.Context(), key, profile, Validators{})
	if !first.Input.Usable || !first.Validators.HasSnapshot || first.Metadata.Expires == nil ||
		first.Metadata.Download == nil || *first.Metadata.Download != 20 || strings.Contains(first.Validators.Identity, "synthetic") {
		t.Fatal("initial snapshot did not preserve expected metadata")
	}
	unchanged := fetcher.Fetch(t.Context(), key, profile, first.Validators)
	if !unchanged.Unchanged {
		t.Fatalf("validator rejected: %s", unchanged.Code)
	}
	profile.UserAgent = "Different Agent"
	changed := fetcher.Fetch(t.Context(), key, profile, first.Validators)
	if !changed.Input.Usable || changed.Unchanged || changed.Validators.Identity == first.Validators.Identity {
		t.Fatal("validator leaked across request identities")
	}
	profile.URL = server.URL + "/unexpected304"
	if got := fetcher.Fetch(t.Context(), key, profile, first.Validators); got.Code != "SOURCE_NOT_MODIFIED_WITHOUT_CACHE" {
		t.Fatalf("304 without correct cache: %s", got.Code)
	}
}

func TestFetchBoundsRedirectsAndResponse(t *testing.T) {
	var redirected atomic.Int64
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Add(1)
		fmt.Fprint(w, ssURI)
	}))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, other.URL, http.StatusFound)
		case "/inside":
			http.Redirect(w, r, "/body", http.StatusFound)
		case "/body":
			w.Header().Set("ETag", `"fixture"`)
			fmt.Fprint(w, ssURI)
		case "/auth":
			w.WriteHeader(http.StatusForbidden)
		case "/html":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html>Error</html>")
		case "/zipped":
			w.Header().Set("Content-Encoding", "gzip")
			zipped := gzip.NewWriter(w)
			for range MaxInputBytes/1024 + 1 {
				fmt.Fprint(zipped, strings.Repeat("x", 1024))
			}
			zipped.Close()
		}
	}))
	defer server.Close()
	fetcher := NewFetcher()
	key := make([]byte, 32)
	for _, test := range []struct{ path, code string }{
		{"/redirect", "SOURCE_NETWORK_FAILED"}, {"/html", "NON_SUBSCRIPTION_PAGE"},
		{"/auth", "SOURCE_AUTH_FAILED"}, {"/zipped", "INPUT_LIMIT"},
	} {
		result := fetcher.Fetch(t.Context(), key, RequestProfile{URL: server.URL + test.path}, Validators{})
		if result.Code != test.code || result.Validators.HasSnapshot {
			t.Fatalf("%s: %s", test.path, result.Code)
		}
	}
	if redirected.Load() != 0 {
		t.Fatal("fetch followed an unauthorized redirect")
	}
	if fetched := fetcher.Fetch(t.Context(), key, RequestProfile{URL: server.URL + "/inside"}, Validators{}); !fetched.Input.Usable {
		t.Fatalf("safe redirect did not work: %s", fetched.Code)
	}
}

func TestHTMLLabelDoesNotRejectUsableSubscriptionContent(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte(ssURI))
	var userAgent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userAgent = r.Header.Get("User-Agent")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, encoded)
	}))
	defer server.Close()
	result := NewFetcher().Fetch(t.Context(), make([]byte, 32), RequestProfile{URL: server.URL}, Validators{})
	if !result.Input.Usable || result.Code != "" {
		t.Fatalf("usable base64 body under text/html was rejected: %s", result.Code)
	}
	if userAgent != "clash-verge/v2.2.3" {
		t.Fatalf("unexpected default user agent: %q", userAgent)
	}
}
