package desktop

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"relayloom/internal/application/delivery"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

// deliveryFixture is one workspace with a published target and a bound
// subscription endpoint, assembled through the same services production uses.
type deliveryFixture struct {
	workspace *sqlite.Workspace
	host      *WorkspaceService
	configs   *ConfigService
	sources   *SourceService
	config    resources.Configuration
	client    *http.Client
}

// newDeliveryFixture opens a workspace whose configuration publishes one target
// per requested format, binds the loopback listener on a free port and drains
// the initial publications.
func newDeliveryFixture(t *testing.T, ctx context.Context, formats ...string) *deliveryFixture {
	t.Helper()
	root := filepath.Join(t.TempDir(), "workspace")
	workspace, err := sqlite.OpenWorkspace(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	host := NewWorkspaceService(workspace)
	configs, sources := NewConfigService(host), NewSourceService(host)
	t.Cleanup(func() {
		_ = configs.ServiceShutdown()
		_ = workspace.Close()
	})
	draft := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{
		Name: "Delivery", Kind: "text", Text: "ss://aes-128-gcm:fixture@127.0.0.1:8742#node",
	}))
	source := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: draft.Token}))
	targets := make([]resources.Target, 0, len(formats))
	for _, format := range formats {
		targets = append(targets, resources.Target{Format: format})
	}
	config := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name:    "Delivery",
		Scope:   []resources.Ref{{Kind: "source", ID: source.SourceID}},
		Targets: targets,
	}}))
	i18SetFreeSubscriptionPort(t, ctx, host)
	requireGenerationResult(t, configs.RebindSubscriptionServer(ctx))
	configs.generatePending(ctx)
	return &deliveryFixture{
		workspace: workspace, host: host, configs: configs, sources: sources,
		config: *config, client: &http.Client{Timeout: 5 * time.Second},
	}
}

// authorize enables one target's subscription and returns the URL a client
// would read.
func (f *deliveryFixture) authorize(t *testing.T, ctx context.Context, targetID string) string {
	t.Helper()
	requireGenerationResult(t, f.configs.SetSubscriptionEnabled(ctx, SubscriptionChange{ID: targetID, Enabled: true}))
	return *requireGenerationResult(t, f.configs.GetSubscriptionURL(ctx, GroupRequest{ID: targetID}))
}

// get performs one loopback read and asserts the expected status.
func (f *deliveryFixture) get(t *testing.T, ctx context.Context, url string, status int) (http.Header, []byte) {
	t.Helper()
	code, headers, body, err := f.tryGet(ctx, url)
	if err != nil {
		t.Fatalf("loopback read failed: %v", err)
	}
	if code != status {
		t.Fatalf("%s answered %d, want %d", url, code, status)
	}
	if headers.Get("Cache-Control") != "no-store" {
		t.Fatalf("delivery response lost its no-store header: %v", headers)
	}
	return headers, body
}

func (f *deliveryFixture) tryGet(ctx context.Context, url string) (int, http.Header, []byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	response, err := f.client.Do(request)
	if err != nil {
		return 0, nil, nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return 0, nil, nil, err
	}
	return response.StatusCode, response.Header, body, nil
}

// export writes the published artifact of a target through the transport path.
func (f *deliveryFixture) export(t *testing.T, ctx context.Context, targetID, extension string) []byte {
	t.Helper()
	status := requireGenerationResult(t, f.configs.GetArtifactStatus(ctx, GroupRequest{ID: targetID}))
	path := filepath.Join(t.TempDir(), "artifact"+extension)
	requireGenerationResult(t, f.configs.exportArtifactToPath(ctx, ArtifactExport{
		TargetID: targetID, ExpectedDigest: status.Digest, ConfirmSecrets: true,
	}, path))
	exported, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return exported
}

// TestExportAndSubscriptionShareOnePublishedArtifact pins the one-authority
// rule: the file an export writes, the bytes a subscription serves and the name
// and media type both use all come from the same published record, and rotating
// a credential revokes only the old URL, not the artifact.
func TestExportAndSubscriptionShareOnePublishedArtifact(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	fixture := newDeliveryFixture(t, ctx, "uri_base64", "mihomo", "singbox")
	for _, target := range fixture.config.Targets {
		req := GroupRequest{ID: target.ID}
		style, ok := delivery.FormatFor(target.Format)
		if !ok {
			t.Fatalf("%s has no delivery format", target.Format)
		}
		link := fixture.authorize(t, ctx, target.ID)
		headers, served := fixture.get(t, ctx, link, http.StatusOK)
		if headers.Get("Content-Type") != style.Media {
			t.Fatalf("%s served %q, want %q", target.Format, headers.Get("Content-Type"), style.Media)
		}
		status := requireGenerationResult(t, fixture.configs.GetArtifactStatus(ctx, req))
		plan, failed := fixture.configs.planExport(ctx, ArtifactExport{
			TargetID: target.ID, ExpectedDigest: status.Digest, ConfirmSecrets: true,
		})
		if failed != nil {
			t.Fatalf("%s plan refused: %v", target.Format, failed)
		}
		if plan.Extension != style.Extension || plan.Media != style.Media {
			t.Fatalf("%s plan = %+v, want %+v", target.Format, plan, style)
		}
		if disposition := headers.Get("Content-Disposition"); !strings.Contains(disposition, plan.Filename) {
			t.Fatalf("%s served disposition %q without the planned name %q", target.Format, disposition, plan.Filename)
		}
		if exported := fixture.export(t, ctx, target.ID, style.Extension); !bytes.Equal(exported, served) {
			t.Fatalf("%s export and subscription handed out different bytes", target.Format)
		}

		// A digest the user did not confirm is refused instead of exporting
		// bytes that may have moved on.
		stale := fixture.configs.exportArtifactToPath(ctx, ArtifactExport{
			TargetID: target.ID, ExpectedDigest: strings.Repeat("0", 64), ConfirmSecrets: true,
		}, filepath.Join(t.TempDir(), "stale"+style.Extension))
		if stale.OK || stale.Error.Code != "REVISION_CONFLICT" {
			t.Fatalf("%s stale export answered %+v", target.Format, stale)
		}

		// Rotating the credential revokes the old URL and leaves the published
		// artifact alone: the export still writes the same bytes.
		requireGenerationResult(t, fixture.configs.ResetSubscriptionCredential(ctx, req))
		fixture.get(t, ctx, link, http.StatusNotFound)
		rotatedLink := *requireGenerationResult(t, fixture.configs.GetSubscriptionURL(ctx, req))
		_, rotated := fixture.get(t, ctx, rotatedLink, http.StatusOK)
		if !bytes.Equal(rotated, served) {
			t.Fatalf("%s rotation changed the served artifact", target.Format)
		}
		if exported := fixture.export(t, ctx, target.ID, style.Extension); !bytes.Equal(exported, served) {
			t.Fatalf("%s export changed after a credential rotation", target.Format)
		}
		if got := requireGenerationResult(t, fixture.configs.GetArtifactStatus(ctx, req)); got.Digest != status.Digest {
			t.Fatalf("%s rotation republished the artifact", target.Format)
		}
	}
}

// servedURL names the URL the delivery readers poll. A rotation replaces it in
// place, so every reader follows the credential the workspace currently serves
// instead of polling a revoked one for the whole window.
type servedURL struct {
	mu   sync.RWMutex
	link string
}

func (u *servedURL) store(link string) {
	u.mu.Lock()
	u.link = link
	u.mu.Unlock()
}

func (u *servedURL) load() string {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.link
}

// startDeliveryReaders drives loopback reads from several goroutines until the
// returned stop function runs. Every answered read must carry the complete
// artifact: a reader must never see half of a publication or half of a rotated
// credential. A 404 is allowed because a rotation or a removal can revoke the
// URL between the load and the request. It reports how many reads were served,
// so the caller can prove the window under test actually overlapped reads.
func startDeliveryReaders(t *testing.T, ctx context.Context, fixture *deliveryFixture, link *servedURL, want []byte) (func(), <-chan string, *atomic.Int64) {
	t.Helper()
	stop := make(chan struct{})
	failures := make(chan string, 4)
	var served atomic.Int64
	var readers sync.WaitGroup
	for range 4 {
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				case <-ctx.Done():
					return
				default:
				}
				code, _, body, err := fixture.tryGet(ctx, link.load())
				switch {
				case err != nil:
					failures <- fmt.Sprintf("read failed: %v", err)
					return
				case code == http.StatusNotFound:
				case code == http.StatusOK && bytes.Equal(body, want):
					served.Add(1)
				case code == http.StatusOK:
					failures <- fmt.Sprintf("read %d bytes, want %d", len(body), len(want))
					return
				default:
					failures <- fmt.Sprintf("unexpected status %d", code)
					return
				}
			}
		})
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			close(stop)
			readers.Wait()
		})
	}, failures, &served
}

// waitServed blocks until the readers have completed at least one read, so the
// change under test overlaps real reads instead of passing on an empty window.
func waitServed(t *testing.T, served *atomic.Int64) {
	t.Helper()
	waitServedAbove(t, served, 0)
}

// waitServedAbove blocks until one more read than from completed. A caller that
// stores a fresh URL first and then waits for from+1 proves the read it
// observed targeted the URL that was current before the next change.
func waitServedAbove(t *testing.T, served *atomic.Int64, from int64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for served.Load() <= from {
		if time.Now().After(deadline) {
			t.Fatal("readers did not complete a read before the change")
		}
		time.Sleep(time.Millisecond)
	}
}

// TestSubscriptionReadsStayWholeWhileCredentialsRotate covers the reads that
// race a credential change and a target removal: the subscription guard keeps a
// served request from observing a half-rotated credential, and a removed target
// stops resolving instead of serving whatever was last published.
func TestSubscriptionReadsStayWholeWhileCredentialsRotate(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	fixture := newDeliveryFixture(t, ctx, "mihomo")
	target := fixture.config.Targets[0]
	req := GroupRequest{ID: target.ID}
	link := &servedURL{}
	link.store(fixture.authorize(t, ctx, target.ID))
	_, published := fixture.get(t, ctx, link.load(), http.StatusOK)

	stopRotating, rotationFailures, rotatedReads := startDeliveryReaders(t, ctx, fixture, link, published)
	for range 4 {
		// Wait for a read against the URL that is about to be revoked, so every
		// rotation races a real 200-byte read instead of a 404 poll.
		waitServedAbove(t, rotatedReads, rotatedReads.Load())
		requireGenerationResult(t, fixture.configs.ResetSubscriptionCredential(ctx, req))
		link.store(*requireGenerationResult(t, fixture.configs.GetSubscriptionURL(ctx, req)))
		if _, _, _, err := fixture.tryGet(ctx, link.load()); err != nil {
			t.Fatal(err)
		}
	}
	stopRotating()

	stopRemoving, removalFailures, removedReads := startDeliveryReaders(t, ctx, fixture, link, published)
	waitServed(t, removedReads)
	config := fixture.config
	config.Targets = nil
	impact := requireGenerationResult(t, fixture.configs.PreviewImpact(ctx, ConfigDraft{Definition: config, ExpectedRevision: config.Revision}))
	fixture.config = *requireGenerationResult(t, fixture.configs.ConfirmImpact(ctx, GroupConfirmation{Token: impact.Token}))
	stopRemoving()

	for name, failures := range map[string]<-chan string{"rotation": rotationFailures, "removal": removalFailures} {
		select {
		case failure := <-failures:
			t.Fatalf("%s: %s", name, failure)
		default:
		}
	}
	for name, served := range map[string]*atomic.Int64{"rotation": rotatedReads, "removal": removedReads} {
		if served.Load() == 0 {
			t.Fatalf("%s: no read completed while the workspace changed", name)
		}
	}
	fixture.get(t, ctx, link.load(), http.StatusNotFound)
	if result := fixture.configs.exportArtifactToPath(ctx, ArtifactExport{
		TargetID: target.ID, ExpectedDigest: strings.Repeat("0", 64), ConfirmSecrets: true,
	}, filepath.Join(t.TempDir(), "removed.yaml")); result.OK || result.Error.Code != "ARTIFACT_MISSING" {
		t.Fatalf("a removed target still exported: %+v", result)
	}
}

// TestSubscriptionAndExportFollowTheRestoredWorkspace covers the restore that
// replaces the database under a live delivery endpoint: the listener has to
// serve the restored credential and the restored artifact, not the ones the
// process had published just before.
func TestSubscriptionAndExportFollowTheRestoredWorkspace(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	fixture := newDeliveryFixture(t, ctx, "mihomo")
	target := fixture.config.Targets[0]
	req := GroupRequest{ID: target.ID}
	link := fixture.authorize(t, ctx, target.ID)
	_, original := fixture.get(t, ctx, link, http.StatusOK)

	backup, err := os.CreateTemp(t.TempDir(), "delivery-restore-*.rlbk")
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	if err := fixture.workspace.Backup(ctx, backup); err != nil {
		t.Fatal(err)
	}

	// Publish a different artifact so the restore has something to undo.
	draft := requireGenerationResult(t, fixture.sources.PreviewImport(ctx, ImportDraft{
		Name: "Added", Kind: "text", Text: "ss://aes-128-gcm:fixture@127.0.0.1:8743#node",
	}))
	added := requireGenerationResult(t, fixture.sources.CommitImport(ctx, ImportConfirmation{Token: draft.Token}))
	config := fixture.config
	config.Scope = append(config.Scope, resources.Ref{Kind: "source", ID: added.SourceID})
	fixture.config = *requireGenerationResult(t, fixture.configs.Update(ctx, ConfigDraft{Definition: config, ExpectedRevision: config.Revision}))
	fixture.configs.generatePending(ctx)
	if _, changed := fixture.get(t, ctx, link, http.StatusOK); bytes.Equal(changed, original) {
		t.Fatal("fixture did not publish a changed artifact before the restore")
	}

	if _, err := backup.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	preview := requireGenerationResult(t, fixture.host.prepareRestore(ctx, backup))
	requireGenerationResult(t, fixture.host.RestoreConfirm(ctx, RestoreConfirmation{Token: preview.Token}))

	if got := *requireGenerationResult(t, fixture.configs.GetSubscriptionURL(ctx, req)); got != link {
		t.Fatal("the restored workspace changed the subscription URL")
	}
	if _, restored := fixture.get(t, ctx, link, http.StatusOK); !bytes.Equal(restored, original) {
		t.Fatal("subscription served the artifact the restore replaced")
	}
	if exported := fixture.export(t, ctx, target.ID, ".yaml"); !bytes.Equal(exported, original) {
		t.Fatal("export served the artifact the restore replaced")
	}
}
