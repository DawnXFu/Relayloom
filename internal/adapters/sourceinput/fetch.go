package sourceinput

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"relayloom/internal/domain/source"
)

type RequestProfile struct {
	URL           string
	UserAgent     string
	Accept        string
	Authorization string
}

type Validators struct {
	Identity     string
	ETag         string
	LastModified string
	HasSnapshot  bool
}

type ServiceMetadata struct {
	Upload   *uint64
	Download *uint64
	Total    *uint64
	Expires  *time.Time
}

type FetchResult struct {
	Input      source.Input
	Validators Validators
	Metadata   ServiceMetadata
	Unchanged  bool
	Code       string
}

type Fetcher struct {
	client *http.Client
}

func NewFetcher() *Fetcher {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DisableCompression = true
	transport.MaxResponseHeaderBytes = 64 << 10
	return &Fetcher{client: &http.Client{
		Transport: transport,
		Timeout:   20 * time.Second,
		CheckRedirect: func(next *http.Request, previous []*http.Request) error {
			if len(previous) >= 4 || next.URL.User != nil || !sameOrigin(next.URL, previous[0].URL) {
				return errors.New("subscription redirect is outside the approved origin")
			}
			return nil
		},
	}}
}

func (f *Fetcher) Fetch(ctx context.Context, key []byte, profile RequestProfile, cache Validators) FetchResult {
	result, contentType := f.fetchRaw(ctx, key, profile, cache)
	if result.Code != "" || result.Unchanged {
		return result
	}
	// Trust the body over the header: some providers mislabel Base64 or YAML
	// subscriptions as text/html.
	result.Input = Parse(result.Input.Raw)
	result.Code = result.Input.Code
	if !result.Input.Usable {
		result.Validators = Validators{}
		if contentType == "text/html" || contentType == "application/xhtml+xml" {
			result.Code = "NON_SUBSCRIPTION_PAGE"
		}
	}
	return result
}

// FetchRaw uses the subscription transport without assuming the document is a
// node list. A complete configuration is validated by its own parser.
func (f *Fetcher) FetchRaw(ctx context.Context, key []byte, profile RequestProfile) ([]byte, string) {
	result, _ := f.fetchRaw(ctx, key, profile, Validators{})
	return result.Input.Raw, result.Code
}

func (f *Fetcher) fetchRaw(ctx context.Context, key []byte, profile RequestProfile, cache Validators) (FetchResult, string) {
	req, identity := sourceRequest(ctx, key, profile)
	if req == nil {
		return FetchResult{Code: "INVALID_REQUEST_PROFILE"}, ""
	}
	if cache.HasSnapshot && cache.Identity == identity {
		if validHeader(cache.ETag, 1024) {
			req.Header.Set("If-None-Match", cache.ETag)
		}
		if value := validLastModified(cache.LastModified); value != "" {
			req.Header.Set("If-Modified-Since", value)
		}
	}
	response, err := f.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return FetchResult{Code: "SOURCE_REQUEST_CANCELLED"}, ""
		}
		return FetchResult{Code: "SOURCE_NETWORK_FAILED"}, ""
	}
	defer response.Body.Close()
	metadata := readMetadata(response.Header.Get("Subscription-Userinfo"))
	switch response.StatusCode {
	case http.StatusNotModified:
		if req.Header.Get("If-None-Match") == "" && req.Header.Get("If-Modified-Since") == "" {
			return FetchResult{Code: "SOURCE_NOT_MODIFIED_WITHOUT_CACHE"}, ""
		}
		return FetchResult{Unchanged: true, Validators: cache, Metadata: metadata}, ""
	case http.StatusUnauthorized, http.StatusForbidden:
		return FetchResult{Code: "SOURCE_AUTH_FAILED", Metadata: metadata}, ""
	case http.StatusGone:
		return FetchResult{Code: "SOURCE_GONE", Metadata: metadata}, ""
	case http.StatusOK:
	default:
		return FetchResult{Code: "SOURCE_HTTP_FAILED", Metadata: metadata}, ""
	}
	body, code := readSourceBody(response)
	if code != "" {
		return FetchResult{Input: source.Input{Raw: body}, Code: code, Metadata: metadata}, ""
	}
	contentType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	validators := Validators{Identity: identity, HasSnapshot: true}
	if value := response.Header.Get("ETag"); validHeader(value, 1024) {
		validators.ETag = value
	}
	validators.LastModified = validLastModified(response.Header.Get("Last-Modified"))
	return FetchResult{Input: source.Input{Raw: body}, Metadata: metadata, Validators: validators}, contentType
}

func sourceRequest(ctx context.Context, key []byte, profile RequestProfile) (*http.Request, string) {
	if len(key) < 32 || len(profile.URL) > 8192 {
		return nil, ""
	}
	u, err := url.Parse(profile.URL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Fragment != "" || u.Opaque != "" || canonicalHost(u.Hostname()) == "" {
		return nil, ""
	}
	host, port := canonicalHost(u.Hostname()), u.Port()
	if port != "" {
		number, err := strconv.ParseUint(port, 10, 16)
		if err != nil || number == 0 {
			return nil, ""
		}
		port = strconv.FormatUint(number, 10)
	}
	if port == "" || port == defaultPort(u.Scheme) {
		u.Host = host
		if strings.Contains(host, ":") {
			u.Host = "[" + host + "]"
		}
	} else {
		u.Host = net.JoinHostPort(host, port)
	}
	if u.Path == "" {
		u.Path = "/"
	}
	auth := u.User
	u.User = nil
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, ""
	}
	if profile.UserAgent == "" {
		profile.UserAgent = "clash-verge/v2.2.3"
	}
	if profile.Accept == "" {
		profile.Accept = "*/*"
	}
	if !validHeader(profile.UserAgent, 1024) || !validHeader(profile.Accept, 1024) ||
		(profile.Authorization != "" && (!validHeader(profile.Authorization, 4096) || auth != nil)) {
		return nil, ""
	}
	if auth != nil {
		password, _ := auth.Password()
		request.SetBasicAuth(auth.Username(), password)
		profile.Authorization = request.Header.Get("Authorization")
	} else if profile.Authorization != "" {
		request.Header.Set("Authorization", profile.Authorization)
	}
	request.Header.Set("User-Agent", profile.UserAgent)
	request.Header.Set("Accept", profile.Accept)
	request.Header.Set("Accept-Encoding", "gzip")
	profile.URL = u.String()
	encoded, err := json.Marshal(profile)
	if err != nil {
		return nil, ""
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("relayloom:source-request:v1\x00"))
	mac.Write(encoded)
	return request, hex.EncodeToString(mac.Sum(nil))
}

func ValidRequestProfile(profile RequestProfile) bool {
	var key [32]byte
	request, _ := sourceRequest(context.Background(), key[:], profile)
	return request != nil
}

func sameOrigin(left, right *url.URL) bool {
	port := func(value *url.URL) string {
		if value.Port() != "" {
			return value.Port()
		}
		return defaultPort(value.Scheme)
	}
	return left.Scheme == right.Scheme && canonicalHost(left.Hostname()) == canonicalHost(right.Hostname()) && port(left) == port(right)
}

func defaultPort(scheme string) string {
	if scheme == "https" {
		return "443"
	}
	return "80"
}

func readSourceBody(response *http.Response) ([]byte, string) {
	if response.ContentLength > MaxInputBytes {
		return nil, "INPUT_LIMIT"
	}
	compressed := &io.LimitedReader{R: response.Body, N: MaxInputBytes + 1}
	var reader io.Reader = compressed
	switch strings.ToLower(response.Header.Get("Content-Encoding")) {
	case "", "identity":
	case "gzip":
		zipped, err := gzip.NewReader(compressed)
		if err != nil {
			return nil, "SOURCE_BODY_INVALID"
		}
		defer zipped.Close()
		reader = zipped
	default:
		return nil, "SOURCE_ENCODING_UNSUPPORTED"
	}
	result, err := io.ReadAll(io.LimitReader(reader, MaxInputBytes+1))
	if len(result) > MaxInputBytes || compressed.N == 0 {
		return nil, "INPUT_LIMIT"
	}
	if err != nil {
		return bytes.Clone(result), "SOURCE_BODY_INVALID"
	}
	return result, ""
}

func validHeader(value string, max int) bool {
	if value == "" || len(value) > max || strings.TrimSpace(value) != value {
		return false
	}
	return strings.IndexFunc(value, func(r rune) bool { return r < 32 || r == 127 }) < 0
}

func validLastModified(value string) string {
	timestamp, err := http.ParseTime(value)
	if err != nil {
		return ""
	}
	return timestamp.UTC().Format(http.TimeFormat)
}

func readMetadata(raw string) ServiceMetadata {
	var metadata ServiceMetadata
	if len(raw) > 4096 {
		return metadata
	}
	seen := make(map[string]bool)
	for field := range strings.SplitSeq(raw, ";") {
		key, value, ok := strings.Cut(strings.TrimSpace(field), "=")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		amount, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
		if seen[key] || err != nil {
			switch key {
			case "upload":
				metadata.Upload = nil
			case "download":
				metadata.Download = nil
			case "total":
				metadata.Total = nil
			case "expire":
				metadata.Expires = nil
			}
			seen[key] = true
			continue
		}
		seen[key] = true
		switch key {
		case "upload":
			metadata.Upload = &amount
		case "download":
			metadata.Download = &amount
		case "total":
			metadata.Total = &amount
		case "expire":
			if amount > 0 && amount < 253402300800 {
				expiry := time.Unix(int64(amount), 0).UTC()
				metadata.Expires = &expiry
			}
		}
	}
	return metadata
}
