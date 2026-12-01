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

	"relayloom/internal/domain/detection"
	"relayloom/internal/infrastructure/sqlite"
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
	CloseBehavior           string            `json:"closeBehavior"`
}

type SettingsUpdate struct {
	RefreshMinutes          int                `json:"refreshMinutes"`
	SubscriptionPort        *int               `json:"subscriptionPort,omitempty"`
	ExpectedRevision        string             `json:"expectedRevision"`
	DetectionURL            *string            `json:"detectionUrl,omitempty"`
	DetectionTargets        *[]DetectionTarget `json:"detectionTargets,omitempty"`
	ActiveDetectionTargetID *string            `json:"activeDetectionTargetId,omitempty"`
	CloseBehavior           *string            `json:"closeBehavior,omitempty"`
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
	workspace          *sqlite.Workspace
	dataDir            string
	activity           activityBuffer
	mu                 sync.Mutex
	pending            *pendingRestore
	generation         uint64
	rebindDelivery     func(port int, seq string)
	autoDetection      func(context.Context, string, sourceIdentityDelta)
	interruptDetection func(context.Context)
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
		return problem[WorkspaceSettings]("WORKSPACE_UNAVAILABLE", "无法读取工作区设置。")
	}
	runtime, err := loadRuntimeSettings(ctx, s.workspace)
	if err != nil {
		return problem[WorkspaceSettings]("WORKSPACE_UNAVAILABLE", "无法读取运行配置。")
	}
	return success(settingsView(settings, runtime))
}

func (s *WorkspaceService) UpdateSettings(ctx context.Context, update SettingsUpdate) Result[WorkspaceSettings] {
	revision, err := strconv.ParseInt(update.ExpectedRevision, 10, 64)
	if err != nil || revision < 0 || strconv.FormatInt(revision, 10) != update.ExpectedRevision {
		return problem[WorkspaceSettings]("INVALID_INPUT", "设置版本无效，请重新读取。")
	}
	if update.RefreshMinutes != 0 && (update.RefreshMinutes < 15 || update.RefreshMinutes > 1<<31-1) {
		result := problem[WorkspaceSettings]("INVALID_INPUT", "刷新间隔可设为 0（关闭）或不少于 15 分钟的整数。")
		result.Error.FieldIssues = append(result.Error.FieldIssues, FieldIssue{
			Path: "refreshMinutes", Code: "OUT_OF_RANGE", Message: result.Error.Message,
		})
		return result
	}
	if update.DetectionURL != nil {
		raw := strings.TrimSpace(*update.DetectionURL)
		if raw != "" && !detection.ValidTCPURL(raw) {
			result := problem[WorkspaceSettings]("INVALID_INPUT", "延迟测试地址必须是 HTTPS 链接（本机回环可使用 HTTP），且不能包含查询参数。")
			result.Error.FieldIssues = append(result.Error.FieldIssues, FieldIssue{
				Path: "detectionUrl", Code: "INVALID_URL", Message: result.Error.Message,
			})
			return result
		}
	}
	var targets []DetectionTarget
	if update.DetectionTargets != nil {
		message := ""
		targets, message = normalizeDetectionTargets(*update.DetectionTargets)
		if message != "" {
			result := problem[WorkspaceSettings]("INVALID_INPUT", message)
			result.Error.FieldIssues = append(result.Error.FieldIssues, FieldIssue{
				Path: "detectionTargets", Code: "INVALID_TARGET", Message: message,
			})
			return result
		}
	}
	if update.CloseBehavior != nil {
		switch *update.CloseBehavior {
		case "", "tray", "quit":
		default:
			result := problem[WorkspaceSettings]("INVALID_INPUT", "关闭主窗口时的行为无效。")
			result.Error.FieldIssues = append(result.Error.FieldIssues, FieldIssue{
				Path: "closeBehavior", Code: "OUT_OF_RANGE", Message: result.Error.Message,
			})
			return result
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.workspace.Settings(ctx)
	if err != nil {
		return problem[WorkspaceSettings]("WORKSPACE_UNAVAILABLE", "无法读取工作区设置。")
	}
	if current.Revision != revision {
		return settingsConflict(current.Revision)
	}
	port := current.SubscriptionPort
	if update.SubscriptionPort != nil {
		port = *update.SubscriptionPort
		if port < 1024 || port > 65535 {
			result := problem[WorkspaceSettings]("INVALID_INPUT", "订阅端口必须在 1024 到 65535 之间。")
			result.Error.FieldIssues = append(result.Error.FieldIssues, FieldIssue{Path: "subscriptionPort", Code: "OUT_OF_RANGE", Message: result.Error.Message})
			return result
		}
	}
	runtime, err := loadRuntimeSettings(ctx, s.workspace)
	if err != nil {
		return problem[WorkspaceSettings]("WORKSPACE_UNAVAILABLE", "无法读取运行配置。")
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
			result := problem[WorkspaceSettings]("INVALID_INPUT", "当前测速目标已不在列表中，请重新选择。")
			result.Error.FieldIssues = append(result.Error.FieldIssues, FieldIssue{
				Path: "activeDetectionTargetId", Code: "NOT_FOUND", Message: result.Error.Message,
			})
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
			result := problem[WorkspaceSettings]("INVALID_INPUT", "当前测速目标已不在列表中，请重新选择。")
			result.Error.FieldIssues = append(result.Error.FieldIssues, FieldIssue{
				Path: "activeDetectionTargetId", Code: "NOT_FOUND", Message: result.Error.Message,
			})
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
	wasDisabled := runtime.AutoRefreshDisabled
	runtime.AutoRefreshDisabled = disabled
	var runtimePayload []byte
	if update.DetectionURL != nil || targetsChanged || update.CloseBehavior != nil || wasDisabled != disabled {
		runtimePayload, err = json.Marshal(runtime)
		defer clear(runtimePayload)
		if err != nil {
			return problem[WorkspaceSettings]("INTERNAL_ERROR", "无法保存运行配置。")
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
		return problem[WorkspaceSettings]("INTERNAL_ERROR", "无法保存工作区设置。")
	}
	seq := strconv.FormatInt(nextRevision, 10)
	if port != current.SubscriptionPort && s.rebindDelivery != nil {
		s.rebindDelivery(port, seq)
	}
	emitWorkspaceChange(seq)
	return success(settingsView(sqlite.Settings{RefreshMinutes: storedRefresh, SubscriptionPort: port, Revision: nextRevision}, runtime))
}

func settingsConflict(revision int64) Result[WorkspaceSettings] {
	result := problem[WorkspaceSettings]("REVISION_CONFLICT", "设置已更新，请重新读取后保存。")
	result.Error.CurrentRevision = strconv.FormatInt(revision, 10)
	return result
}

func (s *WorkspaceService) RequestQuit() Result[bool] {
	go application.Get().Quit()
	return success(true)
}

func (s *WorkspaceService) Backup(ctx context.Context) Result[FileAction] {
	path, err := application.Get().Dialog.SaveFile().
		SetFilename("Relayloom.rlbk").AddFilter("Relayloom Backup", "*.rlbk").
		PromptForSingleSelection()
	if err != nil {
		return problem[FileAction]("FILE_DIALOG_FAILED", "无法选择备份位置。")
	}
	if path == "" {
		return success(FileAction{Cancelled: true})
	}
	if localSelectedPath(path) != nil || !strings.EqualFold(filepath.Ext(path), ".rlbk") {
		return problem[FileAction]("INVALID_INPUT", "请选择本地 .rlbk 备份文件。")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writeBackup(ctx, path); err != nil {
		return problem[FileAction]("BACKUP_FAILED", "无法创建备份，请选择可写位置和新文件名。")
	}
	s.recordActivity("info", "system", "工作区备份已创建", "备份文件已写入所选位置。", "", "")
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
		CanChooseFiles(true).CanChooseDirectories(false).AddFilter("Relayloom Backup", "*.rlbk").
		PromptForSingleSelection()
	if err != nil {
		return problem[RestorePreview]("FILE_DIALOG_FAILED", "无法选择备份文件。")
	}
	if path == "" {
		return success(RestorePreview{Cancelled: true})
	}
	file, err := openSelectedFile(path)
	if err != nil {
		return problem[RestorePreview]("BACKUP_INVALID", "无法读取备份文件。")
	}
	defer file.Close()
	return s.prepareRestore(ctx, file)
}

func (s *WorkspaceService) prepareRestore(ctx context.Context, file *os.File) Result[RestorePreview] {
	s.mu.Lock()
	defer s.mu.Unlock()
	settings, err := s.workspace.Settings(ctx)
	if err != nil {
		return problem[RestorePreview]("WORKSPACE_UNAVAILABLE", "无法读取当前工作区。")
	}
	token, err := uuid.NewRandom()
	if err != nil {
		return problem[RestorePreview]("INTERNAL_ERROR", "无法创建恢复确认。")
	}
	s.clearRestore()
	backup, err := s.workspace.PrepareRestore(ctx, file)
	if err != nil {
		return problem[RestorePreview]("BACKUP_INVALID", "备份损坏、格式不支持或密钥无法在本机解封。")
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
		return problem[WorkspaceStatus]("CONFIRMATION_REQUIRED", "请先预览要恢复的备份。")
	}
	defer s.clearRestore()
	settings, err := s.workspace.Settings(ctx)
	if err != nil {
		return problem[WorkspaceStatus]("WORKSPACE_UNAVAILABLE", "无法读取当前工作区。")
	}
	if !time.Now().Before(pending.expires) || pending.revision != settings.Revision {
		return problem[WorkspaceStatus]("STALE_CONFIRMATION", "工作区已更改或确认已过期，请重新预览。")
	}
	if err := s.workspace.ApplyRestore(ctx, pending.backup); err != nil {
		return problem[WorkspaceStatus]("RESTORE_FAILED", "无法恢复工作区，请重新打开应用以确认当前数据。")
	}
	s.generation++
	if s.interruptDetection != nil {
		s.interruptDetection(context.WithoutCancel(ctx))
	}
	restored, err := s.workspace.Settings(context.WithoutCancel(ctx))
	if err != nil {
		return problem[WorkspaceStatus]("WORKSPACE_UNAVAILABLE", "恢复后无法读取工作区状态。")
	}
	seq := strconv.FormatInt(restored.Revision, 10)
	if s.rebindDelivery != nil {
		s.rebindDelivery(restored.SubscriptionPort, seq)
	}
	s.recordActivity("info", "system", "工作区已恢复", "已从备份恢复工作区并重新加载设置。", "", "")
	emitWorkspaceChange(seq)
	return success(WorkspaceStatus{State: "ready", ChangeSeq: seq})
}

func (s *WorkspaceService) ServiceShutdown() error {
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
