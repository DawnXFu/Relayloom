package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

func TestAllFormatsDeliverAfterReopenAndPortConflict(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	root := filepath.Join(t.TempDir(), "workspace")
	workspace, err := sqlite.OpenWorkspace(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	host := NewWorkspaceService(workspace)
	configs, sources, policies := NewConfigService(host), NewSourceService(host), NewPoliciesService(host)
	defer func() { configs.ServiceShutdown(); workspace.Close() }()
	draft := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{Name: "Delivery", Kind: "text", Text: "ss://aes-128-gcm:fixture@127.0.0.1:8742#node"}))
	src := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: draft.Token}))
	route := requireGenerationResult(t, policies.CreateRouting(ctx, RoutingDraft{Name: "Final", Classifications: []resources.Classification{{Name: "Final", Final: true}}}))
	cfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name: "Delivery", Scope: []resources.Ref{{Kind: "source", ID: src.SourceID}},
		RoutingPolicyID: route.ID, RoutingBindings: []resources.Binding{{RequirementID: route.Classifications[0].ID, Outbound: resources.Ref{Kind: "builtin", ID: "REJECT"}}},
		Targets: []resources.Target{{Format: "uri_base64"}, {Format: "mihomo"}, {Format: "singbox"}},
	}}))
	configs.generatePending(ctx)
	blocker, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	port := blocker.Addr().(*net.TCPAddr).Port
	settings := requireGenerationResult(t, host.GetSettings(ctx))
	_ = requireGenerationResult(t, host.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: settings.RefreshMinutes, SubscriptionPort: &port, ExpectedRevision: settings.Revision}))
	status := requireGenerationResult(t, configs.RebindSubscriptionServer(ctx))
	if status.State != "unavailable" || status.Port != port || status.Diagnostic == nil || status.Diagnostic.Code != "SUBSCRIPTION_PORT_CONFLICT" {
		t.Fatalf("conflict not surfaced: %v", status)
	}
	for _, target := range cfg.Targets {
		_ = requireGenerationResult(t, configs.SetSubscriptionEnabled(ctx, SubscriptionChange{ID: target.ID, Enabled: true}))
	}
	if err := blocker.Close(); err != nil {
		t.Fatal(err)
	}
	status = requireGenerationResult(t, configs.RebindSubscriptionServer(ctx))
	if status.State != "enabled" || status.Port != port {
		t.Fatal("port did not recover")
	}
	urls := make(map[string]string)
	for _, target := range cfg.Targets {
		urls[target.ID] = *requireGenerationResult(t, configs.GetSubscriptionURL(ctx, GroupRequest{ID: target.ID}))
	}
	if err := configs.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	if err := workspace.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := sqlite.OpenWorkspace(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	workspace = reopened
	host = NewWorkspaceService(workspace)
	configs = NewConfigService(host)
	if bound := requireGenerationResult(t, configs.RebindSubscriptionServer(ctx)); bound.Port != port || bound.State != "enabled" {
		t.Fatal("settings did not survive reopen")
	}
	request := func(method, url string, code int) ([]byte, http.Header) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, url, nil)
		if err != nil {
			t.Fatal("test request invalid")
		}
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal("loopback delivery failed")
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != code {
			t.Fatalf("loopback status=%d expected=%d", response.StatusCode, code)
		}
		return data, response.Header
	}
	for _, target := range cfg.Targets {
		req := GroupRequest{ID: target.ID}
		link := *requireGenerationResult(t, configs.GetSubscriptionURL(ctx, req))
		if link != urls[target.ID] {
			t.Fatal("URL changed across restart")
		}
		delivery, _ := deliveryFormatFor(target.Format)
		state := requireGenerationResult(t, configs.GetArtifactStatus(ctx, req))
		file := filepath.Join(t.TempDir(), "relayloom"+delivery.extension)
		_ = requireGenerationResult(t, configs.exportArtifactToPath(ctx, ArtifactExport{TargetID: target.ID, ExpectedDigest: state.Digest, ConfirmSecrets: true}, file))
		exported, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		data, headers := request(http.MethodGet, link, 200)
		head, headHeaders := request(http.MethodHead, link, 200)
		if !bytes.Equal(exported, data) || len(head) != 0 || headers.Get("Content-Type") != delivery.media || headHeaders.Get("Content-Length") != headers.Get("Content-Length") || headers.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s delivery parity broken", target.Format)
		}
		_ = requireGenerationResult(t, configs.SetSubscriptionEnabled(ctx, SubscriptionChange{ID: target.ID, Enabled: false}))
		request(http.MethodGet, link, 404)
		_ = requireGenerationResult(t, configs.SetSubscriptionEnabled(ctx, SubscriptionChange{ID: target.ID, Enabled: true}))
		request(http.MethodGet, link, 200)
		_ = requireGenerationResult(t, configs.ResetSubscriptionCredential(ctx, req))
		request(http.MethodGet, link, 404)
		urls[target.ID] = *requireGenerationResult(t, configs.GetSubscriptionURL(ctx, req))
		request(http.MethodGet, urls[target.ID], 200)
	}
	copy := requireGenerationResult(t, configs.Copy(ctx, GroupEdit{ID: cfg.ID, Name: "Copy", ExpectedRevision: cfg.Revision}))
	configs.generatePending(ctx)
	for i, target := range copy.Targets {
		_ = requireGenerationResult(t, configs.SetSubscriptionEnabled(ctx, SubscriptionChange{ID: target.ID, Enabled: true}))
		link := *requireGenerationResult(t, configs.GetSubscriptionURL(ctx, GroupRequest{ID: target.ID}))
		if link == urls[cfg.Targets[i].ID] {
			t.Fatal("copy inherited delivery credential")
		}
		request(http.MethodGet, link, 200)
	}
	removed := cfg.Targets[0].ID
	cfg.Targets = cfg.Targets[1:]
	impact := requireGenerationResult(t, configs.PreviewImpact(ctx, ConfigDraft{Definition: *cfg, ExpectedRevision: cfg.Revision}))
	cfg = requireGenerationResult(t, configs.ConfirmImpact(ctx, GroupConfirmation{Token: impact.Token}))
	request(http.MethodGet, urls[removed], 404)
	removeConfig := requireGenerationResult(t, configs.PreviewDelete(ctx, RuleImpactRequest{ID: cfg.ID, ExpectedRevision: cfg.Revision}))
	_ = requireGenerationResult(t, configs.Delete(ctx, GroupConfirmation{Token: removeConfig.Token}))
	for _, target := range cfg.Targets {
		request(http.MethodGet, urls[target.ID], 404)
	}
}

func TestSubscriptionDeliversSameBytesAndRevokesOldCredentials(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	service := NewConfigService(NewWorkspaceService(workspace))
	created := service.Create(ctx, ConfigDraft{Definition: resources.Configuration{Name: "Fixture", Targets: []resources.Target{{Format: "uri_base64"}}}})
	if !created.OK {
		t.Fatal(created.Error)
	}
	id := created.Data.Targets[0].ID
	plan, err := workspace.PlanGeneration(ctx, id, 1, "synthetic", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := workspace.SaveGeneration(ctx, id, plan, generation.State{Artifact: []byte("c3ludGhldGlj")}); err != nil {
		t.Fatal(err)
	}
	setEnabled := func(enabled bool) {
		t.Helper()
		result := service.SetSubscriptionEnabled(ctx, SubscriptionChange{ID: id, Enabled: enabled})
		if !result.OK {
			t.Fatal(result.Error)
		}
	}
	readToken := func() string {
		t.Helper()
		entry, err := workspace.Subscription(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		defer clear(entry.Token)
		return base64.RawURLEncoding.EncodeToString(entry.Token)
	}
	request := func(method, host, token string, status int, body string) {
		t.Helper()
		recorder := httptest.NewRecorder()
		in := httptest.NewRequest(method, "/s/"+token, nil)
		in.Host = host
		service.serveSubscription(recorder, in, subscriptionAddress)
		if recorder.Code != status || body != "" && recorder.Body.String() != body {
			t.Fatalf("response status=%d want=%d", recorder.Code, status)
		}
		if method == http.MethodHead && status == http.StatusOK && (recorder.Body.Len() != 0 || recorder.Header().Get("Content-Length") != "12") {
			t.Fatal("HEAD response differs")
		}
	}
	setEnabled(true)
	old := readToken()
	request(http.MethodGet, subscriptionAddress, old, 200, "c3ludGhldGlj")
	request(http.MethodHead, subscriptionAddress, old, 200, "")
	request(http.MethodGet, "localhost:47891", old, 404, "")
	request(http.MethodPost, subscriptionAddress, old, 405, "")
	unknown := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	if unknown == old {
		t.Fatal("random token matched the synthetic unknown token")
	}
	request(http.MethodPost, subscriptionAddress, unknown, 405, "")
	request(http.MethodPost, "localhost:47891", old, 404, "")

	// A host with no workspace cannot read a token index or decrypt an artifact.
	for _, tc := range []struct {
		path   string
		status int
	}{
		{"/s/" + old, 405}, {"/s/" + unknown, 405}, {"/other/" + old, 404},
	} {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, tc.path, nil)
		req.Host = subscriptionAddress
		(&ConfigService{}).serveSubscription(recorder, req, subscriptionAddress)
		if recorder.Code != tc.status || tc.status == 405 && recorder.Header().Get("Allow") != "GET, HEAD" ||
			recorder.Header().Get("Cache-Control") != "no-store" || recorder.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("early dispatch returned %d, headers %v", recorder.Code, recorder.Header())
		}
	}
	setEnabled(false)
	request(http.MethodGet, subscriptionAddress, old, 404, "")
	setEnabled(true)
	if readToken() != old {
		t.Fatal("re-enabling rotated credentials")
	}
	if !service.ResetSubscriptionCredential(ctx, GroupRequest{ID: id}).OK {
		t.Fatal("rotate failed")
	}
	request(http.MethodGet, subscriptionAddress, old, 404, "")
	current := readToken()
	request(http.MethodGet, subscriptionAddress, current, 200, "c3ludGhldGlj")
	impact := service.PreviewDelete(ctx, RuleImpactRequest{ID: created.Data.ID, ExpectedRevision: created.Data.Revision})
	if !impact.OK || !service.Delete(ctx, GroupConfirmation{Token: impact.Data.Token}).OK {
		t.Fatal("delete failed")
	}
	request(http.MethodGet, subscriptionAddress, current, 404, "")
}
