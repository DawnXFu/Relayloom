import { useState } from 'react';
import type { KeyboardEvent, ReactNode } from 'react';
import { Alert, App, Button, Input, InputNumber, Modal, Select, Space, Tooltip } from 'antd';
import { DeleteOutlined, RightOutlined } from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ConfigService, WorkspaceService } from '../../bindings/relayloom/internal/desktop';
import type {
  DetectionTarget, RestorePreview, SettingsUpdate, WorkspaceSettings,
} from '../../bindings/relayloom/internal/desktop/models';
import { RelayloomLogo } from '../../AppShell';
import { failureMessage, read } from '../../shared/api';
import { Pill } from '../../shared/CardList';
import { PageHeader } from '../../shared/PageHeader';
import { defaultDetectionTargets, draftChanged, validDetectionTargetName, validDetectionTargetUrl } from '../../shared/presentation';
import { DataState, DetailModal, Field, useAction, useDraftGuard, useWorkbench } from '../../shared/workbench';

const settingsKey = ['workspace', 'settings'] as const;
const deliveryKey = ['subscription', 'server'] as const;
const defaultDetectionUrl = 'https://www.gstatic.com/generate_204';

const refreshPresets = [
  { value: 0, label: '关闭' },
  { value: 60, label: '每 1 小时' },
  { value: 360, label: '每 6 小时' },
  { value: 720, label: '每 12 小时' },
  { value: 1440, label: '每 24 小时' },
];

function toDraft(settings: WorkspaceSettings): SettingsUpdate {
  const targets: DetectionTarget[] = (settings.detectionTargets ?? defaultDetectionTargets()).map((target, index) => ({
    id: target.id ?? `target-${index}`, name: target.name, url: target.url,
  }));
  return {
    refreshMinutes: settings.refreshMinutes,
    subscriptionPort: settings.subscriptionPort,
    expectedRevision: settings.revision,
    detectionUrl: settings.detectionUrl ?? defaultDetectionUrl,
    detectionTargets: targets,
    activeDetectionTargetId: settings.activeDetectionTargetId ?? targets[0]?.id,
    closeBehavior: settings.closeBehavior ?? 'tray',
  };
}

/** Draft holder for the settings form, lifted so the save bar can live in the page header. */
function useSettingsDraft(settings?: WorkspaceSettings) {
  const query = useQueryClient();
  const [draft, setDraft] = useState<SettingsUpdate>();
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>();
  const initial = settings && toDraft(settings);
  const value = draft ?? initial;
  const dirty = Boolean(draft && initial && draftChanged(initial, draft));
  function discard() { setDraft(undefined); setError(undefined); }
  async function save() {
    if (!draft || saving) return false;
    setSaving(true);
    setError(undefined);
    try {
      const saved = await read(WorkspaceService.UpdateSettings(draft));
      query.setQueryData(settingsKey, saved);
      setDraft(undefined);
      await query.invalidateQueries({ queryKey: ['subscription'] });
      return true;
    } catch (err) {
      setError(err);
      return false;
    } finally { setSaving(false); }
  }
  useDraftGuard(dirty, save, discard);
  return { value, dirty, saving, error, update: setDraft, discard, save };
}

/** Label-left / control-right row with a one-line subtitle under the title. */
function SettingRow({ label, description, onClick, danger, buttonRole = true, children }: {
  label: ReactNode; description?: string; onClick?: () => void; danger?: boolean; buttonRole?: boolean; children?: ReactNode;
}) {
  const content = <>
    <div className="setting-label">
      <span className="setting-title">{label}</span>
      {description && <span className="setting-desc">{description}</span>}
    </div>
    <div className="setting-control">{children}</div>
  </>;
  if (!onClick) return <div className={'setting-row' + (danger ? ' danger' : '')}>{content}</div>;
  const keyboard = buttonRole ? {
    role: 'button',
    tabIndex: 0,
    onKeyDown: (event: KeyboardEvent<HTMLDivElement>) => {
      if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); onClick(); }
    },
  } : {};
  return <div {...keyboard} className={'setting-row clickable' + (danger ? ' danger' : '')}
    onClick={onClick}>{content}</div>;
}

export function WorkspaceSettingsPanel() {
  const { modal, message } = App.useApp();
  const client = useQueryClient();
  const wb = useWorkbench();
  const action = useAction();
  const settings = useQuery({ queryKey: settingsKey, queryFn: () => read(WorkspaceService.GetSettings()) });
  const delivery = useQuery({ queryKey: deliveryKey, queryFn: () => read(ConfigService.GetSubscriptionServerStatus()) });
  const [preview, setPreview] = useState<RestorePreview>();
  const [notice, setNotice] = useState('');
  const [license, setLicense] = useState<string>();
  const [managingTargets, setManagingTargets] = useState(false);
  const draft = useSettingsDraft(settings.data);
  const value = draft.value;
  const quit = () => modal.confirm({
    title: '退出 Relayloom？', okText: '退出', okButtonProps: { danger: true },
    onOk: async () => { await read(WorkspaceService.RequestQuit()); },
  });
  const refreshPreset = value && refreshPresets.some((item) => item.value === value.refreshMinutes)
    ? value.refreshMinutes : 'custom';
  const targets = value?.detectionTargets ?? [];
  const activeTargetId = value?.activeDetectionTargetId ?? targets[0]?.id ?? '';
  async function saveTargets(next: DetectionTarget[], activeId: string) {
    if (!value) return;
    const saved = await read(WorkspaceService.UpdateSettings({
      ...value, detectionTargets: next, activeDetectionTargetId: activeId,
    }));
    client.setQueryData(settingsKey, saved);
    draft.discard();
    setManagingTargets(false);
    setNotice('延迟测试地址已保存。');
  }

  return <section className="page-grid settings-page">
    <PageHeader title="设置" actions={draft.dirty ? <>
      <Button disabled={draft.saving} onClick={draft.discard}>取消更改</Button>
      <Button type="primary" loading={draft.saving} onClick={() => void draft.save()}>保存设置</Button>
    </> : undefined} />
    {action.notice}
    {draft.error != null && <Alert showIcon type="error" title={failureMessage(draft.error)} />}
    {notice && <Alert showIcon type="success" title={notice} closable onClose={() => setNotice('')} />}
    <DataState error={settings.error} loading={settings.isPending}>
      {value && <div className="settings-grid">
        <section className="settings-card">
          <h2>常规</h2>
          <SettingRow label="关闭主窗口时" description="点击窗口右上角关闭按钮时的默认行为">
            <Select style={{ width: 180 }} value={value.closeBehavior ?? 'tray'}
              options={[{ value: 'tray', label: '最小化到系统托盘' }, { value: 'quit', label: '直接退出应用' }]}
              onChange={(next) => draft.update({ ...value, closeBehavior: next })} />
          </SettingRow>
        </section>

        <section className="settings-card">
          <h2>订阅与测速</h2>
          <SettingRow label="订阅自动刷新" description="定时拉取 URL 订阅的最新节点，可随时关闭">
            <Select style={{ width: 140 }} value={refreshPreset}
              options={[...refreshPresets, { value: 'custom', label: '自定义' }]}
              onChange={(next) => draft.update({
                ...value,
                refreshMinutes: next === 'custom' ? (value.refreshMinutes >= 15 ? value.refreshMinutes : 60) : Number(next),
              })} />
            {refreshPreset === 'custom' && <InputNumber min={15} max={2147483647} precision={0} suffix="分钟" style={{ width: 150 }}
              value={value.refreshMinutes >= 15 ? value.refreshMinutes : 60}
              onChange={(next) => { if (next !== null) draft.update({ ...value, refreshMinutes: next }); }} />}
          </SettingRow>
          <SettingRow label="本机订阅服务" description="仅监听 127.0.0.1，供本机代理客户端拉取已生成配置">
            {delivery.isPending ? <span className="setting-value muted">正在读取</span>
              : delivery.error ? <Pill tone="danger">读取失败</Pill> : <>
                <Pill tone={delivery.data?.state === 'enabled' ? 'success' : 'warn'}>
                  {delivery.data?.state === 'enabled' ? '监听中' : '不可用'}
                </Pill>
                <InputNumber min={1024} max={65535} precision={0} style={{ width: 110 }}
                  value={value.subscriptionPort}
                  onChange={(next) => { if (next !== null) draft.update({ ...value, subscriptionPort: next }); }} />
                <Button size="small" loading={action.busy} onClick={() => action.run(async () => {
                  const next = await read(ConfigService.RebindSubscriptionServer());
                  client.setQueryData(deliveryKey, next);
                })}>重新监听</Button>
              </>}
          </SettingRow>
          {delivery.data?.diagnostic && <div className="setting-note">
            <Alert showIcon type="warning" title={delivery.data.diagnostic.reason} />
          </div>}
          <SettingRow label="延迟测试" description="点击测速时访问的 HTTPS 目标地址">
            <Select style={{ width: 240 }} value={activeTargetId || undefined} aria-label="延迟测速目标"
              options={targets.map((target) => ({ value: target.id, label: target.name }))}
              optionRender={(option) => {
                const target = targets.find((item) => item.id === option.value);
                return <div className="target-option-main">
                  <span className="target-option-name">{target?.name ?? String(option.label)}</span>
                  {target && <span className="target-option-url">{target.url}</span>}
                </div>;
              }}
              onChange={(id) => {
                const next = targets.find((target) => target.id === id);
                draft.update({ ...value, activeDetectionTargetId: id, detectionUrl: next?.url ?? value.detectionUrl });
              }} />
            <Button onClick={() => setManagingTargets(true)}>管理</Button>
          </SettingRow>
        </section>

        <section className="settings-card">
          <h2>数据与备份</h2>
          <SettingRow label="工作区数据目录" description="配置、规则与加密凭据保存在本机应用数据目录"
            onClick={() => action.run(async () => { await read(WorkspaceService.OpenDataDir()); })}>
            <span className="setting-value muted">打开文件夹</span>
            <RightOutlined className="setting-chevron" />
          </SettingRow>
          <SettingRow label="备份工作区" description="导出全部来源、策略、配置与加密凭据（.rlbk）"
            onClick={() => action.run(async () => {
              const result = await read(WorkspaceService.Backup());
              if (!result.cancelled) setNotice('工作区备份已保存。');
            })}>
            <RightOutlined className="setting-chevron" />
          </SettingRow>
          <SettingRow label="从备份恢复" description="使用 .rlbk 备份文件替换当前工作区数据"
            onClick={() => wb.guard(() => action.run(async () => {
              const result = await read(WorkspaceService.RestorePreview());
              if (!result.cancelled && result.token) setPreview(result);
            }))}>
            <RightOutlined className="setting-chevron" />
          </SettingRow>
        </section>

        <section className="settings-card">
          <h2>关于 Relayloom</h2>
          <div className="about-row">
            <RelayloomLogo size={32} />
            <div className="about-text">
              <strong>Relayloom</strong>
              <span className="setting-desc">Windows x64 · 本地优先代理配置工作台</span>
            </div>
            <Button size="small" onClick={() => action.run(async () => {
              setLicense(await read(WorkspaceService.GetLicenseSummary()));
            })}>查看开源许可</Button>
          </div>
          <SettingRow label="退出 Relayloom" description="停止本机订阅监听、自动刷新与检测任务" danger buttonRole={false}
            onClick={() => wb.guard(quit)}>
            <Button danger size="small" onClick={(event) => { event.stopPropagation(); wb.guard(quit); }}>退出</Button>
          </SettingRow>
        </section>
      </div>}
    </DataState>
    {preview?.token && <DetailModal title="确认恢复工作区" okText="恢复工作区" initial={preview.token}
      close={() => setPreview(undefined)} save={async (token) => {
        await read(WorkspaceService.RestoreConfirm({ token }));
        await client.invalidateQueries();
        setNotice('工作区已恢复。');
      }}>{() => <Alert showIcon type="warning" title="所选备份将替换当前工作区的数据。"
        description={preview.expiresAt ? '确认有效至 ' + new Date(preview.expiresAt).toLocaleTimeString() : undefined} />}</DetailModal>}
    <Modal open={license != null} title="开源许可" footer={null} width={720} onCancel={() => setLicense(undefined)}
      afterOpenChange={(open) => { if (!open) setLicense(undefined); }}>
      <pre className="license-text">{license}</pre>
      <div className="license-actions">
        <Button size="small" onClick={() => {
          if (!license) return;
          void navigator.clipboard.writeText(license).then(
            () => { void message.success('许可文本已复制。'); },
            () => { void message.error('无法写入剪贴板。'); });
        }}>复制文本</Button>
      </div>
    </Modal>
    {managingTargets && <TargetManager initial={targets} activeId={activeTargetId}
      close={() => setManagingTargets(false)} save={saveTargets} />}
  </section>;
}

/** Modal editor for the selectable latency-test addresses. */
function TargetManager({ initial, activeId, close, save }: {
  initial: DetectionTarget[];
  activeId: string;
  close: () => void;
  save: (targets: DetectionTarget[], activeId: string) => Promise<void>;
}) {
  const [targets, setTargets] = useState<DetectionTarget[]>(initial);
  const [active, setActive] = useState(activeId || initial[0]?.id || '');
  const [name, setName] = useState('');
  const [url, setUrl] = useState('');
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const canRemove = targets.length > 1;

  function addTarget() {
    if (!validDetectionTargetName(name)) {
      setError('请填写名称，且不超过 48 个字符。');
      return;
    }
    if (!validDetectionTargetUrl(url)) {
      setError('请输入有效的 HTTPS 网址，且不能包含查询参数。');
      return;
    }
    const id = `custom-${crypto.randomUUID()}`;
    const next = [...targets, { id, name: name.trim(), url: url.trim() }];
    setTargets(next);
    setActive(id);
    setName('');
    setUrl('');
    setError(undefined);
  }
  function removeTarget(id: string) {
    if (!canRemove) return;
    const next = targets.filter((target) => target.id !== id);
    setTargets(next);
    if (active === id) setActive(next[0]?.id ?? '');
  }
  function restoreDefaults() {
    const missing = defaultDetectionTargets()
      .filter((preset) => !targets.some((target) => target.url === preset.url))
      .map((preset) => ({ id: preset.id ?? `default-${preset.url}`, name: preset.name, url: preset.url }));
    if (missing.length) setTargets([...targets, ...missing]);
  }
  async function commit() {
    if (busy) return;
    setBusy(true);
    setError(undefined);
    try {
      await save(targets, active || targets[0]?.id || '');
    } catch (err) {
      setError(failureMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return <Modal open centered width={560} title="管理延迟测试地址" destroyOnHidden
    mask={{ closable: false }} onCancel={() => { if (!busy) close(); }} keyboard={!busy}
    footer={<div className="target-manager-footer">
      <Button disabled={busy} onClick={restoreDefaults}>恢复默认</Button>
      <Space>
        <Button disabled={busy} onClick={close}>取消</Button>
        <Button type="primary" loading={busy} onClick={() => void commit()}>保存</Button>
      </Space>
    </div>}>
    <div className="editor-grid">
      {error && <Alert showIcon type="error" title={error} />}
      <div className="target-list">
        {!targets.length && <div className="target-empty">还没有测试地址，请至少添加一个。</div>}
        {targets.map((target) => <div key={target.id}
          className={'target-option' + (target.id === active ? ' active' : '')}
          role="button" tabIndex={0} onClick={() => setActive(target.id)}
          onKeyDown={(event) => {
            if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); setActive(target.id); }
          }}>
          <span className="target-check" aria-hidden="true">{target.id === active ? '●' : '○'}</span>
          <div className="target-option-main">
            <span className="target-option-name">{target.name}</span>
            <span className="target-option-url">{target.url}</span>
          </div>
          <Tooltip title={canRemove ? '移除' : '至少保留 1 个测试地址'}>
            <Button size="small" type="text" danger aria-label={`移除 ${target.name}`}
              disabled={!canRemove} icon={<DeleteOutlined />}
              onClick={(event) => { event.stopPropagation(); removeTarget(target.id); }} />
          </Tooltip>
        </div>)}
      </div>
      <div className="target-add">
        <Field label="名称"><Input value={name} placeholder="GitHub" onChange={(event) => setName(event.target.value)} /></Field>
        <Field label="网址"><Input value={url} spellCheck={false} placeholder="https://..."
          onChange={(event) => setUrl(event.target.value)} /></Field>
        <Button onClick={addTarget}>添加</Button>
      </div>
    </div>
  </Modal>;
}
