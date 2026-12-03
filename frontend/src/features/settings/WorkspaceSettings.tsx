import { useState } from 'react';
import type { KeyboardEvent, ReactNode } from 'react';
import { Alert, App, Button, Input, InputNumber, Modal, Select, Space, Switch, Tooltip } from 'antd';
import { DeleteOutlined, RightOutlined } from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ConfigService, WorkspaceService } from '../../bindings/relayloom/internal/desktop';
import type {
  DetectionTarget, RestorePreview, SettingsUpdate, WorkspaceSettings,
} from '../../bindings/relayloom/internal/desktop/models';
import type { GeoSettings } from '../../bindings/relayloom/internal/application/generation/models';
import { RelayloomLogo } from '../../AppShell';
import { failureMessage, read } from '../../shared/api';
import { Pill } from '../../shared/CardList';
import { defaultGeoSettings, geoSettingsIssue, geoURLIssue } from '../../shared/geo';
import { PageHeader } from '../../shared/PageHeader';
import { defaultDetectionTargets, draftChanged, validDetectionTargetName, validDetectionTargetUrl } from '../../shared/presentation';
import { DataState, DetailModal, Field, useAction, useDraftGuard, useWorkbench } from '../../shared/workbench';
import { isLocale, resolveLanguage, t, useI18n } from '../../shared/i18n';
import type { MessageKey } from '../../shared/i18n';
import { KernelManagerCard } from './KernelManagerCard';

const settingsKey = ['workspace', 'settings'] as const;
const deliveryKey = ['subscription', 'server'] as const;
const defaultDetectionUrl = 'https://www.gstatic.com/generate_204';

const refreshPresets: { value: number; label: MessageKey }[] = [
  { value: 0, label: 'settings.refresh.off' },
  { value: 60, label: 'settings.refresh.everyHour' },
  { value: 360, label: 'settings.refresh.every6Hours' },
  { value: 720, label: 'settings.refresh.every12Hours' },
  { value: 1440, label: 'settings.refresh.every24Hours' },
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
    language: settings.language ?? 'auto',
    geo: settings.geo ?? defaultGeoSettings,
  };
}

type GeoURLKey = 'mihomoGeoIpUrl' | 'mihomoGeoSiteUrl' | 'mihomoMmdbUrl' | 'mihomoAsnUrl'
  | 'singboxGeoSiteTemplate' | 'singboxGeoIpTemplate';

const geoURLFields: { key: GeoURLKey; label: MessageKey; description: MessageKey; template?: boolean }[] = [
  { key: 'mihomoGeoIpUrl', label: 'settings.geo.field.mihomoGeoIp.label', description: 'settings.geo.field.mihomoGeoIp.description' },
  { key: 'mihomoGeoSiteUrl', label: 'settings.geo.field.mihomoGeoSite.label', description: 'settings.geo.field.mihomoGeoSite.description' },
  { key: 'mihomoMmdbUrl', label: 'settings.geo.field.mihomoMmdb.label', description: 'settings.geo.field.mihomoMmdb.description' },
  { key: 'mihomoAsnUrl', label: 'settings.geo.field.mihomoAsn.label', description: 'settings.geo.field.mihomoAsn.description' },
  { key: 'singboxGeoSiteTemplate', label: 'settings.geo.field.singboxGeoSite.label', description: 'settings.geo.template.description', template: true },
  { key: 'singboxGeoIpTemplate', label: 'settings.geo.field.singboxGeoIp.label', description: 'settings.geo.template.description', template: true },
];

/** Draft holder for the settings form, lifted so the save bar can live in the page header. */
function useSettingsDraft(settings?: WorkspaceSettings) {
  const query = useQueryClient();
  const { setLocale } = useI18n();
  const [draft, setDraft] = useState<SettingsUpdate>();
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>();
  const initial = settings && toDraft(settings);
  const value = draft ?? initial;
  const dirty = Boolean(draft && initial && draftChanged(initial, draft));
  function discard() {
    setDraft(undefined);
    setError(undefined);
    // A language picked in the form previews immediately; discarding must put
    // the saved preference back, not leave the preview active.
    const saved = settings?.effectiveLanguage;
    setLocale(isLocale(saved) ? saved : resolveLanguage(settings?.language));
  }
  async function save() {
    if (!draft || saving) return false;
    const geoIssue = draft.geo ? geoSettingsIssue(draft.geo) : '';
    if (geoIssue) { setError(new Error(geoIssue)); return false; }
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
  const { setLocale } = useI18n();
  const value = draft.value;
  const quit = () => modal.confirm({
    title: t('settings.quit.title'), okText: t('settings.quit.button'), okButtonProps: { danger: true },
    onOk: async () => { await read(WorkspaceService.RequestQuit()); },
  });
  const refreshPreset = value && refreshPresets.some((item) => item.value === value.refreshMinutes)
    ? value.refreshMinutes : 'custom';
  const targets = value?.detectionTargets ?? [];
  const activeTargetId = value?.activeDetectionTargetId ?? targets[0]?.id ?? '';
  const geoValue = value?.geo ?? defaultGeoSettings;
  function updateGeo(patch: Partial<GeoSettings>) {
    if (value) draft.update({ ...value, geo: { ...geoValue, ...patch } });
  }
  function updateGeoURL(key: GeoURLKey, next: string) {
    if (value) draft.update({ ...value, geo: { ...geoValue, [key]: next } as GeoSettings });
  }
  async function saveTargets(next: DetectionTarget[], activeId: string) {
    if (!value) return;
    const saved = await read(WorkspaceService.UpdateSettings({
      ...value, detectionTargets: next, activeDetectionTargetId: activeId,
    }));
    client.setQueryData(settingsKey, saved);
    draft.discard();
    setManagingTargets(false);
    setNotice(t('settings.detection.saved'));
  }

  return <section className="page-grid settings-page">
    <PageHeader title={t('nav.settings')} actions={draft.dirty ? <>
      <Button disabled={draft.saving} onClick={draft.discard}>{t('settings.actions.discard')}</Button>
      <Button type="primary" loading={draft.saving} onClick={() => void draft.save()}>{t('settings.actions.save')}</Button>
    </> : undefined} />
    {action.notice}
    {draft.error != null && <Alert showIcon type="error" title={failureMessage(draft.error)} />}
    {notice && <Alert showIcon type="success" title={notice} closable onClose={() => setNotice('')} />}
    <DataState error={settings.error} loading={settings.isPending}>
      {value && <div className="settings-grid">
        <section className="settings-card">
          <h2>{t('settings.general.title')}</h2>
          <SettingRow label={t('language.label')} description={t('language.description')}>
            <Select style={{ minWidth: 180 }} value={value.language ?? 'auto'}
              getPopupContainer={(trigger) => trigger?.parentElement ?? document.body}
              options={[
                { value: 'auto', label: t('language.auto') },
                { value: 'zh-CN', label: t('language.zhCN') },
                { value: 'en-US', label: t('language.enUS') },
              ]}
              onChange={(next) => {
                setLocale(resolveLanguage(next));
                draft.update({ ...value, language: next });
              }} />
          </SettingRow>
          <SettingRow label={t('settings.closeBehavior.label')} description={t('settings.closeBehavior.description')}>
            <Select style={{ minWidth: 180 }} value={value.closeBehavior ?? 'tray'}
              getPopupContainer={(trigger) => trigger?.parentElement ?? document.body}
              options={[{ value: 'tray', label: t('settings.closeBehavior.tray') }, { value: 'quit', label: t('settings.closeBehavior.quit') }]}
              onChange={(next) => draft.update({ ...value, closeBehavior: next })} />
          </SettingRow>
        </section>

        <KernelManagerCard />

        <section className="settings-card">
          <h2>{t('settings.subscription.title')}</h2>
          <SettingRow label={t('settings.refresh.label')} description={t('settings.refresh.description')}>
            <Select style={{ minWidth: 140 }} value={refreshPreset}
              getPopupContainer={(trigger) => trigger?.parentElement ?? document.body}
              options={[...refreshPresets.map((item) => ({ value: item.value, label: t(item.label) })), { value: 'custom', label: t('settings.detection.customTarget') }]}
              onChange={(next) => draft.update({
                ...value,
                refreshMinutes: next === 'custom' ? (value.refreshMinutes >= 15 ? value.refreshMinutes : 60) : Number(next),
              })} />
            {refreshPreset === 'custom' && <InputNumber min={15} max={2147483647} precision={0} suffix={t('settings.refresh.minutesUnit')} style={{ width: 150 }}
              value={value.refreshMinutes >= 15 ? value.refreshMinutes : 60}
              onChange={(next) => { if (next !== null) draft.update({ ...value, refreshMinutes: next }); }} />}
          </SettingRow>
          <SettingRow label={t('settings.subscriptionServer.label')} description={t('settings.subscriptionServer.description')}>
            {delivery.isPending ? <span className="setting-value muted">{t('app.loading')}</span>
              : delivery.error ? <Pill tone="danger">{t('settings.subscriptionServer.readFailed')}</Pill> : <>
                <Pill tone={delivery.data?.state === 'enabled' ? 'success' : 'warn'}>
                  {delivery.data?.state === 'enabled' ? t('settings.subscriptionServer.listening') : t('settings.subscriptionServer.unavailable')}
                </Pill>
                <InputNumber min={1024} max={65535} precision={0} style={{ width: 110 }}
                  value={value.subscriptionPort}
                  onChange={(next) => { if (next !== null) draft.update({ ...value, subscriptionPort: next }); }} />
                <Button size="small" loading={action.busy} onClick={() => action.run(async () => {
                  const next = await read(ConfigService.RebindSubscriptionServer());
                  client.setQueryData(deliveryKey, next);
                })}>{t('settings.subscriptionServer.rebind')}</Button>
              </>}
          </SettingRow>
          {delivery.data?.diagnostic && <div className="setting-note">
            <Alert showIcon type="warning" title={delivery.data.diagnostic.reason} />
          </div>}
          <SettingRow label={t('settings.detection.label')} description={t('settings.detection.description')}>
            <Select style={{ width: 240 }} value={activeTargetId || undefined} aria-label={t('settings.detection.targetAria')}
              getPopupContainer={(trigger) => trigger?.parentElement ?? document.body}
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
            <Button onClick={() => setManagingTargets(true)}>{t('settings.detection.manage')}</Button>
          </SettingRow>
        </section>

        <section className="settings-card">
          <h2>{t('settings.geo.title')}</h2>
          <div className="setting-note">
            <Alert showIcon type="info" title={t('settings.geo.notice.title')}
              description={t('settings.geo.notice.description')} />
          </div>
          <SettingRow label={t('settings.geo.autoUpdate.label')} description={t('settings.geo.autoUpdate.description')}>
            <Switch checked={geoValue.mihomoGeoAutoUpdate}
              onChange={(next) => updateGeo({ mihomoGeoAutoUpdate: next })} />
          </SettingRow>
          <SettingRow label={t('settings.geo.interval.label')} description={t('settings.geo.interval.description')}>
            <InputNumber min={1} max={720} precision={0} suffix={t('settings.geo.hoursUnit')} style={{ width: 140 }}
              value={geoValue.mihomoGeoUpdateInterval}
              onChange={(next) => { if (next !== null) updateGeo({ mihomoGeoUpdateInterval: next }); }} />
          </SettingRow>
          {geoURLFields.map((field) => {
            const issue = geoURLIssue(geoValue[field.key], field.template);
            return <SettingRow key={field.key} label={t(field.label)} description={t(field.description)}>
              <div className="setting-field">
                <Input spellCheck={false} value={geoValue[field.key]} status={issue ? 'error' : undefined}
                  placeholder={field.template ? 'https://.../{name}.srs' : 'https://...'}
                  onChange={(event) => updateGeoURL(field.key, event.target.value)} />
                {issue && <span className="setting-error">{issue}</span>}
              </div>
            </SettingRow>;
          })}
          <div className="setting-note">
            <Button size="small" onClick={() => draft.update({ ...value, geo: { ...defaultGeoSettings } })}>
              {t('settings.geo.restoreDefaults')}
            </Button>
          </div>
        </section>

        <section className="settings-card">
          <h2>{t('settings.data.title')}</h2>
          <SettingRow label={t('settings.data.directory.label')} description={t('settings.data.directory.description')}
            onClick={() => action.run(async () => { await read(WorkspaceService.OpenDataDir()); })}>
            <span className="setting-value muted">{t('settings.data.directory.open')}</span>
            <RightOutlined className="setting-chevron" />
          </SettingRow>
          <SettingRow label={t('settings.data.backup.label')} description={t('settings.data.backup.description')}
            onClick={() => action.run(async () => {
              const result = await read(WorkspaceService.Backup());
              if (!result.cancelled) setNotice(t('settings.data.backup.saved'));
            })}>
            <RightOutlined className="setting-chevron" />
          </SettingRow>
          <SettingRow label={t('settings.data.restore.label')} description={t('settings.data.restore.description')}
            onClick={() => wb.guard(() => action.run(async () => {
              const result = await read(WorkspaceService.RestorePreview());
              if (!result.cancelled && result.token) setPreview(result);
            }))}>
            <RightOutlined className="setting-chevron" />
          </SettingRow>
        </section>

        <section className="settings-card">
          <h2>{t('settings.about.title')}</h2>
          <div className="about-row">
            <RelayloomLogo size={32} />
            <div className="about-text">
              <strong>Relayloom</strong>
              <span className="setting-desc">{t('settings.about.tagline')}</span>
            </div>
            <Button size="small" onClick={() => action.run(async () => {
              setLicense(await read(WorkspaceService.GetLicenseSummary()));
            })}>{t('settings.about.license.view')}</Button>
          </div>
          <SettingRow label={t('tray.quit')} description={t('settings.quit.description')} danger buttonRole={false}
            onClick={() => wb.guard(quit)}>
            <Button danger size="small" onClick={(event) => { event.stopPropagation(); wb.guard(quit); }}>{t('settings.quit.button')}</Button>
          </SettingRow>
        </section>
      </div>}
    </DataState>
    {preview?.token && <DetailModal title={t('settings.data.restore.title')} okText={t('settings.data.restore.confirm')} initial={preview.token}
      close={() => setPreview(undefined)} save={async (token) => {
        await read(WorkspaceService.RestoreConfirm({ token }));
        await client.invalidateQueries();
        setNotice(t('settings.data.restore.done'));
      }}>{() => <Alert showIcon type="warning" title={t('settings.data.restore.warning')}
        description={preview.expiresAt ? t('settings.data.restore.expires', { time: new Date(preview.expiresAt).toLocaleTimeString() }) : undefined} />}</DetailModal>}
    <Modal open={license != null} title={t('settings.about.license.title')} footer={null} width={720} onCancel={() => setLicense(undefined)}
      afterOpenChange={(open) => { if (!open) setLicense(undefined); }}>
      <pre className="license-text">{license}</pre>
      <div className="license-actions">
        <Button size="small" onClick={() => {
          if (!license) return;
          void navigator.clipboard.writeText(license).then(
            () => { void message.success(t('settings.about.license.copied')); },
            () => { void message.error(t('settings.about.license.copyFailed')); });
        }}>{t('settings.about.license.copy')}</Button>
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
      setError(t('cfg.detection.nameInvalid'));
      return;
    }
    if (!validDetectionTargetUrl(url)) {
      setError(t('cfg.detection.urlInvalid'));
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

  return <Modal open centered width={560} title={t('settings.detection.manager.title')} destroyOnHidden
    mask={{ closable: false }} onCancel={() => { if (!busy) close(); }} keyboard={!busy}
    footer={<div className="target-manager-footer">
      <Button disabled={busy} onClick={restoreDefaults}>{t('settings.detection.manager.restoreDefaults')}</Button>
      <Space>
        <Button disabled={busy} onClick={close}>{t('common.cancel')}</Button>
        <Button type="primary" loading={busy} onClick={() => void commit()}>{t('common.save')}</Button>
      </Space>
    </div>}>
    <div className="editor-grid">
      {error && <Alert showIcon type="error" title={error} />}
      <div className="target-list">
        {!targets.length && <div className="target-empty">{t('settings.detection.manager.empty')}</div>}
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
          <Tooltip title={canRemove ? t('common.remove') : t('settings.detection.manager.keepOne')}>
            <Button size="small" type="text" danger aria-label={t('settings.detection.manager.removeAria', { name: target.name })}
              disabled={!canRemove} icon={<DeleteOutlined />}
              onClick={(event) => { event.stopPropagation(); removeTarget(target.id); }} />
          </Tooltip>
        </div>)}
      </div>
      <div className="target-add">
        <Field label={t('settings.detection.manager.name')}><Input value={name} placeholder="GitHub" onChange={(event) => setName(event.target.value)} /></Field>
        <Field label={t('settings.detection.manager.url')}><Input value={url} spellCheck={false} placeholder="https://..."
          onChange={(event) => setUrl(event.target.value)} /></Field>
        <Button onClick={addTarget}>{t('common.add')}</Button>
      </div>
    </div>
  </Modal>;
}
