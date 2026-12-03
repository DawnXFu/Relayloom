package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/detection"
	"relayloom/internal/infrastructure/kernel"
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
	Cancelled bool `json:"cancelled"`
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
	workspace           *sqlite.Workspace
	dataDir             string
	activity            activityBuffer
	mu                  sync.Mutex
	pending             *pendingRestore
	generation          uint64
	kernelHandles       FileHandles
	kernelMu            sync.Mutex
	kernelCancels       map[string]context.CancelFunc
	kernelManager       *kernel.Manager
	rebindDelivery      func(port int, seq string)
	cancelConfigRefresh func()
	autoDetection       func(context.Context, string, sourceIdentityDelta)
	interruptDetection  func(context.Context)
	// OnLanguageChanged refreshes native chrome (tray menu) after the language
	// preference changes. It is a field, not a method, so it never becomes a
	// binding the frontend cannot call.
	OnLanguageChanged func(locale string)
}

func NewWorkspaceService(workspace *sqlite.Workspace) *WorkspaceService {
	return NewWorkspaceServiceWithDir(workspace, "")
}

// NewWorkspaceServiceWithDir records the application data directory so the
// settings page can offer "open data folder" and read bundled licensing text.
func NewWorkspaceServiceWithDir(workspace *sqlite.Workspace, dataDir string) *WorkspaceService {
	return &WorkspaceService{workspace: workspace, dataDir: dataDir}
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
		return problemKey[WorkspaceSettings]("WORKSPACE_UNAVAILABLE", "err.workspace.workspaceUnavailable2", nil)
	}
	return success(settingsView(settings, runtime))
}

func (s *WorkspaceService) UpdateSettings(ctx context.Context, update SettingsUpdate) Result[WorkspaceSettings] {
	revision, err := strconv.ParseInt(update.ExpectedRevision, 10, 64)
	if err != nil || revision < 0 || strconv.FormatInt(revision, 10) != update.ExpectedRevision {
		return problemKey[WorkspaceSettings]("INVALID_INPUT", "err.settings.revision", nil)
	}
	if update.RefreshMinutes != 0 && (update.RefreshMinutes < 15 || update.RefreshMinutes > 1<<31-1) {
		result := problemKey[WorkspaceSettings]("INVALID_INPUT", "err.settings.refreshInterval", nil)
		result.Error.FieldIssues = append(result.Error.FieldIssues,
			rekeyFieldIssue("refreshMinutes", "OUT_OF_RANGE", result.Error))
		return result
	}
	if update.DetectionURL != nil {
		raw := strings.TrimSpace(*update.DetectionURL)
		if raw != "" && !detection.ValidTCPURL(raw) {
			result := problemKey[WorkspaceSettings]("INVALID_INPUT", "err.settings.detection.targetUrl", nil)
			result.Error.FieldIssues = append(result.Error.FieldIssues,
				rekeyFieldIssue("detectionUrl", "INVALID_URL", result.Error))
			return result
		}
	}
	var targets []DetectionTarget
	if update.DetectionTargets != nil {
		key := ""
		targets, key = normalizeDetectionTargets(*update.DetectionTargets)
		if key != "" {
			result := problemKey[WorkspaceSettings]("INVALID_INPUT", key, nil)
			result.Error.FieldIssues = append(result.Error.FieldIssues,
				rekeyFieldIssue("detectionTargets", "INVALID_TARGET", result.Error))
			return result
		}
	}
	if update.CloseBehavior != nil {
		switch *update.CloseBehavior {
		case "", "tray", "quit":
		default:
			result := problemKey[WorkspaceSettings]("INVALID_INPUT", "err.settings.closeBehavior", nil)
			result.Error.FieldIssues = append(result.Error.FieldIssues,
				rekeyFieldIssue("closeBehavior", "OUT_OF_RANGE", result.Error))
			return result
		}
	}
	if update.Language != nil && !locales.ValidLanguage(*update.Language) {
		result := problemKey[WorkspaceSettings]("INVALID_INPUT", "err.settings.language", nil)
		result.Error.FieldIssues = append(result.Error.FieldIssues,
			rekeyFieldIssue("language", "OUT_OF_RANGE", result.Error))
		return result
	}
	var geoUpdate *generation.GeoSettings
	if update.Geo != nil {
		normalized, geoIssues := update.Geo.Validate()
		if len(geoIssues) > 0 {
			result := problemKey[WorkspaceSettings]("INVALID_INPUT", geoIssues[0].Key, geoIssues[0].Params)
			for _, issue := range geoIssues {
				code := "INVALID_URL"
				if issue.Field == "geo.mihomoGeoUpdateInterval" {
					code = "OUT_OF_RANGE"
				}
				result.Error.FieldIssues = append(result.Error.FieldIssues, FieldIssue{
					Path: issue.Field, Code: code, Message: locales.T(issue.Key, issue.Params),
					MessageKey: issue.Key, Params: issue.Params,
				})
			}
			return result
		}
		geoUpdate = &normalized
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.workspace.Settings(ctx)
	if err != nil {
		return problemKey[WorkspaceSettings]("WORKSPACE_UNAVAILABLE", "err.workspace.workspaceUnavailable3", nil)
	}
	if current.Revision != revision {
		return settingsConflict(current.Revision)
	}
	port := current.SubscriptionPort
	if update.SubscriptionPort != nil {
		port = *update.SubscriptionPort
		if port < 1024 || port > 65535 {
			result := problemKey[WorkspaceSettings]("INVALID_INPUT", "err.settings.subscriptionPort", nil)
			result.Error.FieldIssues = append(result.Error.FieldIssues,
				rekeyFieldIssue("subscriptionPort", "OUT_OF_RANGE", result.Error))
			return result
		}
	}
	runtime, err := loadRuntimeSettings(ctx, s.workspace)
	if err != nil {
		return problemKey[WorkspaceSettings]("WORKSPACE_UNAVAILABLE", "err.workspace.workspaceUnavailable4", nil)
	}
	disabled := update.RefreshMinutes == 0
	targetsChanged := update.DetectionTargets != nil || update.ActiveDetectionTargetID != nil
	if update.DetectionTargets != nil {
		active := ""
		if update.ActiveDetectionTargetID != nil {
			active = strings.TrimSpace(*update.ActiveDetectionTargetID)
		}
		if active == "" {
			active = targets[0].ID
		}
		if !hasDetectionTarget(targets, active) {
			result := problemKey[WorkspaceSettings]("INVALID_INPUT", "err.settings.detection.activeTarget", nil)
			result.Error.FieldIssues = append(result.Error.FieldIssues,
				rekeyFieldIssue("activeDetectionTargetId", "NOT_FOUND", result.Error))
			return result
		}
		runtime.setTargets(targets, active)
	} else if update.ActiveDetectionTargetID != nil {
		active := strings.TrimSpace(*update.ActiveDetectionTargetID)
		current := runtime.targets()
		if active == "" {
			active = current[0].ID
		}
		if !hasDetectionTarget(current, active) {
			result := problemKey[WorkspaceSettings]("INVALID_INPUT", "err.settings.detection.activeTarget", nil)
			result.Error.FieldIssues = append(result.Error.FieldIssues,
				rekeyFieldIssue("activeDetectionTargetId", "NOT_FOUND", result.Error))
			return result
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
	wasDisabled := runtime.AutoRefreshDisabled
	runtime.AutoRefreshDisabled = disabled
	if geoUpdate != nil {
		runtime.Geo = geoUpdate
	}
	var runtimePayload []byte
	if update.DetectionURL != nil || targetsChanged || update.CloseBehavior != nil || update.Language != nil || wasDisabled != disabled || geoUpdate != nil {
		runtimePayload, err = json.Marshal(runtime)
		defer clear(runtimePayload)
		if err != nil {
			return problemKey[WorkspaceSettings]("INTERNAL_ERROR", "err.workspace.internalError", nil)
		}
	}
	// The legacy workspace table enforces CHECK (refresh_minutes>=15). Turning
	// automatic refresh off is recorded in the encrypted runtime payload while
	// the column keeps a valid value.
	storedRefresh := update.RefreshMinutes
	if disabled {
		storedRefresh = current.RefreshMinutes
		if storedRefresh < 15 {
			storedRefresh = sqlite.DefaultRefreshMinutes
		}
	}
	nextRevision, err := s.workspace.UpdateSettings(ctx, sqlite.Settings{
		RefreshMinutes: storedRefresh, SubscriptionPort: port, Revision: revision, Runtime: runtimePayload,
	})
	if errors.Is(err, sqlite.ErrRevisionConflict) {
		current, _ := s.workspace.Settings(ctx)
		return settingsConflict(current.Revision)
	}
	if err != nil {
		return problemKey[WorkspaceSettings]("INTERNAL_ERROR", "err.workspace.internalError2", nil)
	}
	seq := strconv.FormatInt(nextRevision, 10)
	if port != current.SubscriptionPort && s.rebindDelivery != nil {
		s.rebindDelivery(port, seq)
	}
	if update.Language != nil {
		// Backend-rendered text (tray, native dialogs, problem messages) follows
		// the same locale the page renders, so both must switch together.
		locale := locales.Resolve(runtime.language())
		locales.SetActive(locale)
		go s.notifyLanguage(locale)
	}
	emitWorkspaceChange(seq)
	return success(settingsView(sqlite.Settings{RefreshMinutes: storedRefresh, SubscriptionPort: port, Revision: nextRevision}, runtime))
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
	go application.Get().Quit()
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
	if localSelectedPath(path) != nil || !strings.EqualFold(filepath.Ext(path), ".rlbk") {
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
	file, err := os.CreateTemp(filepath.Dir(path), ".relayloom-backup-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = s.workspace.Backup(ctx, file)
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	from, err := windows.UTF16PtrFromString(file.Name())
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
}

func (s *WorkspaceService) RestorePreview(ctx context.Context) Result[RestorePreview] {
	path, err := application.Get().Dialog.OpenFile().
		CanChooseFiles(true).CanChooseDirectories(false).AddFilter(locales.T("dialog.backup", nil), "*.rlbk").
		PromptForSingleSelection()
	if err != nil {
		return problemKey[RestorePreview]("FILE_DIALOG_FAILED", "err.workspace.fileDialogFailed2", nil)
	}
	if path == "" {
		return success(RestorePreview{Cancelled: true})
	}
	file, err := openSelectedFile(path)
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
		return problemKey[RestorePreview]("WORKSPACE_UNAVAILABLE", "err.workspace.workspaceUnavailable5", nil)
	}
	token, err := uuid.NewRandom()
	if err != nil {
		return problemKey[RestorePreview]("INTERNAL_ERROR", "err.workspace.internalError3", nil)
	}
	s.clearRestore()
	backup, err := s.workspace.PrepareRestore(ctx, file)
	if err != nil {
		return problemKey[RestorePreview]("BACKUP_INVALID", "err.workspace.backupInvalid2", nil)
	}
	expires := time.Now().Add(restoreLifetime)
	s.pending = &pendingRestore{backup: backup, token: token.String(), revision: settings.Revision, expires: expires}
	return success(RestorePreview{Token: s.pending.token, ExpiresAt: expires.UTC().Format(time.RFC3339)})
}

func (s *WorkspaceService) RestoreConfirm(ctx context.Context, confirmation RestoreConfirmation) Result[WorkspaceStatus] {
	s.mu.Lock()
	defer s.mu.Unlock()
	pending := s.pending
	if pending == nil || pending.token != confirmation.Token {
		return problemKey[WorkspaceStatus]("CONFIRMATION_REQUIRED", "err.workspace.confirmationRequired", nil)
	}
	defer s.clearRestore()
	settings, err := s.workspace.Settings(ctx)
	if err != nil {
		return problemKey[WorkspaceStatus]("WORKSPACE_UNAVAILABLE", "err.workspace.workspaceUnavailable6", nil)
	}
	if !time.Now().Before(pending.expires) || pending.revision != settings.Revision {
		return problemKey[WorkspaceStatus]("STALE_CONFIRMATION", "err.workspace.staleConfirmation", nil)
	}
	if err := s.workspace.ApplyRestore(ctx, pending.backup); err != nil {
		return problemKey[WorkspaceStatus]("RESTORE_FAILED", "err.workspace.restoreFailed", nil)
	}
	s.generation++
	if s.cancelConfigRefresh != nil {
		s.cancelConfigRefresh()
	}
	if s.interruptDetection != nil {
		s.interruptDetection(context.WithoutCancel(ctx))
	}
	restored, err := s.workspace.Settings(context.WithoutCancel(ctx))
	if err != nil {
		return problemKey[WorkspaceStatus]("WORKSPACE_UNAVAILABLE", "err.workspace.workspaceUnavailable7", nil)
	}
	seq := strconv.FormatInt(restored.Revision, 10)
	if s.rebindDelivery != nil {
		s.rebindDelivery(restored.SubscriptionPort, seq)
	}
	s.recordActivityKey("info", "system", "activity.workspace.restored", "activity.workspace.restoredDetail", nil)
	emitWorkspaceChange(seq)
	return success(WorkspaceStatus{State: "ready", ChangeSeq: seq})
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
