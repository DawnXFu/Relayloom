package desktop

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/detection"
	"relayloom/internal/infrastructure/kernel"
	"relayloom/internal/infrastructure/platform"
	"relayloom/internal/infrastructure/sqlite"
	"relayloom/locales"
)

const restoreLifetime = 5 * time.Minute

type WorkspaceStatus struct {
	State     string `json:"state"`
	ChangeSeq string `json:"changeSeq"`
}

type WorkspaceSettings struct {
	RefreshMinutes          int               `json:"refreshMinutes"`
	SubscriptionPort        int               `json:"subscriptionPort"`
	Revision                string            `json:"revision"`
	DetectionURL            string            `json:"detectionUrl"`
	DetectionTargets        []DetectionTarget `json:"detectionTargets"`
	ActiveDetectionTargetID string            `json:"activeDetectionTargetId"`
	ActiveKernelAdapter     string            `json:"activeKernelAdapter"`
	CloseBehavior           string            `json:"closeBehavior"`
	// Language is the stored preference: "auto", "zh-CN" or "en-US".
	Language string `json:"language"`
	// EffectiveLanguage is the locale actually rendered, with "auto" resolved
	// against the Windows display language.
	EffectiveLanguage string                 `json:"effectiveLanguage"`
	Geo               generation.GeoSettings `json:"geo"`
}

type SettingsUpdate struct {
	RefreshMinutes          int                     `json:"refreshMinutes"`
	SubscriptionPort        *int                    `json:"subscriptionPort,omitempty"`
	ExpectedRevision        string                  `json:"expectedRevision"`
	DetectionURL            *string                 `json:"detectionUrl,omitempty"`
	DetectionTargets        *[]DetectionTarget      `json:"detectionTargets,omitempty"`
	ActiveDetectionTargetID *string                 `json:"activeDetectionTargetId,omitempty"`
	CloseBehavior           *string                 `json:"closeBehavior,omitempty"`
	Language                *string                 `json:"language,omitempty"`
	Geo                     *generation.GeoSettings `json:"geo,omitempty"`
}

type FileAction struct {
	Cancelled         bool   `json:"cancelled"`
	OverwriteRequired bool   `json:"overwriteRequired,omitempty"`
	Path              string `json:"path,omitempty"`
}

type RestorePreview struct {
	Cancelled bool   `json:"cancelled"`
	Token     string `json:"token,omitempty"`
	ExpiresAt string `json:"expiresAt,omitempty"`
}

type RestoreConfirmation struct {
	Token string `json:"token"`
}

type pendingRestore struct {
	backup   *sqlite.PreparedRestore
	token    string
	revision int64
	expires  time.Time
}

type WorkspaceService struct {
	workspace *sqlite.Workspace
	services  workspaceServices
	// gate serializes kernel-backed detection for this workspace. It lives
	// here, not in a package global, so separate workspaces and tests never
	// share one slot.
	gate                   kernel.Gate
	dataDir                string
	activity               activityBuffer
	mu                     sync.Mutex
	pending                *pendingRestore
	generation             uint64
	routingRefreshFailures map[string]uint64
	files                  FileHandles
	kernelMu               sync.Mutex
	kernelCancels          map[string]context.CancelFunc
	kernelManager          *kernel.Manager
	background             backgroundServices
	closeToTray            atomic.Bool
	integration            *platform.DesktopIntegration
	// OnLanguageChanged refreshes native chrome (tray menu) after the language
	// preference changes. It is a field, not a method, so it never becomes a
	// binding the frontend cannot call.
	OnLanguageChanged func(locale string)
	// OnQuit triggers a clean application exit (destroying the tray and arming
	// the shutdown watchdog) when the frontend requests termination.
	OnQuit func()
}

// backgroundServices is the ordered coordinator for work that outlives a single
// request. WorkspaceService calls these methods instead of holding four
// implicit callback fields, and every method documents the workspace lock
// expectation of its call site.
type backgroundServices struct {
	delivery                   func(port int, seq string)
	suspendDelivery            func(context.Context)
	resumeDeliveryAfterRestore func(seq string)
	refresh                    func()
	interrupt                  func(context.Context)
	detection                  func(context.Context, string, sourceIdentityDelta)
}

// Suspend stops detection, configuration refreshes and the subscription
// endpoint in that order. Callers must not hold workspace.mu: each hook takes
// the lock of the service that owns the work it stops, so holding it across the
// call would invert the order. Delivery is suspended last, after the writers
// have stopped and before the database is replaced, so the drain waits only for
// subscriber reads and never for a refresh that is about to write.
func (b *backgroundServices) Suspend(ctx context.Context) {
	if b.refresh != nil {
		b.refresh()
	}
	if b.interrupt != nil {
		b.interrupt(ctx)
	}
	if b.suspendDelivery != nil {
		b.suspendDelivery(ctx)
	}
}

// RebindDelivery moves the delivery endpoint after a settings change. Callers
// must not hold workspace.mu: the hook drives the gateway, which reads the
// stored port back and drains outside that lock.
func (b *backgroundServices) RebindDelivery(port int, seq string) {
	if b.delivery != nil {
		b.delivery(port, seq)
	}
}

// ResumeDeliveryAfterRestore binds the restored workspace. It runs in the last
// phase of a restore, after the database has been replaced, and must not be
// called with workspace.mu held: the bind reads the restored settings and
// drains whatever the restore left behind.
func (b *backgroundServices) ResumeDeliveryAfterRestore(seq string) {
	if b.resumeDeliveryAfterRestore != nil {
		b.resumeDeliveryAfterRestore(seq)
	}
}

// EnqueueDetection hands a new source identity state to the detection queue.
// The hook only records the request, so callers may hold workspace.mu.
func (b *backgroundServices) EnqueueDetection(ctx context.Context, sourceID string, delta sourceIdentityDelta) {
	if b.detection != nil {
		b.detection(ctx, sourceID, delta)
	}
}

// workspaceServices owns the single instance of every Wails-facing service.
// Services never construct siblings: they ask the workspace for the shared
// instance, so cross-service calls keep one pending-token and delivery state.
type workspaceServices struct {
	configOnce   sync.Once
	config       *ConfigService
	sourcesOnce  sync.Once
	sources      *SourceService
	policiesOnce sync.Once
	policies     *PolicyService
}

// config returns the shared configuration service.
func (s *WorkspaceService) config() *ConfigService {
	s.services.configOnce.Do(func() { s.services.config = newConfigService(s) })
	return s.services.config
}

// sources returns the shared source service.
func (s *WorkspaceService) sources() *SourceService {
	s.services.sourcesOnce.Do(func() { s.services.sources = newSourceService(s) })
	return s.services.sources
}

// policies returns the shared policy service.
func (s *WorkspaceService) policies() *PolicyService {
	s.services.policiesOnce.Do(func() { s.services.policies = newPolicyService(s) })
	return s.services.policies
}

func NewWorkspaceService(workspace *sqlite.Workspace) *WorkspaceService {
	return NewWorkspaceServiceWithDir(workspace, "")
}

// NewWorkspaceServiceWithDir records the application data directory so the
// settings page can offer "open data folder" and read bundled licensing text.
func NewWorkspaceServiceWithDir(workspace *sqlite.Workspace, dataDir string) *WorkspaceService {
	s := &WorkspaceService{workspace: workspace, dataDir: dataDir}
	s.syncCloseToTray(context.Background())
	return s
}

func (s *WorkspaceService) syncCloseToTray(ctx context.Context) {
	if s.workspace == nil {
		s.closeToTray.Store(true)
		return
	}
	runtime, err := loadRuntimeSettings(ctx, s.workspace)
	if err != nil {
		s.closeToTray.Store(true)
		return
	}
	s.closeToTray.Store(runtime.CloseBehavior != "quit")
}

// waitShutdown bounds how long a desktop background service waits for its
// worker loop during application exit so slow network I/O or probes never
// leave a headless zombie process behind.
func waitShutdown(done <-chan struct{}, limit time.Duration) {
	if done == nil {
		return
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

func (s *WorkspaceService) GetSettings(ctx context.Context) Result[WorkspaceSettings] {
	s.mu.Lock()
	defer s.mu.Unlock()
	settings, err := s.workspace.Settings(ctx)
	if err != nil {
		return problemKey[WorkspaceSettings]("WORKSPACE_UNAVAILABLE", "err.workspace.workspaceUnavailable", nil)
	}
	runtime, err := loadRuntimeSettings(ctx, s.workspace)
	if err != nil {
		return problemKey[WorkspaceSettings]("WORKSPACE_UNAVAILABLE", "err.workspace.runtimeConfigReadFailed", nil)
	}
	return success(settingsView(settings, runtime))
}

// settingsUpdate is a settings request whose every field has passed
// validation. The transport validates before it takes any lock, so an invalid
// field never blocks the workspace.
type settingsUpdate struct {
	request  SettingsUpdate
	revision int64
	targets  []DetectionTarget
	geo      *generation.GeoSettings
}

// validateSettingsUpdate checks every field of the request and returns the
// normalized values the save step needs.
func validateSettingsUpdate(update SettingsUpdate) (settingsUpdate, *Problem) {
	revision, err := strconv.ParseInt(update.ExpectedRevision, 10, 64)
	if err != nil || revision < 0 || strconv.FormatInt(revision, 10) != update.ExpectedRevision {
		return settingsUpdate{}, settingsFieldProblem("revision", "err.settings.revision", "")
	}
	if update.RefreshMinutes != 0 && (update.RefreshMinutes < 15 || update.RefreshMinutes > 1<<31-1) {
		return settingsUpdate{}, settingsFieldProblem("refreshMinutes", "err.settings.refreshInterval", "OUT_OF_RANGE")
	}
	if update.DetectionURL != nil {
		if raw := strings.TrimSpace(*update.DetectionURL); raw != "" && !detection.ValidTCPURL(raw) {
			return settingsUpdate{}, settingsFieldProblem("detectionUrl", "err.settings.detection.targetUrl", "INVALID_URL")
		}
	}
	var targets []DetectionTarget
	if update.DetectionTargets != nil {
		var key string
		targets, key = normalizeDetectionTargets(*update.DetectionTargets)
		if key != "" {
			return settingsUpdate{}, settingsFieldProblem("detectionTargets", key, "INVALID_TARGET")
		}
	}
	if update.CloseBehavior != nil {
		switch *update.CloseBehavior {
		case "", "tray", "quit":
		default:
			return settingsUpdate{}, settingsFieldProblem("closeBehavior", "err.settings.closeBehavior", "OUT_OF_RANGE")
		}
	}
	if update.Language != nil && !locales.ValidLanguage(*update.Language) {
		return settingsUpdate{}, settingsFieldProblem("language", "err.settings.language", "OUT_OF_RANGE")
	}
	geo, problem := settingsGeo(update.Geo)
	if problem != nil {
		return settingsUpdate{}, problem
	}
	return settingsUpdate{request: update, revision: revision, targets: targets, geo: geo}, nil
}

// settingsFieldProblem reports one invalid field. An empty code keeps the
// problem on the request itself instead of a single field.
func settingsFieldProblem(path, key, code string) *Problem {
	problem := problemKey[WorkspaceSettings]("INVALID_INPUT", key, nil).Error
	if code != "" {
		problem.FieldIssues = append(problem.FieldIssues, rekeyFieldIssue(path, code, problem))
	}
	return problem
}

// settingsGeo validates the geo block and reports every issue it carries.
func settingsGeo(update *generation.GeoSettings) (*generation.GeoSettings, *Problem) {
	if update == nil {
		return nil, nil
	}
	normalized, issues := update.Validate()
	if len(issues) == 0 {
		return &normalized, nil
	}
	key := geoErrorKey(issues[0].Code)
	problem := problemKey[WorkspaceSettings]("INVALID_INPUT", key, issues[0].Params).Error
	for _, issue := range issues {
		code := "INVALID_URL"
		if issue.Field == "geo.mihomoGeoUpdateInterval" {
			code = "OUT_OF_RANGE"
		}
		issueKey := geoErrorKey(issue.Code)
		problem.FieldIssues = append(problem.FieldIssues, FieldIssue{
			Path: issue.Field, Code: code, Message: locales.T(issueKey, issue.Params),
			MessageKey: issueKey, Params: issue.Params,
		})
	}
	return nil, problem
}

func (s *WorkspaceService) UpdateSettings(ctx context.Context, update SettingsUpdate) Result[WorkspaceSettings] {
	result, previous, next, seq := s.saveSettings(ctx, update)
	// Rebind outside the workspace lock: moving the endpoint drains the socket
	// and binds it again, which may wait for in-flight subscriber reads.
	if result.Error == nil && next != previous {
		s.background.RebindDelivery(next, seq)
	}
	return result
}

// saveSettings persists the update and reports the port that was replaced, the
// port now stored and the revision sequence of the new settings row.
func (s *WorkspaceService) saveSettings(ctx context.Context, update SettingsUpdate) (Result[WorkspaceSettings], int, int, string) {
	input, problem := validateSettingsUpdate(update)
	if problem != nil {
		return Result[WorkspaceSettings]{Error: problem}, 0, 0, ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.workspace.Settings(ctx)
	if err != nil {
		return problemKey[WorkspaceSettings]("WORKSPACE_UNAVAILABLE", "err.workspace.workspaceUnavailable", nil), 0, 0, ""
	}
	if current.Revision != input.revision {
		return settingsConflict(current.Revision), 0, 0, ""
	}
	port, problem := settingsPort(update, current.SubscriptionPort)
	if problem != nil {
		return Result[WorkspaceSettings]{Error: problem}, 0, 0, ""
	}
	runtime, err := loadRuntimeSettings(ctx, s.workspace)
	if err != nil {
		return problemKey[WorkspaceSettings]("WORKSPACE_UNAVAILABLE", "err.workspace.runtimeConfigReadFailed", nil), 0, 0, ""
	}
	wasDisabled := runtime.AutoRefreshDisabled
	problem = applyRuntimeUpdate(&runtime, update, input.targets, input.geo)
	if problem != nil {
		return Result[WorkspaceSettings]{Error: problem}, 0, 0, ""
	}
	payload, problem := settingsRuntimePayload(runtime, update, input.targets, input.geo, wasDisabled)
	if problem != nil {
		return Result[WorkspaceSettings]{Error: problem}, 0, 0, ""
	}
	defer clear(payload)
	// The legacy workspace table enforces CHECK (refresh_minutes>=15). Turning
	// automatic refresh off is recorded in the encrypted runtime payload while
	// the column keeps a valid value.
	storedRefresh := update.RefreshMinutes
	if update.RefreshMinutes == 0 {
		storedRefresh = current.RefreshMinutes
		if storedRefresh < 15 {
			storedRefresh = sqlite.DefaultRefreshMinutes
		}
	}
	nextRevision, err := s.workspace.UpdateSettings(ctx, sqlite.Settings{
		RefreshMinutes: storedRefresh, SubscriptionPort: port, Revision: input.revision, Runtime: payload,
	})
	if conflictError(err) {
		conflict, _ := s.workspace.Settings(ctx)
		return settingsConflict(conflict.Revision), 0, 0, ""
	}
	if err != nil {
		return problemKey[WorkspaceSettings]("INTERNAL_ERROR", "err.workspace.settingsSaveFailed", nil), 0, 0, ""
	}
	seq := strconv.FormatInt(nextRevision, 10)
	s.closeToTray.Store(runtime.CloseBehavior != "quit")
	s.publishLanguage(runtime, update)
	emitWorkspaceChange(seq)
	view := settingsView(sqlite.Settings{RefreshMinutes: storedRefresh, SubscriptionPort: port, Revision: nextRevision}, runtime)
	return success(view), current.SubscriptionPort, port, seq
}

// settingsPort reports the subscription port the save keeps or moves to.
func settingsPort(update SettingsUpdate, current int) (int, *Problem) {
	if update.SubscriptionPort == nil {
		return current, nil
	}
	port := *update.SubscriptionPort
	if port < 1024 || port > 65535 {
		return 0, settingsFieldProblem("subscriptionPort", "err.settings.subscriptionPort", "OUT_OF_RANGE")
	}
	return port, nil
}

// applyRuntimeUpdate folds the request into the runtime preferences.
func applyRuntimeUpdate(runtime *runtimeSettings, update SettingsUpdate, targets []DetectionTarget, geo *generation.GeoSettings) *Problem {
	if update.DetectionTargets != nil {
		active := ""
		if update.ActiveDetectionTargetID != nil {
			active = strings.TrimSpace(*update.ActiveDetectionTargetID)
		}
		if active == "" {
			active = targets[0].ID
		}
		if !hasDetectionTarget(targets, active) {
			return settingsFieldProblem("activeDetectionTargetId", "err.settings.detection.activeTarget", "NOT_FOUND")
		}
		runtime.setTargets(targets, active)
	} else if update.ActiveDetectionTargetID != nil {
		active := strings.TrimSpace(*update.ActiveDetectionTargetID)
		current := runtime.targets()
		if active == "" {
			active = current[0].ID
		}
		if !hasDetectionTarget(current, active) {
			return settingsFieldProblem("activeDetectionTargetId", "err.settings.detection.activeTarget", "NOT_FOUND")
		}
		runtime.setTargets(current, active)
	} else if update.DetectionURL != nil {
		runtime.setLegacyTestURL(*update.DetectionURL)
	}
	if update.CloseBehavior != nil {
		runtime.CloseBehavior = *update.CloseBehavior
		if runtime.CloseBehavior == "" {
			runtime.CloseBehavior = defaultCloseBehavior
		}
	}
	if update.Language != nil {
		runtime.Language = *update.Language
	}
	if geo != nil {
		runtime.Geo = geo
	}
	runtime.AutoRefreshDisabled = update.RefreshMinutes == 0
	return nil
}

// settingsRuntimePayload encodes the runtime preferences when the request
// touched them, and reports nil otherwise so the stored payload is kept.
func settingsRuntimePayload(runtime runtimeSettings, update SettingsUpdate, targets []DetectionTarget, geo *generation.GeoSettings, wasDisabled bool) ([]byte, *Problem) {
	targetsChanged := update.DetectionTargets != nil || update.ActiveDetectionTargetID != nil
	disabled := update.RefreshMinutes == 0
	if !targetsChanged && update.DetectionURL == nil && update.CloseBehavior == nil && update.Language == nil && geo == nil && wasDisabled == disabled {
		return nil, nil
	}
	payload, err := json.Marshal(runtime)
	if err != nil {
		return nil, problemKey[WorkspaceSettings]("INTERNAL_ERROR", "err.workspace.internalError", nil).Error
	}
	return payload, nil
}

// publishLanguage switches backend-rendered text to the saved locale.
func (s *WorkspaceService) publishLanguage(runtime runtimeSettings, update SettingsUpdate) {
	if update.Language == nil {
		return
	}
	// Backend-rendered text (tray, native dialogs, problem messages) follows
	// the same locale the page renders, so both must switch together.
	locale := locales.Resolve(runtime.language())
	locales.SetActive(locale)
	go s.notifyLanguage(locale)
}

func settingsConflict(revision int64) Result[WorkspaceSettings] {
	result := problemKey[WorkspaceSettings]("REVISION_CONFLICT", "err.workspace.revisionConflict", nil)
	result.Error.CurrentRevision = strconv.FormatInt(revision, 10)
	return result
}

// StartupLanguage resolves the stored preference and reports the locale the
// application should render. It is a plain helper rather than a service method
// so it never becomes an IPC endpoint; the page reads the same value through
// GetSettings.
func StartupLanguage(ctx context.Context, service *WorkspaceService) string {
	return service.activeLanguage(ctx)
}

func (s *WorkspaceService) activeLanguage(ctx context.Context) string {
	runtime, err := loadRuntimeSettings(ctx, s.workspace)
	if err != nil {
		return locales.Default
	}
	locale := locales.Resolve(runtime.language())
	locales.SetActive(locale)
	return locale
}

func (s *WorkspaceService) notifyLanguage(locale string) {
	if s.OnLanguageChanged != nil {
		s.OnLanguageChanged(locale)
	}
}

func (s *WorkspaceService) RequestQuit() Result[bool] {
	if s.OnQuit != nil {
		go s.OnQuit()
	} else if app := application.Get(); app != nil {
		go app.Quit()
	}
	return success(true)
}

func (s *WorkspaceService) Backup(ctx context.Context) Result[FileAction] {
	path, err := application.Get().Dialog.SaveFile().
		SetFilename("Relayloom.rlbk").AddFilter(locales.T("dialog.backup", nil), "*.rlbk").
		PromptForSingleSelection()
	if err != nil {
		return problemKey[FileAction]("FILE_DIALOG_FAILED", "err.workspace.fileDialogFailed", nil)
	}
	if path == "" {
		return success(FileAction{Cancelled: true})
	}
	if platform.ValidateLocalPath(path) != nil || !strings.EqualFold(filepath.Ext(path), ".rlbk") {
		return problemKey[FileAction]("INVALID_INPUT", "err.workspace.invalidInput", nil)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writeBackup(ctx, path); err != nil {
		return problemKey[FileAction]("BACKUP_FAILED", "err.workspace.backupFailed", nil)
	}
	s.recordActivityKey("info", "system", "activity.workspace.backupCreated", "activity.workspace.backupDetail", nil)
	return success(FileAction{})
}

func (s *WorkspaceService) writeBackup(ctx context.Context, path string) error {
	// The backup carries every credential in the workspace, so it lands through
	// the same restricted-ACL temporary file the artifact export uses.
	return platform.WriteFileAtomic(path, ".relayloom-backup-", func(w io.Writer) error {
		return s.workspace.Backup(ctx, w)
	})
}

func (s *WorkspaceService) RestorePreview(ctx context.Context) Result[RestorePreview] {
	path, err := application.Get().Dialog.OpenFile().
		CanChooseFiles(true).CanChooseDirectories(false).AddFilter(locales.T("dialog.backup", nil), "*.rlbk").
		PromptForSingleSelection()
	if err != nil {
		return problemKey[RestorePreview]("FILE_DIALOG_FAILED", "err.workspace.backupDialogFailed", nil)
	}
	if path == "" {
		return success(RestorePreview{Cancelled: true})
	}
	file, err := platform.OpenSelectedFile(path)
	if err != nil {
		return problemKey[RestorePreview]("BACKUP_INVALID", "err.workspace.backupInvalid", nil)
	}
	defer file.Close()
	return s.prepareRestore(ctx, file)
}

func (s *WorkspaceService) prepareRestore(ctx context.Context, file *os.File) Result[RestorePreview] {
	s.mu.Lock()
	defer s.mu.Unlock()
	settings, err := s.workspace.Settings(ctx)
	if err != nil {
		return problemKey[RestorePreview]("WORKSPACE_UNAVAILABLE", "err.workspace.currentWorkspaceReadFailed", nil)
	}
	token, err := uuid.NewRandom()
	if err != nil {
		return problemKey[RestorePreview]("INTERNAL_ERROR", "err.workspace.restoreConfirmationFailed", nil)
	}
	s.clearRestore()
	backup, err := s.workspace.PrepareRestore(ctx, file)
	if err != nil {
		return problemKey[RestorePreview]("BACKUP_INVALID", "err.workspace.backupUnreadable", nil)
	}
	expires := time.Now().Add(restoreLifetime)
	s.pending = &pendingRestore{backup: backup, token: token.String(), revision: settings.Revision, expires: expires}
	return success(RestorePreview{Token: s.pending.token, ExpiresAt: expires.UTC().Format(time.RFC3339)})
}

// restorePlan is a confirmed restore whose backup now belongs to one caller.
type restorePlan struct{ backup *sqlite.PreparedRestore }

// claimRestore validates a confirmation and transfers the prepared backup out
// of the pending slot. It holds workspace.mu only for that state change, so no
// background service is called with the workspace lock held.
func (s *WorkspaceService) claimRestore(ctx context.Context, confirmation RestoreConfirmation) (*restorePlan, *Problem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pending := s.pending
	if pending == nil || pending.token != confirmation.Token {
		return nil, restoreProblem("CONFIRMATION_REQUIRED", "err.workspace.confirmationRequired")
	}
	s.pending = nil
	settings, err := s.workspace.Settings(ctx)
	if err != nil {
		pending.backup.Close()
		return nil, restoreProblem("WORKSPACE_UNAVAILABLE", "err.workspace.currentWorkspaceReadFailed")
	}
	if !time.Now().Before(pending.expires) || pending.revision != settings.Revision {
		pending.backup.Close()
		return nil, restoreProblem("STALE_CONFIRMATION", "err.workspace.staleConfirmation")
	}
	return &restorePlan{backup: pending.backup}, nil
}

func restoreProblem(code, key string) *Problem {
	return problemKey[WorkspaceStatus](code, key, nil).Error
}

// RestoreConfirm replaces the workspace database with the previewed backup and
// then rebinds the services that cache workspace state. Four phases run in a
// fixed order: stop background work, replace the database and re-read the
// restored settings under the workspace lock, resume delivery, notify the UI.
//
// Suspending delivery waits for in-flight subscription reads and resuming it
// reads the restored port, so neither phase may run under workspace.mu. The swap
// is the opposite case: every other reader and writer of the workspace takes
// that lock, so holding it from the close of the old handle to the settings read
// of the new one is what keeps a concurrent request from touching a database
// that no longer exists.
func (s *WorkspaceService) RestoreConfirm(ctx context.Context, confirmation RestoreConfirmation) Result[WorkspaceStatus] {
	plan, problem := s.claimRestore(ctx, confirmation)
	if problem != nil {
		return Result[WorkspaceStatus]{Error: problem}
	}
	defer plan.backup.Close()
	// Phase 1: stop detection, configuration refreshes and the subscription
	// endpoint so nothing reads or writes the database being replaced.
	s.background.Suspend(context.WithoutCancel(ctx))
	// Phases 2 and 3: replace the database and rebind the cached state.
	seq, problem := s.swapWorkspace(ctx, plan.backup)
	if problem != nil {
		return Result[WorkspaceStatus]{Error: problem}
	}
	// Phase 4: resume delivery and announce the restored sequence, without the
	// workspace lock held.
	s.background.ResumeDeliveryAfterRestore(seq)
	s.recordActivityKey("info", "system", "activity.workspace.restored", "activity.workspace.restoredDetail", nil)
	emitWorkspaceChange(seq)
	return success(WorkspaceStatus{State: "ready", ChangeSeq: seq})
}

// swapWorkspace runs the locked half of a restore: it retires the current
// database, re-reads the restored settings and re-syncs the close behaviour.
// Callers must not hold the workspace lock, and no background hook may run here.
func (s *WorkspaceService) swapWorkspace(ctx context.Context, backup *sqlite.PreparedRestore) (string, *Problem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.generation++
	if err := s.workspace.ApplyRestore(ctx, backup); err != nil {
		return "", restoreProblem("RESTORE_FAILED", "err.workspace.restoreFailed")
	}
	// The swap already landed, so the reads that follow must not be abandoned
	// halfway through: they describe the database now in place.
	restored, err := s.workspace.Settings(context.WithoutCancel(ctx))
	if err != nil {
		return "", restoreProblem("WORKSPACE_UNAVAILABLE", "err.workspace.restoredWorkspaceReadFailed")
	}
	s.syncCloseToTray(context.WithoutCancel(ctx))
	return strconv.FormatInt(restored.Revision, 10), nil
}

func (s *WorkspaceService) ServiceShutdown() error {
	s.cancelAllKernelInstalls()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clearRestore()
	return nil
}

func (s *WorkspaceService) clearRestore() {
	if s.pending != nil {
		s.pending.backup.Close()
		s.pending = nil
	}
}

func emitWorkspaceChange(seq string) {
	if app := application.Get(); app != nil {
		app.Event.Emit("workspace.changed", ChangeEvent{Type: "workspace.changed", Seq: seq, SubjectKind: "workspace"})
	}
}
