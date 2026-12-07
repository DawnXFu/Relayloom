package desktop

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"relayloom/internal/adapters/probe"
	detectionapp "relayloom/internal/application/detection"
	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
	"relayloom/internal/infrastructure/kernel"
	"relayloom/internal/infrastructure/sqlite"
)

type syntheticProbe func(context.Context, source.Connection, detection.Endpoint) detection.Result

func (p syntheticProbe) ProbeBatch(ctx context.Context, targets []detectionapp.ProbeTarget, report func(int, detection.Result)) string {
	for i, target := range targets {
		if ctx.Err() != nil {
			break
		}
		report(i, p(ctx, target.Connection, target.Endpoint))
	}
	return ""
}

// TestDetectionReasonCodesMatchTheKernelGate keeps the persisted task reason and
// the RPC failure on the same code. The use case owns the stored reason and the
// kernel owns the refusal code, so only a test can link the two layers.
func TestDetectionReasonCodesMatchTheKernelGate(t *testing.T) {
	if detectionapp.CodeBusy != kernel.BusyCode {
		t.Fatalf("task reason %q does not match the kernel gate code %q", detectionapp.CodeBusy, kernel.BusyCode)
	}
}

func TestDetectionAutoImportAndRefreshDelta(t *testing.T) {
	ctx := t.Context()
	w, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	host := NewWorkspaceService(w)
	tasks, sources := NewTasksService(host), NewSourceService(host)
	defer tasks.ServiceShutdown()
	var serverMu sync.Mutex
	body := "ss://aes-128-gcm:fixture@127.0.0.1:8021#one\nss://aes-128-gcm:fixture@127.0.0.1:8022#two"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		serverMu.Lock()
		defer serverMu.Unlock()
		_, _ = fmt.Fprint(w, body)
	}))
	defer server.Close()
	preview := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{Name: "Refresh", Kind: "url", URL: server.URL}))
	imported := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: preview.Token}))
	list := requireGenerationResult(t, tasks.List(ctx, DetectionTaskList{State: "queued"}))
	if len(*list) != 1 || (*list)[0].Total != 2 || (*list)[0].Scope != "source" {
		t.Fatalf("auto import expected both definitions with source scope: %v", list)
	}
	var probeMu sync.Mutex
	var ports []uint16
	tasks.runner = syntheticProbe(func(_ context.Context, conn source.Connection, _ detection.Endpoint) detection.Result {
		probeMu.Lock()
		defer probeMu.Unlock()
		ports = append(ports, conn.Port)
		return detection.Result{TCPState: detection.Pass, UDPState: detection.NotTested}
	})
	tasks.runNext(ctx)
	if len(ports) != 2 {
		t.Fatal("initial detection did not execute both definitions")
	}
	ports = nil
	_ = requireGenerationResult(t, sources.RefreshEntry(ctx, EntryRequest{EntryID: imported.EntryID}))
	if list := requireGenerationResult(t, tasks.List(ctx, DetectionTaskList{State: "queued"})); len(*list) != 0 {
		t.Fatal("unchanged refresh enqueued probes")
	}
	serverMu.Lock()
	body = strings.Replace(body, ":8022", ":8023", 1)
	serverMu.Unlock()
	_ = requireGenerationResult(t, sources.RefreshEntry(ctx, EntryRequest{EntryID: imported.EntryID}))
	list = requireGenerationResult(t, tasks.List(ctx, DetectionTaskList{State: "queued"}))
	if len(*list) != 1 || (*list)[0].Total != 1 {
		t.Fatalf("refresh enqueued more than delta: %v", list)
	}
	tasks.runNext(ctx)
	if !reflect.DeepEqual(ports, []uint16{8023}) {
		t.Fatalf("wrong definition probed: %v", ports)
	}
}

func TestDetectionLeavesGenerationUnchangedAndIgnoresOldFingerprint(t *testing.T) {
	ctx := t.Context()
	w, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	host := NewWorkspaceService(w)
	tasks, sources, configs := NewTasksService(host), NewSourceService(host), NewConfigService(host)
	defer tasks.ServiceShutdown()
	created := requireGenerationResult(t, sources.CreateManualDefinition(ctx, ManualDefinitionDraft{Name: "Manual", URI: "ss://aes-128-gcm:fixture@127.0.0.1:8021"}))
	config := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name: "Test", Scope: []resources.Ref{{Kind: "node", ID: created.NodeID}}, Targets: []resources.Target{{Format: "uri_base64"}},
	}}))
	configs.generatePending(ctx)
	id := config.Targets[0].ID
	before, err := w.GenerationState(ctx, id)
	if err != nil || len(before.Artifact) == 0 {
		t.Fatal("generation fixture missing")
	}
	plan, err := w.ReadGenerationPlan(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	taskStates := []struct{ tcp, udp, reason, final string }{
		{detection.Pass, detection.Pass, "", "succeeded"},
		{detection.Pass, detection.Fail, "UDP_MISMATCH", "succeeded"},
		{detection.Fail, detection.NotTested, "TCP_PROBE_REJECTED", "succeeded"},
		{detection.Indeterminate, detection.NotTested, "KERNEL_NOT_CONFIGURED", "failed"},
	}
	queue := requireGenerationResult(t, tasks.List(ctx, DetectionTaskList{State: "queued"}))
	task := &(*queue)[0]
	scope := DetectionScope{Scope: "definition", SubjectID: created.ID}
	for i, item := range taskStates {
		var request detectionapp.Request
		if i > 0 {
			request = detectionapp.Request{Scope: scope.Scope, SubjectID: scope.SubjectID, RequestID: fmt.Sprint("probe-", i)}
			task = requireGenerationResult(t, tasks.StartDetection(ctx, request))
			if repeated := tasks.StartDetection(ctx, request); repeated.Error == nil || repeated.Error.Code != kernel.BusyCode {
				t.Fatal("duplicate request was accepted during reservation")
			}
		}
		tasks.runner = syntheticProbe(func(context.Context, source.Connection, detection.Endpoint) detection.Result {
			return detection.Result{TCPState: item.tcp, UDPState: item.udp, Reason: item.reason}
		})
		tasks.runNext(ctx)
		if i > 0 {
			if repeated := requireGenerationResult(t, tasks.StartDetection(ctx, request)); repeated.ID != task.ID {
				t.Fatal("completed request idempotency lost")
			}
		}
		if result := findTask(t, ctx, tasks, task.ID); result.State != item.final || result.Progress != 1 {
			t.Fatalf("task did not finish: %v", result)
		}
		summary := requireGenerationResult(t, tasks.GetDetectionSummary(ctx, scope))
		want := []detection.Summary{{AllPass: 1}, {PartialPass: 1}, {AllFail: 1}, {Indeterminate: 1}}[i]
		if *summary != want {
			t.Fatalf("case %d summary %v, want %v", i, summary, want)
		}
	}
	blocked := make(chan struct{})
	tasks.runner = syntheticProbe(func(ctx context.Context, _ source.Connection, _ detection.Endpoint) detection.Result {
		close(blocked)
		<-ctx.Done()
		return detection.Result{TCPState: detection.Pass}
	})
	cancelled := requireGenerationResult(t, tasks.StartDetection(ctx, detectionapp.Request{Scope: scope.Scope, SubjectID: scope.SubjectID, RequestID: "active-cancel"}))
	var workers sync.WaitGroup
	workers.Go(func() { tasks.runNext(ctx) })
	select {
	case <-blocked:
	case <-time.After(3 * time.Second):
		t.Fatal("probe never started")
	}
	_ = requireGenerationResult(t, tasks.Cancel(ctx, GroupRequest{ID: cancelled.ID}))
	workers.Wait()
	after, err := w.GenerationState(ctx, id)
	afterPlan, planErr := w.ReadGenerationPlan(ctx, id)
	if err != nil || planErr != nil || !reflect.DeepEqual(after, before) || plan != afterPlan {
		t.Fatal("detection modified target state")
	}
	settings := requireGenerationResult(t, host.GetSettings(ctx))
	updated := requireGenerationResult(t, sources.UpdateManualDefinition(ctx, ManualDefinitionDraft{
		Name: "Updated", URI: "ss://aes-128-gcm:fixture@127.0.0.1:8022", DefinitionID: created.ID, ExpectedRevision: settings.Revision,
	}))
	if updated.ID != created.ID || updated.NodeID != created.NodeID {
		t.Fatal("manual edit changed identity")
	}
	if results := requireGenerationResult(t, tasks.ListDetectionResults(ctx, scope)); len(*results) != 0 {
		t.Fatal("old fingerprint result leaked into current view")
	}
	if summary := requireGenerationResult(t, tasks.GetDetectionSummary(ctx, scope)); summary.NotTested != 1 {
		t.Fatal("updated connection not marked untested")
	}
	if queued := requireGenerationResult(t, tasks.List(ctx, DetectionTaskList{State: "queued"})); len(*queued) != 1 {
		t.Fatal("changed manual definition was not enqueued")
	}
	impact := requireGenerationResult(t, sources.PreviewDeleteManualDefinition(ctx, SourceImpactRequest{ID: updated.ID, ExpectedRevision: updated.Revision}))
	if len(impact.Dependents) != 1 || impact.Dependents[0].ID != config.ID {
		t.Fatalf("configuration missing from manual removal impact: %v", impact.Dependents)
	}
	_ = requireGenerationResult(t, sources.DeleteManualDefinition(ctx, GroupConfirmation{Token: impact.Token}))
	if result := sources.getDefinition(ctx, GroupRequest{ID: updated.ID}); result.OK {
		t.Fatal("deleted connection remains visible")
	}
}

func TestDetectionMissingKernelPersistsEveryResult(t *testing.T) {
	ctx := t.Context()
	w, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	host := NewWorkspaceService(w)
	tasks, sources := NewTasksService(host), NewSourceService(host)
	defer tasks.ServiceShutdown()
	created := requireGenerationResult(t, sources.CreateManualDefinition(ctx, ManualDefinitionDraft{Name: "No kernel", URI: "ss://aes-128-gcm:fixture@127.0.0.1:8021"}))
	queue := requireGenerationResult(t, tasks.List(ctx, DetectionTaskList{State: "queued"}))
	if len(*queue) != 1 {
		t.Fatalf("expected one queued detection, got %d", len(*queue))
	}
	task := (*queue)[0]
	tasks.runner = probe.Runner{}
	tasks.runNext(ctx)
	finished := findTask(t, ctx, tasks, task.ID)
	if finished.State != "failed" || finished.Reason != "KERNEL_NOT_CONFIGURED" || finished.Progress != finished.Total {
		t.Fatalf("missing kernel was not recorded on the task: %+v", finished)
	}
	results := requireGenerationResult(t, tasks.ListDetectionResults(ctx, DetectionScope{Scope: "definition", SubjectID: created.ID}))
	if len(*results) != finished.Total {
		t.Fatalf("got %d stored results for %d planned probes", len(*results), finished.Total)
	}
	for _, result := range *results {
		if result.Reason != "KERNEL_NOT_CONFIGURED" || result.TCPState != detection.Indeterminate {
			t.Fatalf("probe result lost its missing-kernel outcome: %+v", result)
		}
	}
}

func TestDetectionDeadlineAndInterruptedRestart(t *testing.T) {
	ctx := t.Context()
	root := filepath.Join(t.TempDir(), "workspace")
	w, err := sqlite.OpenWorkspace(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	host := NewWorkspaceService(w)
	tasks, sources := newTasksService(host, 50*time.Millisecond), NewSourceService(host)
	defer tasks.ServiceShutdown()
	created := requireGenerationResult(t, sources.CreateManualDefinition(ctx, ManualDefinitionDraft{Name: "Restart", URI: "ss://aes-128-gcm:fixture@127.0.0.1:8021"}))
	tasks.runner = syntheticProbe(func(ctx context.Context, _ source.Connection, _ detection.Endpoint) detection.Result {
		<-ctx.Done()
		return detection.Result{TCPState: detection.Indeterminate}
	})
	tasks.runNext(ctx)
	failed := requireGenerationResult(t, tasks.List(ctx, DetectionTaskList{State: "failed"}))
	if len(*failed) != 1 || (*failed)[0].Reason != "DETECTION_TIMEOUT" {
		t.Fatalf("deadline not reported: %v", failed)
	}
	running := requireGenerationResult(t, tasks.StartDetection(ctx, detectionapp.Request{Scope: "definition", SubjectID: created.ID, RequestID: "restart-running"}))
	running.State = "running"
	if err := w.UpdateDetectionTask(ctx, *running, "queued"); err != nil {
		t.Fatal(err)
	}
	if err := tasks.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	queued := requireGenerationResult(t, tasks.StartDetection(ctx, detectionapp.Request{Scope: "all", RequestID: "restart-queued"}))
	if err := tasks.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	w, err = sqlite.OpenWorkspace(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	tasks = NewTasksService(NewWorkspaceService(w))
	if err := tasks.ServiceStartup(ctx, application.ServiceOptions{}); err != nil {
		t.Fatal(err)
	}
	defer tasks.ServiceShutdown()
	for _, id := range []string{running.ID, queued.ID} {
		task := findTask(t, ctx, tasks, id)
		if task.State != "interrupted" || task.Reason != "TASK_INTERRUPTED" {
			t.Fatalf("unfinished task restored incorrectly: %v", task)
		}
	}
}

func TestDetectionReservationRejectsBusyAndRunsSerially(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	host := NewWorkspaceService(w)
	sources := NewSourceService(host)
	body := "ss://aes-128-gcm:fixture@127.0.0.1:8021#one\nss://aes-128-gcm:fixture@127.0.0.1:8022#two"
	preview := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{Name: "Serial", Kind: "text", Text: body}))
	imported := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: preview.Token}))
	tasks := NewTasksService(host)
	defer tasks.ServiceShutdown()
	request := detectionapp.Request{Scope: "source", SubjectID: imported.SourceID, RequestID: "serial"}
	mustBeBusy := func(result Result[detectionapp.Task]) {
		t.Helper()
		if result.OK || result.Error == nil || result.Error.Code != kernel.BusyCode {
			t.Fatalf("busy detection returned %+v", result)
		}
	}
	release, ok := host.gate.TryLock()
	if !ok {
		t.Fatal("kernel gate unexpectedly occupied")
	}
	defer release()
	mustBeBusy(tasks.StartDetection(ctx, request))
	mustBeBusy(tasks.RetryEligibleTask(ctx, RetryDetectionRequest{ID: "unused", RequestID: "while-verifying"}))
	release()

	entered, finish := make(chan uint16, 2), make(chan struct{})
	tasks.runner = syntheticProbe(func(ctx context.Context, conn source.Connection, _ detection.Endpoint) detection.Result {
		entered <- conn.Port
		select {
		case <-finish:
		case <-ctx.Done():
		}
		return detection.Result{TCPState: detection.Pass, UDPState: detection.NotTested}
	})
	task := requireGenerationResult(t, tasks.StartDetection(ctx, request))
	mustBeBusy(tasks.StartDetection(ctx, request))
	done := make(chan struct{})
	go func() { tasks.runNext(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	waitProbe := func() uint16 {
		t.Helper()
		select {
		case port := <-entered:
			return port
		case <-time.After(3 * time.Second):
			t.Fatal("probe did not start")
			return 0
		}
	}
	first := waitProbe()
	mustBeBusy(tasks.RetryEligibleTask(ctx, RetryDetectionRequest{ID: task.ID, RequestID: "during-detection"}))
	preview = requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{Name: "Busy import", Kind: "text", Text: body}))
	_ = requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: preview.Token}))
	skipped := requireGenerationResult(t, tasks.List(ctx, DetectionTaskList{State: "failed"}))
	if len(*skipped) != 1 || (*skipped)[0].Reason != kernel.BusyCode || (*skipped)[0].Progress != 0 {
		t.Fatalf("automatic import lacked a busy diagnostic: %v", *skipped)
	}
	select {
	case <-entered:
		t.Fatal("second probe ran before the first finished")
	default:
	}
	finish <- struct{}{}
	if second := waitProbe(); second == first {
		t.Fatal("serial probe did not advance to the second definition")
	}
	finish <- struct{}{}
	<-done
	if host.gate.Busy() {
		t.Fatal("finished task retained the kernel reservation")
	}
	if final := findTask(t, ctx, tasks, task.ID); final.State != "succeeded" || final.Progress != 2 {
		t.Fatalf("serial task result: %+v", final)
	}
}

// findTask reads one task back through the queue's list, the same store read
// the RPC list performs.
func findTask(t *testing.T, ctx context.Context, service *TasksService, id string) detectionapp.Task {
	t.Helper()
	tasks, failed := service.tasks.List(ctx, "", 0)
	if failed != nil {
		t.Fatalf("list tasks: %v", failed)
	}
	for _, task := range tasks {
		if task.ID == id {
			return task
		}
	}
	t.Fatalf("task %s not found", id)
	return detectionapp.Task{}
}
