import { useState } from 'react';
import type { KeyboardEvent, ReactNode } from 'react';
import { App, Input, InputNumber, Select } from 'antd';
import { CheckOutlined, CopyOutlined, ReloadOutlined, RightOutlined } from '@ant-design/icons';
import type { DetectionTarget, SettingsUpdate } from '../../bindings/relayloom/internal/desktop/models';
import type { GeoSettings } from '../../bindings/relayloom/internal/application/generation/models';
import { defaultGeoSettings, geoURLIssue } from '../../shared/geo';
import { externalStatusKey, gatewayBaseUrl } from '../../shared/gatewayStatusModel';
import type { GatewayStatusView } from '../../shared/gatewayStatusModel';
import { resolveLanguage, t, useI18n } from '../../shared/i18n';
import type { MessageKey } from '../../shared/i18n';
import { SectionGroup } from '../../ui/patterns';
import { Button, IconButton, Notice, StatusPill, Switch } from '../../ui/primitives';
import type { StatusTone } from '../../ui/primitives';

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
export function GeneralSettingsSection({ value, update, children, after }: {
  value: SettingsUpdate;
  update: (next: SettingsUpdate) => void;
  children?: ReactNode;
  after?: ReactNode;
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
      {after}
    </SectionGroup>
  );
}

/**
 * What the gateway section renders: the derived view plus the read/action
 * state, so the section never reaches for a service itself.
 */
export type SubscriptionGatewayStatus = GatewayStatusView & {
  isPending: boolean;
  isFetching: boolean;
  error: unknown;
  busy: boolean;
  actionError: string | null;
  toggleExternalAccess: (enabled: boolean) => void;
  selectExternalHost: (host: string) => void;
  rebind: () => void;
  refresh: () => void;
};

/** Subscription refresh cadence, gateway binding and detection target. */
export function SubscriptionSettingsSection({ value, update, gateway, portChanged, saving, targets, activeTargetId, onManageTargets }: {
  value: SettingsUpdate;
  update: (next: SettingsUpdate) => void;
  gateway: SubscriptionGatewayStatus;
  portChanged: boolean;
  saving: boolean;
  targets: DetectionTarget[];
  activeTargetId: string;
  onManageTargets: () => void;
}) {
  const { message } = App.useApp();
  const [copiedLan, setCopiedLan] = useState(false);
  const refreshPreset = refreshPresets.some((item) => item.value === value.refreshMinutes)
    ? value.refreshMinutes : 'custom';
  const statusMatchesPort = !portChanged && gateway.port === value.subscriptionPort;
  const readFailed = gateway.error != null;
  const externalText = t(externalStatusKey(gateway, { isPending: gateway.isPending, readFailed }), {
    endpoint: gateway.endpointLabel,
  });
  const externalTone: StatusTone = gateway.isPending || readFailed
    ? 'neutral'
    : !gateway.listening
      ? 'warning'
      : gateway.fallbackToLoopback
        ? 'warning'
        : gateway.externalActual ? 'success' : 'neutral';
  const displayPort = gateway.port > 0 ? gateway.port : (value.subscriptionPort ?? 0);
  const selectedExternalHost = gateway.lanHost || gateway.desiredHost;
  const interfaceOptions = gateway.interfaces.map((iface) => ({
    value: iface.address,
    label: gatewayBaseUrl(iface.address, displayPort) || iface.address,
    adapterName: iface.name,
    unavailable: false,
  }));
  if (
    selectedExternalHost &&
    !interfaceOptions.some((item) => item.value === selectedExternalHost)
  ) {
    interfaceOptions.push({
      value: selectedExternalHost,
      label: t('settings.subscriptionExternal.unavailableOption', {
        address: gatewayBaseUrl(selectedExternalHost, displayPort) || selectedExternalHost,
      }),
      adapterName: '',
      unavailable: true,
    });
  }
  const copyableLanUrl = gateway.lanBaseUrl;

  async function handleCopyLanAddress() {
    if (!copyableLanUrl) return;
    try {
      await navigator.clipboard.writeText(copyableLanUrl);
      setCopiedLan(true);
      void message.success(t('settings.subscriptionExternal.copiedAddress', { address: copyableLanUrl }));
      setTimeout(() => setCopiedLan(false), 1600);
    } catch {
      void message.error(t('ui.address.copyFailed'));
    }
  }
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
        {gateway.isPending ? (
          <span className="setting-value muted">{t('app.loading')}</span>
        ) : readFailed ? (
          <StatusPill tone="error" text={t('settings.subscriptionServer.readFailed')} />
        ) : (
          <>
            {statusMatchesPort && <StatusPill
              tone={gateway.listening ? 'success' : 'warning'}
              text={gateway.listening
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
            <Button size="sm" loading={gateway.busy} disabled={portChanged || saving} onClick={() => { void gateway.rebind(); }}>
              {t('settings.subscriptionServer.rebind')}
            </Button>
          </>
        )}
      </SettingRow>
      {portChanged && <Notice tone="info" title={t('settings.subscriptionServer.savePort')} />}
      {statusMatchesPort && gateway.diagnostic && !gateway.fallbackToLoopback && (
        <Notice tone="warning" title={gateway.diagnostic.reason} description={gateway.diagnostic.action} />
      )}
      {/*
        External access is a machine-local, immediate choice: the gateway writes
        its own policy file and rebinds the socket, so this row is deliberately
        outside the draft/Save bar above it.
      */}
      <SettingRow
        label={t('settings.subscriptionExternal.label')}
        description={t('settings.subscriptionExternal.description')}
      >
        <StatusPill tone={externalTone} text={externalText} />
        <Switch
          checked={gateway.externalDesired}
          disabled={gateway.isPending || readFailed || gateway.busy || saving}
          loading={gateway.busy}
          ariaLabel={t('settings.subscriptionExternal.toggleAria')}
          onChange={(next) => { void gateway.toggleExternalAccess(next); }}
        />
      </SettingRow>
      {gateway.externalDesired && !gateway.isPending && !readFailed && (
        <SettingRow
          label={t('settings.subscriptionExternal.addressLabel')}
          description={t('settings.subscriptionExternal.addressDesc')}
        >
          <div className="setting-lan-address">
            <Select
              className="setting-lan-select"
              value={selectedExternalHost || undefined}
              placeholder={t('settings.subscriptionExternal.selectPlaceholder')}
              aria-label={t('settings.subscriptionExternal.selectAria')}
              disabled={gateway.busy || saving || interfaceOptions.length === 0}
              loading={gateway.busy}
              options={interfaceOptions.map((item) => ({
                value: item.value,
                label: item.label,
                disabled: item.unavailable,
              }))}
              optionRender={(option) => {
                const item = interfaceOptions.find((entry) => entry.value === option.value);
                return (
                  <div className="setting-lan-option">
                    <span className="setting-lan-option-url">{item?.label ?? String(option.label)}</span>
                    {item?.adapterName && <span className="setting-lan-option-name">{item.adapterName}</span>}
                  </div>
                );
              }}
              onChange={(next) => {
                if (next && next !== gateway.lanHost) void gateway.selectExternalHost(next);
              }}
            />
            <IconButton
              title={copiedLan ? t('ui.address.copied') : t('settings.subscriptionExternal.copyAddress')}
              icon={copiedLan ? <CheckOutlined /> : <CopyOutlined />}
              disabled={!copyableLanUrl || gateway.busy}
              onClick={() => { void handleCopyLanAddress(); }}
            />
            <IconButton
              title={t('settings.subscriptionExternal.refreshInterfaces')}
              icon={<ReloadOutlined spin={gateway.isFetching} />}
              disabled={gateway.busy || gateway.isFetching}
              onClick={() => { void gateway.refresh(); }}
            />
          </div>
        </SettingRow>
      )}
      {gateway.externalDesired && !gateway.isPending && !readFailed && gateway.interfaces.length === 0 && (
        <Notice tone="warning" title={t('settings.subscriptionExternal.noInterfaces')} />
      )}
      {gateway.actionError && <Notice tone="error" title={gateway.actionError} />}
      {gateway.fallbackToLoopback && gateway.interfaces.length > 0 && (
        <Notice
          tone="warning"
          title={t('settings.subscriptionExternal.fallback')}
          description={gateway.diagnostic?.reason}
        />
      )}
      {gateway.policyNotSaved && (
        <Notice tone="warning" title={t('settings.subscriptionExternal.policyNotSaved')} />
      )}
      {gateway.externalActual && (
        <Notice tone="info" title={t('settings.subscriptionExternal.externalHint')} />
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

/** Data-directory, backup, restore and system-trace cleanup actions. */
export function DataSettingsSection({ busy, onOpenDir, onBackup, onRestore, onCleanupTraces }: {
  busy: boolean;
  onOpenDir: () => void;
  onBackup: () => void;
  onRestore: () => void;
  onCleanupTraces: () => void;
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
      <SettingRow
        label={t('settings.desktop.cleanup.label')}
        description={t('settings.desktop.cleanup.description')}
        danger
        buttonRole={false}
        onClick={onCleanupTraces}
      >
        <Button
          variant="danger"
          size="sm"
          disabled={busy}
          onClick={(event) => {
            event.stopPropagation();
            onCleanupTraces();
          }}
        >
          {t('settings.desktop.cleanup.button')}
        </Button>
      </SettingRow>
    </SectionGroup>
  );
}
