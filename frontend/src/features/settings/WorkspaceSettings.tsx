import { useState } from 'react';
import { Alert, App, Button, Input, InputNumber, Select, Space, Tag } from 'antd';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ConfigService, WorkspaceService } from '../../bindings/relayloom/internal/desktop';
import type { KernelStatus, KernelUpdate, RestorePreview, SettingsUpdate, WorkspaceSettings } from '../../bindings/relayloom/internal/desktop/models';
import type { Endpoint } from '../../bindings/relayloom/internal/domain/detection/models';
import { failureMessage, read } from '../../shared/api';
import { PageHeader } from '../../shared/PageHeader';
import { diagnosticLabel, draftChanged } from '../../shared/presentation';
import { DataState, DetailModal, Field, useAction, useDraftGuard, useWorkbench } from '../../shared/workbench';

const settingsKey = ['workspace', 'settings'] as const;
const deliveryKey = ['subscription', 'server'] as const;

export function WorkspaceSettingsPanel() {
  const { modal } = App.useApp();
  const client = useQueryClient();
  const wb = useWorkbench();
  const action = useAction();
  const settings = useQuery({ queryKey: settingsKey, queryFn: () => read(WorkspaceService.GetSettings()) });
  const delivery = useQuery({ queryKey: deliveryKey, queryFn: () => read(ConfigService.GetSubscriptionServerStatus()) });
  const [preview, setPreview] = useState<RestorePreview>();
  const [kernel, setKernel] = useState(false);
  const [verified, setVerified] = useState<{ revision: string; state: string }>();
  const status = settings.data?.singBox;
  const state = verified && verified.revision === settings.data?.revision ? verified.state : status?.state ?? '';
  const [notice, setNotice] = useState('');

  return <section className="page-grid">
    <PageHeader title="设置" />
    {action.notice}
    {notice && <Alert showIcon type="success" title={notice} closable onClose={() => setNotice('')} />}
    <DataState error={settings.error} loading={settings.isPending}>
      {settings.data && <SettingsForm settings={settings.data} />}
      <section className="form-card">
        <div className="section-toolbar"><h2>本机订阅</h2>
          <Button loading={action.busy} onClick={() => action.run(async () => {
            const status = await read(ConfigService.RebindSubscriptionServer());
            client.setQueryData(deliveryKey, status);
          })}>重新监听</Button></div>
        <DataState error={delivery.error} loading={delivery.isPending}>
          <Space wrap>
            <Tag color={delivery.data?.state === 'enabled' ? 'success' : 'warning'}>
              {delivery.data?.state === 'enabled' ? '监听中' : '监听不可用'}
            </Tag>
            <span>127.0.0.1:{delivery.data?.port}</span>
          </Space>
          {delivery.data?.diagnostic && <Alert showIcon type="warning" title={delivery.data.diagnostic.reason} />}
        </DataState>
      </section>
      <section className="form-card">
        <h2>检测内核（sing-box）</h2>
        <p className="muted">用于工作台内主动检测节点延迟与连通性（配置生成不依赖内核）。随包已内置可核验的 sing-box 内核，可直接点击核验或检测；如需替换为自定义版本，可手动选择 .exe 并配置放行摘要。</p>
        <div className="editor-row">
          <Space wrap>
            {status?.filename && <span>{status.filename}</span>}
            {status?.approvals?.map((a) => <Tag key={a.sha256 + '/' + a.version}>v{a.version}</Tag>)}
            <Tag color={state === 'verified' ? 'success' : state === 'configured' ? 'default' : 'warning'}>
              {state === 'verified' ? '摘要与版本已核验' : state === 'configured' ? '已配置 · 待核验' : diagnosticLabel(state)}
            </Tag>
          </Space>
          <Space wrap>
            <Button size="small" disabled={!status || action.busy} onClick={() => wb.guard(() => setKernel(true))}>配置</Button>
            <Button size="small" disabled={action.busy || !status?.approvals?.length} onClick={() => action.run(async () => {
              const revision = settings.data!.revision;
              const result = await read(WorkspaceService.VerifyKernel());
              setVerified({ revision, state: result.state });
            })}>核验已配置内核</Button>
          </Space>
        </div>
      </section>
    </DataState>
    <section className="form-card">
      <h2>工作区数据</h2>
      <Space wrap>
        <Button disabled={action.busy} onClick={() => action.run(async () => {
          const result = await read(WorkspaceService.Backup());
          if (!result.cancelled) setNotice('工作区备份已保存。');
        })}>备份工作区</Button>
        <Button disabled={action.busy} onClick={() => wb.guard(() => action.run(async () => {
          const result = await read(WorkspaceService.RestorePreview());
          if (!result.cancelled && result.token) setPreview(result);
        }))}>选择备份以恢复</Button>
      </Space>
    </section>
    <section className="form-card">
      <h2>应用运行</h2>
      <p className="muted">关闭窗口后会继续在托盘运行。退出应用会停止本机订阅、刷新、生成和检测任务。</p>
      <Space><Button danger onClick={() => wb.guard(() => modal.confirm({
        title: '退出 Relayloom？', okText: '退出', okButtonProps: { danger: true },
        onOk: async () => { await read(WorkspaceService.RequestQuit()); },
      }))}>退出 Relayloom</Button></Space>
    </section>
    {preview?.token && <DetailModal title="确认恢复工作区" okText="恢复工作区" initial={preview.token}
      close={() => setPreview(undefined)} save={async (token) => {
        await read(WorkspaceService.RestoreConfirm({ token }));
        setVerified(undefined);
        await client.invalidateQueries();
        setNotice('工作区已恢复。');
      }}>{() => <Alert showIcon type="warning" title="所选备份将替换当前工作区的数据。"
        description={preview.expiresAt ? '确认有效至 ' + new Date(preview.expiresAt).toLocaleTimeString() : undefined} />}</DetailModal>}
    {kernel && settings.data && <KernelEditor settings={settings.data} status={settings.data.singBox}
      close={() => setKernel(false)} saved={() => setVerified(undefined)} />}
  </section>;
}

function SettingsForm({ settings }: { settings: WorkspaceSettings }) {
  const query = useQueryClient();
  const wb = useWorkbench();
  const [draft, setDraft] = useState<SettingsUpdate>();
  const [error, setError] = useState<unknown>();
  const [saving, setSaving] = useState(false);
  const initial: SettingsUpdate = {
    refreshMinutes: settings.refreshMinutes,
    subscriptionPort: settings.subscriptionPort,
    expectedRevision: settings.revision,
    detectionEndpoints: (settings.detectionEndpoints ?? []).filter((e) => e.id !== 'default'),
    defaultDetectionEndpointId: settings.defaultDetectionEndpointId,
  };
  const value = draft ?? initial;
  const endpoints = value.detectionEndpoints ?? [];
  const dirty = Boolean(draft && draftChanged(initial, draft));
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
  function updateEndpoint(index: number, update: Partial<Endpoint>) {
    setDraft({ ...value, detectionEndpoints: endpoints.map((endpoint, i) => i === index ? { ...endpoint, ...update } : endpoint) });
  }
  return <section className="form-card">
    <h2>通用与检测</h2>
    <div className="field-columns">
      <Field label="默认刷新间隔（分钟）"><InputNumber min={15} max={2147483647} precision={0}
        value={value.refreshMinutes} onChange={(v) => { if (v !== null) setDraft({ ...value, refreshMinutes: v }); }} /></Field>
      <Field label="本机订阅端口"><InputNumber min={1024} max={65535} precision={0}
        value={value.subscriptionPort} onChange={(v) => { if (v !== null) setDraft({ ...value, subscriptionPort: v }); }} /></Field>
    </div>
    <div className="section-toolbar"><strong>检测端点</strong>
      <Button disabled={endpoints.length >= 16} onClick={() => setDraft({ ...value, detectionEndpoints: [...endpoints, { id: crypto.randomUUID(), name: '', tcpUrl: '', udpAddress: '' }] })}>添加检测端点</Button></div>
    {endpoints.map((endpoint, i) => <div key={endpoint.id} className="panel editor-grid">
      <div className="field-columns">
        <Field label="名称"><Input value={endpoint.name} onChange={(e) => updateEndpoint(i, { name: e.target.value })} /></Field>
        <Field label="TCP 检测 URL"><Input value={endpoint.tcpUrl ?? ''} placeholder="https://example.invalid/"
          onChange={(e) => updateEndpoint(i, { tcpUrl: e.target.value })} /></Field>
        <Field label="UDP 检测地址"><Input value={endpoint.udpAddress ?? ''} placeholder="127.0.0.1:53"
          onChange={(e) => updateEndpoint(i, { udpAddress: e.target.value })} /></Field>
      </div>
      <Space><Button size="small" onClick={() => setDraft({ ...value, detectionEndpoints: endpoints.filter((e) => e.id !== endpoint.id),
        defaultDetectionEndpointId: value.defaultDetectionEndpointId === endpoint.id ? 'default' : value.defaultDetectionEndpointId })}>移除端点</Button></Space>
    </div>)}
    <Field label="默认检测端点"><Select value={value.defaultDetectionEndpointId}
      options={[{ value: 'default', label: '默认连通性检测（gstatic 204）' }, ...endpoints.map((e) => ({ value: e.id, label: e.name || '未命名端点' }))]}
      onChange={(id) => setDraft({ ...value, defaultDetectionEndpointId: id })} /></Field>
    {error != null && <Alert showIcon type="error" title={failureMessage(error)} />}
    <Space><Button type="primary" disabled={!dirty} loading={saving} onClick={() => void save()}>保存设置</Button>
      <Button disabled={!dirty || saving} onClick={() => wb.guard(discard)}>取消编辑</Button></Space>
  </section>;
}

function KernelEditor({ settings, status, close, saved }: {
  settings: WorkspaceSettings; status: KernelStatus; close: () => void; saved: () => void;
}) {
  const client = useQueryClient();
  const picker = useAction();
  const initial: Omit<KernelUpdate, 'approvals'> & { approvals: NonNullable<KernelUpdate['approvals']> } = { keepPath: Boolean(status.filename), approvals: status.approvals ?? [] };
  return <DetailModal title="配置 sing-box" initial={initial} close={close}
    save={async (value) => {
      const response = await read(WorkspaceService.UpdateSettings({
        refreshMinutes: settings.refreshMinutes, expectedRevision: settings.revision, singBox: value,
      }));
      client.setQueryData(settingsKey, response);
      saved();
    }}>{(value, update) => <>
    {picker.notice}
    <div className="field">
      <span>本机可执行文件</span>
      <Space wrap>
        <span>{value.fileHandle ? '已选择 .exe 文件' : value.keepPath ? status.filename : '尚未选择文件'}</span>
        <Button loading={picker.busy} onClick={() => picker.run(async () => {
          const picked = await read(WorkspaceService.PickKernelFile());
          if (!picked.cancelled && picked.handle) update({ ...value, fileHandle: picked.handle, keepPath: false });
        })}>选择 .exe</Button>
        <Button disabled={!value.keepPath && !value.fileHandle} onClick={() => update({ keepPath: false, approvals: [] })}>清除配置</Button>
      </Space>
    </div>
    <div className="section-toolbar"><strong>允许列表</strong>
      <Space>{value.approvals.length > 0 && <Button onClick={() => update({ ...value, approvals: [] })}>清空允许项</Button>}
        <Button disabled={value.approvals.length >= 32} onClick={() => update({ ...value, approvals: [...value.approvals, { sha256: '', version: '' }] })}>添加允许项</Button></Space></div>
    {value.approvals.map((approval, index) => <div className="field-columns" key={index}>
      <Field label="SHA-256"><Input value={approval.sha256} maxLength={64}
        onChange={(e) => update({ ...value, approvals: value.approvals.map((a, i) => i === index ? { ...a, sha256: e.target.value.trim() } : a) })} /></Field>
      <Field label="版本"><Input value={approval.version}
        onChange={(e) => update({ ...value, approvals: value.approvals.map((a, i) => i === index ? { ...a, version: e.target.value.trim() } : a) })} /></Field>
      <Button onClick={() => update({ ...value, approvals: value.approvals.filter((_, i) => i !== index) })}>移除允许项</Button>
    </div>)}
  </>}</DetailModal>;
}
