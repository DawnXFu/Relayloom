package desktop

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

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
		service.serveSubscription(recorder, httptest.NewRequest(method, "http://"+host+"/s/"+token, nil), subscriptionAddress)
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
