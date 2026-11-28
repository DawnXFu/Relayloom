import { useEffect, useState } from 'react';
import { Alert, Button, InputNumber, Modal, Space } from 'antd';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Events } from '@wailsio/runtime';
import { WorkspaceChanged } from '../../bindings/events';
import { WorkspaceService } from '../../bindings/relayloom/internal/desktop';
import type { Problem, Result, WorkspaceSettings } from '../../bindings/relayloom/internal/desktop/models';

const workspaceKey = ['workspace'] as const;
const settingsKey = [...workspaceKey, 'settings'] as const;

function unwrap<T>(value: Result<T>): T {
  if (value.ok && value.data !== undefined && value.data !== null) return value.data;
  throw new WorkspaceProblem(value.error);
}

class WorkspaceProblem extends Error {
  constructor(problem?: Problem | null) {
    super(problem?.message ?? '工作区请求失败。');
  }
}

function messageFor(error: unknown) {
  return error instanceof WorkspaceProblem ? error.message : '无法连接工作区，请重新读取。';
}

export function WorkspaceSettingsPanel() {
  const client = useQueryClient();
  const settings = useQuery({
    queryKey: settingsKey,
    queryFn: async () => unwrap(await WorkspaceService.GetSettings()),
  });
  const [draft, setDraft] = useState<WorkspaceSettings>();
  const [confirmation, setConfirmation] = useState<string>();
  const [notice, setNotice] = useState('');

  useEffect(() => Events.On(WorkspaceChanged, () => {
    void client.invalidateQueries({ queryKey: workspaceKey });
  }), [client]);

  const save = useMutation({
    mutationFn: async (value: WorkspaceSettings) => unwrap(await WorkspaceService.UpdateSettings({
      refreshMinutes: value.refreshMinutes,
      expectedRevision: value.revision,
    })),
    onSuccess: (value) => {
      client.setQueryData(settingsKey, value);
      setDraft(undefined);
      setNotice('设置已保存。');
    },
  });
  const backup = useMutation({
    mutationFn: async () => unwrap(await WorkspaceService.Backup()),
    onSuccess: (value) => {
      if (!value.cancelled) setNotice('备份已保存。');
    },
  });
  const preview = useMutation({
    mutationFn: async () => unwrap(await WorkspaceService.RestorePreview()),
    onSuccess: (value) => setConfirmation(value.token),
  });
  const restore = useMutation({
    mutationFn: async (token: string) => unwrap(await WorkspaceService.RestoreConfirm({ token })),
    onSettled: () => setConfirmation(undefined),
    onSuccess: async () => {
      setDraft(undefined);
      setNotice('工作区已恢复。');
      await client.invalidateQueries();
    },
  });
  const current = draft ?? settings.data;
  const error = save.error ?? backup.error ?? preview.error ?? restore.error ?? settings.error;
  const busy = save.isPending || backup.isPending || preview.isPending || restore.isPending;
  const resetFeedback = () => {
    save.reset();
    backup.reset();
    preview.reset();
    restore.reset();
    setNotice('');
  };

  return (
    <section aria-labelledby="workspace-settings-title">
      <h2 id="workspace-settings-title">工作区设置</h2>
      <Space orientation="vertical" size="middle">
        {error && <Alert type="error" title={messageFor(error)} />}
        {notice && <Alert type="success" title={notice} />}
        {settings.isError && <Button onClick={() => void settings.refetch()}>重新读取</Button>}
        {current && (
          <Space wrap>
            <label htmlFor="workspace-refresh-minutes">默认刷新间隔（分钟）</label>
            <InputNumber
              id="workspace-refresh-minutes" min={15} max={2147483647} precision={0}
              value={current.refreshMinutes} disabled={busy}
              onChange={(value) => { if (value !== null) setDraft({ ...current, refreshMinutes: value }); }}
            />
            <Button type="primary" disabled={busy || !draft} onClick={() => {
              if (draft) { resetFeedback(); save.mutate(draft); }
            }}>保存设置</Button>
            <Button disabled={busy || !draft} onClick={() => {
              resetFeedback();
              setDraft(undefined);
              void settings.refetch();
            }}>放弃更改</Button>
          </Space>
        )}
        <Space wrap>
          <Button disabled={busy} onClick={() => { resetFeedback(); backup.mutate(); }}>备份工作区</Button>
          <Button disabled={busy} onClick={() => { resetFeedback(); preview.mutate(); }}>选择备份以恢复</Button>
        </Space>
      </Space>
      <Modal
        title="恢复工作区"
        open={Boolean(confirmation)}
        okText="确认恢复"
        cancelText="取消"
        confirmLoading={restore.isPending}
        onOk={() => { if (confirmation) restore.mutate(confirmation); }}
        onCancel={() => { if (!restore.isPending) setConfirmation(undefined); }}
      >
        <p>恢复会用所选备份替换当前工作区的数据。继续前请保存需要保留的工作区备份。</p>
      </Modal>
    </section>
  );
}
