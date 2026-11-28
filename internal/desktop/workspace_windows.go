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

type Capabilities struct {
	WorkspaceBackup bool `json:"workspaceBackup"`
}

type WorkspaceSettings struct {
	RefreshMinutes             int                  `json:"refreshMinutes"`
	SubscriptionPort           int                  `json:"subscriptionPort"`
	Revision                   string               `json:"revision"`
	Mihomo                     KernelStatus         `json:"mihomo"`
	SingBox                    KernelStatus         `json:"singBox"`
	DetectionEndpoints         []detection.Endpoint `json:"detectionEndpoints"`
	DefaultDetectionEndpointID string               `json:"defaultDetectionEndpointId"`
}

type SettingsUpdate struct {
	RefreshMinutes             int                   `json:"refreshMinutes"`
	SubscriptionPort           *int                  `json:"subscriptionPort,omitempty"`
	ExpectedRevision           string                `json:"expectedRevision"`
	Mihomo                     *KernelUpdate         `json:"mihomo,omitempty"`
	SingBox                    *KernelUpdate         `json:"singBox,omitempty"`
	DetectionEndpoints         *[]detection.Endpoint `json:"detectionEndpoints,omitempty"`
	DefaultDetectionEndpointID *string               `json:"defaultDetectionEndpointId,omitempty"`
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
	mu                 sync.Mutex
	pending            *pendingRestore
	generation         uint64
	rebindDelivery     func(port int, seq string)
	autoDetection      func(context.Context, string, sourceIdentityDelta)
	interruptDetection func(context.Context)
}

func NewWorkspaceService(workspace *sqlite.Workspace) *WorkspaceService {
	return &WorkspaceService{workspace: workspace}
}

func (s *WorkspaceService) GetStatus(ctx context.Context) Result[WorkspaceStatus] {
	s.mu.Lock()
	defer s.mu.Unlock()
	settings, err := s.workspace.Settings(ctx)
	if err != nil {
		return problem[WorkspaceStatus]("WORKSPACE_UNAVAILABLE", "无法读取工作区状态。")
	}
	return success(WorkspaceStatus{State: "ready", ChangeSeq: strconv.FormatInt(settings.Revision, 10)})
}

func (s *WorkspaceService) GetCapabilities() Result[Capabilities] {
	return success(Capabilities{WorkspaceBackup: true})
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
	if update.RefreshMinutes < 15 || update.RefreshMinutes > 1<<31-1 {
		result := problem[WorkspaceSettings]("INVALID_INPUT", "刷新间隔必须为至少 15 分钟的整数。")
		result.Error.FieldIssues = append(result.Error.FieldIssues, FieldIssue{
			Path: "refreshMinutes", Code: "OUT_OF_RANGE", Message: result.Error.Message,
		})
		return result
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.workspace.Settings(ctx)
	if err != nil {
		return problem[WorkspaceSettings]("WORKSPACE_UNAVAILABLE", "无法读取工作区设置。")
	}
	runtime, err := loadRuntimeSettings(ctx, s.workspace)
	if err != nil {
		return problem[WorkspaceSettings]("WORKSPACE_UNAVAILABLE", "无法读取运行配置。")
	}
	var runtimePayload []byte
	if update.Mihomo != nil || update.SingBox != nil || update.DetectionEndpoints != nil || update.DefaultDetectionEndpointID != nil {
		if !applyRuntimeUpdate(update, &runtime) {
			return problem[WorkspaceSettings]("INVALID_INPUT", "请检查内核本机路径、批准摘要及检测端点。")
		}
		runtimePayload, err = json.Marshal(runtime)
		defer clear(runtimePayload)
		if err != nil {
			return problem[WorkspaceSettings]("INTERNAL_ERROR", "无法保存运行配置。")
		}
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
	nextRevision, err := s.workspace.UpdateSettings(ctx, sqlite.Settings{
		RefreshMinutes: update.RefreshMinutes, SubscriptionPort: port, Revision: revision, Runtime: runtimePayload,
	})
	if errors.Is(err, sqlite.ErrRevisionConflict) {
		result := problem[WorkspaceSettings]("REVISION_CONFLICT", "设置已更新，请重新读取后保存。")
		if current, err := s.workspace.Settings(ctx); err == nil {
			result.Error.CurrentRevision = strconv.FormatInt(current.Revision, 10)
		}
		return result
	}
	if err != nil {
		return problem[WorkspaceSettings]("INTERNAL_ERROR", "无法保存工作区设置。")
	}
	seq := strconv.FormatInt(nextRevision, 10)
	if port != current.SubscriptionPort && s.rebindDelivery != nil {
		s.rebindDelivery(port, seq)
	}
	emitWorkspaceChange(seq)
	return success(settingsView(sqlite.Settings{RefreshMinutes: update.RefreshMinutes, SubscriptionPort: port, Revision: nextRevision}, runtime))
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
