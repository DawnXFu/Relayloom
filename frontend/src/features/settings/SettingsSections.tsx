import type { KeyboardEvent, ReactNode } from 'react';
import { Input, InputNumber, Select } from 'antd';
import { RightOutlined } from '@ant-design/icons';
import type { DetectionTarget, SettingsUpdate } from '../../bindings/relayloom/internal/desktop/models';
import type { GeoSettings } from '../../bindings/relayloom/internal/application/generation/models';
import { defaultGeoSettings, geoURLIssue } from '../../shared/geo';
import { resolveLanguage, t, useI18n } from '../../shared/i18n';
import type { MessageKey } from '../../shared/i18n';
import { SectionGroup } from '../../ui/patterns';
import { Button, Notice, StatusPill, Switch } from '../../ui/primitives';

export const refreshPresets: { value: number; label: MessageKey }[] = [
  { value: 0, label: 'settings.refresh.off' },
  { value: 60, label: 'settings.refresh.everyHour' },
  { value: 360, label: 'settings.refresh.every6Hours' },
  { value: 720, label: 'settings.refresh.every12Hours' },
  { value: 1440, label: 'settings.refresh.every24Hours' },
];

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

/** Label-left / control-right row with a one-line subtitle under the title. */
export function SettingRow({ label, description, onClick, danger, buttonRole = true, children }: {
  label: ReactNode; description?: string; onClick?: () => void; danger?: boolean; buttonRole?: boolean; children?: ReactNode;
}) {
  const content = (
    <>
      <div className="setting-label">
        <span className="setting-title">{label}</span>
        {description && <span className="setting-desc">{description}</span>}
      </div>
      <div className="setting-control">{children}</div>
    </>
  );
  if (!onClick) return <div className={'setting-row' + (danger ? ' danger' : '')}>{content}</div>;
  const keyboard = buttonRole ? {
    role: 'button',
    tabIndex: 0,
    onKeyDown: (event: KeyboardEvent<HTMLDivElement>) => {
      if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); onClick(); }
    },
  } : {};
  return (
    <div {...keyboard} className={'setting-row clickable' + (danger ? ' danger' : '')} onClick={onClick}>
      {content}
    </div>
  );
}

/** Language and close-behaviour preferences. */
export function GeneralSettingsSection({ value, update, children }: {
  value: SettingsUpdate;
  update: (next: SettingsUpdate) => void;
  children?: ReactNode;
}) {
  const { setLocale } = useI18n();
  return (
    <SectionGroup title={t('settings.general.title')} surface="card">
      {children}
      <SettingRow label={t('language.label')} description={t('language.description')}>
        <Select
          className="minw-180"
          value={value.language ?? 'auto'}
          options={[
            { value: 'auto', label: t('language.auto') },
            { value: 'zh-CN', label: t('language.zhCN') },
            { value: 'en-US', label: t('language.enUS') },
          ]}
          onChange={(next) => {
            setLocale(resolveLanguage(next));
            update({ ...value, language: next });
          }}
        />
      </SettingRow>
      <SettingRow label={t('settings.closeBehavior.label')} description={t('settings.closeBehavior.description')}>
        <Select
          className="minw-180"
          value={value.closeBehavior ?? 'tray'}
          options={[
            { value: 'tray', label: t('settings.closeBehavior.tray') },
            { value: 'quit', label: t('settings.closeBehavior.quit') },
          ]}
          onChange={(next) => update({ ...value, closeBehavior: next })}
        />
      </SettingRow>
    </SectionGroup>
  );
}

/** Subscription refresh cadence, subscription-server binding and detection target. */
export function SubscriptionSettingsSection({ value, update, delivery, actionBusy, portChanged, saving, onRebind, targets, activeTargetId, onManageTargets }: {
  value: SettingsUpdate;
  update: (next: SettingsUpdate) => void;
  delivery: {
    isPending: boolean;
    error: unknown;
    data?: { port?: number; state?: string; diagnostic?: { reason?: string } | null };
  };
  actionBusy: boolean;
  portChanged: boolean;
  saving: boolean;
  onRebind: () => void;
  targets: DetectionTarget[];
  activeTargetId: string;
  onManageTargets: () => void;
}) {
  const refreshPreset = refreshPresets.some((item) => item.value === value.refreshMinutes)
    ? value.refreshMinutes : 'custom';
  const statusMatchesPort = !portChanged && delivery.data?.port === value.subscriptionPort;
  return (
    <SectionGroup title={t('settings.subscription.title')} surface="card">
      <SettingRow label={t('settings.refresh.label')} description={t('settings.refresh.description')}>
        <Select
          className="minw-140"
          value={refreshPreset}
          options={[
            ...refreshPresets.map((item) => ({ value: item.value, label: t(item.label) })),
            { value: 'custom', label: t('settings.detection.customTarget') },
          ]}
          onChange={(next) => update({
            ...value,
            refreshMinutes: next === 'custom' ? (value.refreshMinutes >= 15 ? value.refreshMinutes : 60) : Number(next),
          })}
        />
        {refreshPreset === 'custom' && (
          <InputNumber
            min={15}
            max={2147483647}
            precision={0}
            suffix={t('settings.refresh.minutesUnit')}
            className="w-150"
            value={value.refreshMinutes >= 15 ? value.refreshMinutes : 60}
            onChange={(next) => { if (next !== null) update({ ...value, refreshMinutes: next }); }}
          />
        )}
      </SettingRow>
      <SettingRow label={t('settings.subscriptionServer.label')} description={t('settings.subscriptionServer.description')}>
        {delivery.isPending ? (
          <span className="setting-value muted">{t('app.loading')}</span>
        ) : delivery.error ? (
          <StatusPill tone="error" text={t('settings.subscriptionServer.readFailed')} />
        ) : (
          <>
            {statusMatchesPort && <StatusPill
              tone={delivery.data?.state === 'enabled' ? 'success' : 'warning'}
              text={delivery.data?.state === 'enabled'
                ? t('settings.subscriptionServer.listening')
                : t('settings.subscriptionServer.unavailable')}
            />}
            <InputNumber
              min={1024}
              max={65535}
              precision={0}
              className="w-110"
              disabled={saving}
              value={value.subscriptionPort}
              onChange={(next) => { if (next !== null) update({ ...value, subscriptionPort: next }); }}
            />
            <Button size="sm" loading={actionBusy} disabled={portChanged || saving} onClick={onRebind}>
              {t('settings.subscriptionServer.rebind')}
            </Button>
          </>
        )}
      </SettingRow>
      {portChanged && <Notice tone="info" title={t('settings.subscriptionServer.savePort')} />}
      {statusMatchesPort && delivery.data?.diagnostic && (
        <Notice tone="warning" title={delivery.data.diagnostic.reason} />
      )}
      <SettingRow label={t('settings.detection.label')} description={t('settings.detection.description')}>
        <Select
          className="setting-target-select"
          value={activeTargetId || undefined}
          aria-label={t('settings.detection.targetAria')}
          options={targets.map((target) => ({ value: target.id, label: target.name }))}
          optionRender={(option) => {
            const target = targets.find((item) => item.id === option.value);
            return (
              <div className="target-option-main">
                <span className="target-option-name">{target?.name ?? String(option.label)}</span>
                {target && <span className="target-option-url">{target.url}</span>}
              </div>
            );
          }}
          onChange={(id) => {
            const next = targets.find((target) => target.id === id);
            update({ ...value, activeDetectionTargetId: id, detectionUrl: next?.url ?? value.detectionUrl });
          }}
        />
        <Button onClick={onManageTargets}>{t('settings.detection.manage')}</Button>
      </SettingRow>
    </SectionGroup>
  );
}

/** Geo-file auto-update toggle, interval and source URLs. */
export function GeoSettingsSection({ geo, updateGeo }: {
  geo: GeoSettings;
  updateGeo: (patch: Partial<GeoSettings>) => void;
}) {
  return (
    <SectionGroup title={t('settings.geo.title')} surface="card">
      <Notice
        tone="info"
        title={t('settings.geo.notice.title')}
        description={t('settings.geo.notice.description')}
      />
      <SettingRow label={t('settings.geo.autoUpdate.label')} description={t('settings.geo.autoUpdate.description')}>
        <Switch checked={geo.mihomoGeoAutoUpdate} onChange={(next) => updateGeo({ mihomoGeoAutoUpdate: next })} />
      </SettingRow>
      <SettingRow label={t('settings.geo.interval.label')} description={t('settings.geo.interval.description')}>
        <InputNumber
          min={1}
          max={720}
          precision={0}
          suffix={t('settings.geo.hoursUnit')}
          className="w-140"
          value={geo.mihomoGeoUpdateInterval}
          onChange={(next) => { if (next !== null) updateGeo({ mihomoGeoUpdateInterval: next }); }}
        />
      </SettingRow>
      <div className="setting-subgroup">
        {geoURLFields.map((field) => {
        const issue = geoURLIssue(geo[field.key], field.template);
        return (
          <SettingRow key={field.key} label={t(field.label)} description={t(field.description)}>
            <div className="setting-field">
              <Input
                spellCheck={false}
                value={geo[field.key]}
                status={issue ? 'error' : undefined}
                placeholder={field.template ? 'https://.../{name}.srs' : 'https://...'}
                onChange={(event) => updateGeo({ [field.key]: event.target.value })}
              />
              {issue && <span className="setting-error">{issue}</span>}
            </div>
          </SettingRow>
        );
      })}
      </div>
      <div className="setting-note">
        <Button size="sm" onClick={() => updateGeo({ ...defaultGeoSettings })}>
          {t('settings.geo.restoreDefaults')}
        </Button>
      </div>
    </SectionGroup>
  );
}

/** Data-directory, backup and restore actions. */
export function DataSettingsSection({ busy, onOpenDir, onBackup, onRestore }: {
  busy: boolean;
  onOpenDir: () => void;
  onBackup: () => void;
  onRestore: () => void;
}) {
  return (
    <SectionGroup title={t('settings.data.title')} surface="card">
      <SettingRow label={t('settings.data.directory.label')} description={t('settings.data.directory.description')} onClick={onOpenDir}>
        <span className="setting-value muted">{t('settings.data.directory.open')}</span>
        <RightOutlined className="setting-chevron" />
      </SettingRow>
      <SettingRow label={t('settings.data.backup.label')} description={t('settings.data.backup.description')} onClick={onBackup}>
        <RightOutlined className="setting-chevron" />
      </SettingRow>
      <SettingRow label={t('settings.data.restore.label')} description={t('settings.data.restore.description')} onClick={onRestore}>
        <RightOutlined className="setting-chevron" />
      </SettingRow>
    </SectionGroup>
  );
}
