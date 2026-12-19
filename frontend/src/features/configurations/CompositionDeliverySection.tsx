import { useEffect, useState } from 'react';
import { App, Checkbox, Select, Space, Tooltip } from 'antd';
import { CheckOutlined, CopyOutlined, ReloadOutlined } from '@ant-design/icons';
import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { ConfigService } from '../../bindings/relayloom/internal/desktop';
import type { Configuration, Target } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { useResourceNames } from '../../shared/catalog';
import {
  canCopySubscriptionLANURL,
  canCopySubscriptionPath,
  gatewayBaseUrl,
  resolveEffectiveCopyMode,
  resolveSubscriptionCopyState,
  useGatewayStatus,
} from '../../shared/useGatewayStatus';
import type { CopyAddressMode, GatewayStatus } from '../../shared/useGatewayStatus';
import { t } from '../../shared/i18nCore';
import { queryKeys, queryScope, invalidateScopes } from '../../shared/queryKeys';
import { useAction, useWorkbench } from '../../shared/workbench';
import { ConfirmImpactModal, DataState, SectionGroup } from '../../ui/patterns';
import type { ConfirmCard } from '../../ui/patterns';
import { Button, IconButton, Notice, Pill } from '../../ui/primitives';
import { capabilityLabel, clientApps, clientName, clientsForFormat } from './deliveryClients';
import { ClientAppIcon } from './presentation/ClientAppIcon';
import { buildDeliveryTargetView, buildDiagnosticView } from './presentation/configurationViewModels';
import type { DiagnosticLike } from './presentation/configurationViewModels';
import { DeliveryTargetCard } from './presentation/DeliveryTargetCard';
import { DiagnosticRow } from './presentation/DiagnosticRow';
import { TargetBadgeFormats } from './targetFormats';

/**
 * Delivery (artifact/subscription) section: one row per target plus any
 * diagnostics that no target has claimed yet.
 */
export function CompositionDeliverySection({
  cfg,
  view,
  remote,
  changed,
  busy,
  diagnostics,
  onTargetsChange,
  onDiscard,
  onSave,
}: {
  cfg: Configuration;
  view: Configuration;
  remote: boolean;
  changed: boolean;
  busy: boolean;
  diagnostics: DiagnosticLike[];
  onTargetsChange: (formats: string[]) => void;
  onDiscard: () => void;
  onSave: () => void;
  onGenerate?: () => void;
}) {
  const wb = useWorkbench();
  const names = useResourceNames();
  const { message } = App.useApp();
  // The gateway snapshot decides whether a phone on the LAN can reach this
  // machine, and which concrete IPv4 interface is bound for full LAN links.
  const gateway = useGatewayStatus();
  const [copyMode, setCopyMode] = useState<CopyAddressMode>('lan');
  const [copiedFormat, setCopiedFormat] = useState<string>();
  // When external access or the bound NIC changes (including from Settings or
  // the Tray), default back to LAN mode so the newly chosen NIC is immediately
  // reflected in the copied links.
  useEffect(() => {
    setCopyMode('lan');
  }, [gateway.externalActual, gateway.lanHost]);

  const effectiveCopyMode = resolveEffectiveCopyMode(copyMode, gateway);
  const useLanAddress = effectiveCopyMode === 'lan';
  const showEndpointSwitcher = gateway.externalDesired;
  const selectedNicHost = gateway.lanHost || gateway.desiredHost;
  const nicOptions = gateway.interfaces.map((iface) => ({
    value: iface.address,
    label: gatewayBaseUrl(iface.address, gateway.port) || iface.address,
    adapterName: iface.name,
    unavailable: false,
  }));
  if (selectedNicHost && !nicOptions.some((item) => item.value === selectedNicHost)) {
    nicOptions.push({
      value: selectedNicHost,
      label: t('settings.subscriptionExternal.unavailableOption', {
        address: gatewayBaseUrl(selectedNicHost, gateway.port) || selectedNicHost,
      }),
      adapterName: '',
      unavailable: true,
    });
  }
  const action = useAction(
    queryScope.configurations, queryScope.artifact, queryScope.subscription, queryScope.ruleSets,
  );
  const targets = cfg.targets ?? [];
  const subQueries = useQueries({
    queries: targets.map((target) => ({
      queryKey: queryKeys.subscription(target.id),
      queryFn: () => read(ConfigService.GetSubscriptionStatus({ id: target.id })),
    })),
  });
  const subEnabledByTargetId = new Map<string, boolean>();
  targets.forEach((target, idx) => {
    subEnabledByTargetId.set(target.id, subQueries[idx]?.data?.state === 'enabled');
  });
  const targetByFormat = new Map(targets.map((target) => [target.format, target]));
  // Selection follows the draft so a toggle is visible before it is saved; the
  // subscription state only exists once the target has been persisted.
  const selectedFormats = (view.targets ?? []).map((target) => target.format);
  /**
   * One tile per delivery format, always all of them: the shelf is both the
   * format picker and the subscription state readout, so an undelivered client
   * still has to be visible as something you can turn on. Formats map to client
   * entries many-to-one (Hiddify and Shadowrocket share the URI format), which
   * is why a tile carries a list of icons rather than one.
   */
  const formatTiles = Object.keys(TargetBadgeFormats).map((format) => {
    const clients = clientsForFormat(format);
    const target = targetByFormat.get(format);
    return {
      format,
      clients,
      label: clients.map(clientName).join(' / '),
      // One line per client: joining them read as a single phrase and repeated
      // the shared suffix ("All OS · App-managed routing · iOS · App-managed routing").
      apps: clients.map(clientApps),
      appsText: clients.map(clientApps).join(' · '),
      capability: clients[0]?.capability,
      targetId: target?.id,
      selected: selectedFormats.includes(format),
      enabled: target ? (subEnabledByTargetId.get(target.id) ?? false) : false,
    };
  });

  async function handleQuickCopy(targetId: string, enabled: boolean, label: string) {
    if (!enabled) {
      void message.info(t('cfg.client.copyNeedEnableDetail'));
      return;
    }
    try {
      const url = useLanAddress
        ? await read(ConfigService.GetSubscriptionLANURL({ id: targetId }))
        : await read(ConfigService.GetSubscriptionURL({ id: targetId }));
      await navigator.clipboard.writeText(url);
      setCopiedFormat(targetId);
      void message.success(t('cfg.client.copied', { client: label }));
      setTimeout(() => {
        setCopiedFormat((current) => (current === targetId ? undefined : current));
      }, 1600);
    } catch {
      void message.error(t('ui.address.copyFailed'));
    }
  }

  function toggleFormat(format: string) {
    onTargetsChange(selectedFormats.includes(format)
      ? selectedFormats.filter((item) => item !== format)
      : [...selectedFormats, format]);
  }

  const targetIds = new Set(targets.map((item) => item.id));
  const unattached = diagnostics
    .filter((item) => !item.targetId || !targetIds.has(item.targetId))
    .map((item) => buildDiagnosticView(item, names, cfg.id));

  return (
    <SectionGroup
      title={t('cfg.detail.delivery.title')}
      description={t('cfg.detail.delivery.desc')}
      actions={
        remote ? (
          <Button
            variant="primary"
            size="sm"
            icon={<ReloadOutlined />}
            loading={action.busy}
            disabled={changed || busy}
            onClick={() => action.run(async () => {
              await read(ConfigService.RefreshConfiguration({ configId: cfg.id }));
            })}
          >
            {t('cfg.config.action.refreshUpstream')}
          </Button>
        ) : undefined
      }
    >
      {action.notice}
      {changed && (
        <div className="rl-delivery-formats-bar">
          <span className="rl-delivery-formats-label">
            {t('cfg.detail.edit.targetsPending')}
          </span>
          <Space size={6} className="rl-delivery-formats-actions">
            <Button size="sm" disabled={busy} onClick={onDiscard}>
              {t('cfg.detail.edit.discard')}
            </Button>
            <Button variant="primary" size="sm" loading={busy} onClick={onSave}>
              {t('cfg.detail.edit.applyTargets')}
            </Button>
          </Space>
        </div>
      )}

      {showEndpointSwitcher && (
        <div className="rl-delivery-endpoint-bar">
          <div className="rl-delivery-endpoint-meta">
            <span className="rl-delivery-endpoint-label">{t('cfg.detail.delivery.endpointLabel')}</span>
            <span className="rl-delivery-endpoint-hint">{t('cfg.detail.delivery.endpointSwitchHint')}</span>
          </div>
          <div className="rl-delivery-endpoint-controls">
            <div className="rl-delivery-mode-toggle" role="group" aria-label={t('cfg.detail.delivery.copyModeAria')}>
              <button
                type="button"
                className={`rl-delivery-mode-btn${effectiveCopyMode === 'local' ? ' is-active' : ''}`}
                aria-pressed={effectiveCopyMode === 'local'}
                onClick={() => setCopyMode('local')}
              >
                {t('cfg.detail.delivery.endpointLoopback')}
              </button>
              <button
                type="button"
                className={`rl-delivery-mode-btn${effectiveCopyMode === 'lan' ? ' is-active' : ''}`}
                aria-pressed={effectiveCopyMode === 'lan'}
                disabled={!gateway.externalActual || !gateway.lanHost}
                onClick={() => setCopyMode('lan')}
              >
                {t('cfg.detail.delivery.endpointLan')}
              </button>
            </div>
            <Select
              size="small"
              className="rl-delivery-endpoint-select"
              value={selectedNicHost || undefined}
              placeholder={t('settings.subscriptionExternal.selectPlaceholder')}
              aria-label={t('cfg.detail.delivery.endpointAria')}
              disabled={gateway.busy || nicOptions.length === 0}
              loading={gateway.busy}
              options={nicOptions.map((item) => ({
                value: item.value,
                label: item.label,
                disabled: item.unavailable,
              }))}
              optionRender={(option) => {
                const item = nicOptions.find((entry) => entry.value === option.value);
                return (
                  <div className="setting-lan-option">
                    <span className="setting-lan-option-url">{item?.label ?? String(option.label)}</span>
                    {item?.adapterName && <span className="setting-lan-option-name">{item.adapterName}</span>}
                  </div>
                );
              }}
              onChange={(next) => {
                if (next && next !== gateway.lanHost) {
                  void gateway.selectExternalHost(next).then((ok) => {
                    if (ok) setCopyMode('lan');
                  });
                }
              }}
            />
            <IconButton
              title={t('settings.subscriptionExternal.refreshInterfaces')}
              icon={<ReloadOutlined spin={gateway.isFetching} />}
              disabled={gateway.busy || gateway.isFetching}
              onClick={() => { void gateway.refresh(); }}
            />
          </div>
        </div>
      )}
      {gateway.actionError && <Notice tone="error" title={gateway.actionError} />}
      {gateway.fallbackToLoopback && (
        <Notice
          tone="warning"
          title={t('settings.subscriptionExternal.fallback')}
          description={gateway.diagnostic?.reason}
        />
      )}

      <div className="rl-delivery-client-shelf" aria-label={t('cfg.config.field.clients')}>
        {formatTiles.map((tile) => {
          const cap = tile.capability ? capabilityLabel(tile.capability) : '';
          const isCopied = Boolean(tile.targetId) && copiedFormat === tile.targetId;
          const copyable = tile.selected && Boolean(tile.targetId) && tile.enabled;
          // One component, two independent actions: the checkbox decides whether
          // this format is delivered at all, the trailing button copies the
          // address that delivery produces. Merging them would make a delivered
          // format impossible to remove without rotating its credential.
          const tip = !tile.selected
            ? t('cfg.client.tileTooltipSelect', { client: tile.label, apps: tile.appsText, capability: cap })
            : tile.enabled
              ? t('cfg.client.tileTooltipReady', { client: tile.label, apps: tile.appsText, capability: cap })
              : t('cfg.client.tileTooltipPaused', { client: tile.label, apps: tile.appsText, capability: cap });
          return (
            <div
              key={tile.format}
              className={[
                'rl-delivery-client-card',
                tile.selected ? (tile.enabled ? 'rl-client-tile-live' : 'rl-client-tile-paused') : 'rl-client-tile-unselected',
              ].filter(Boolean).join(' ')}
            >
              <Checkbox
                checked={tile.selected}
                disabled={busy}
                aria-label={t('cfg.client.deliverToggle', { client: tile.label })}
                onChange={() => toggleFormat(tile.format)}
              />
              <Tooltip title={tip}>
                <span className="rl-delivery-client-icons">
                  {tile.clients.map((client) => (
                    <ClientAppIcon key={client.id} client={client.id} size={26} />
                  ))}
                </span>
              </Tooltip>
              <span className="rl-delivery-client-card-info">
                <span className="rl-delivery-client-card-head">
                  <span className="rl-delivery-client-card-name">{tile.label}</span>
                  {cap && <Pill tone={tile.capability === 'full' ? 'accent' : 'muted'}>{cap}</Pill>}
                </span>
                <span className="rl-delivery-client-card-apps">
                  {tile.apps.map((line) => <span key={line} className="rl-delivery-client-app-line">{line}</span>)}
                </span>
              </span>
              <IconButton
                title={tip}
                disabled={!copyable}
                icon={isCopied ? <CheckOutlined /> : <CopyOutlined />}
                onClick={() => { void handleQuickCopy(tile.targetId!, tile.enabled, tile.label); }}
              />
            </div>
          );
        })}
      </div>
      <DataState
        empty={(cfg.targets ?? []).length === 0}
        text={t('cfg.config.targets.none')}
        subtext={t('cfg.config.targets.noneHint')}
      >
        <div className="rl-delivery-list">
          {(cfg.targets ?? []).map((target) => (
            <DeliveryTargetRow
              key={target.id}
              configId={cfg.id}
              target={target}
              configDiagnostics={diagnostics}
              names={names}
              gateway={gateway}
              useLanAddress={useLanAddress}
            />
          ))}
        </div>
      </DataState>

      {unattached.length > 0 && (
        <div className="rl-delivery-extra-diags">
          <strong className="rl-delivery-extra-title">
            {t('cfg.detail.delivery.otherDiagnostics')}
          </strong>
          {unattached.map((diag) => (
            <DiagnosticRow
              key={diag.id}
              diagnostic={diag}
              onNavigate={(intent) => wb.navigate(intent)}
            />
          ))}
        </div>
      )}
    </SectionGroup>
  );
}

function DeliveryTargetRow({
  configId,
  target,
  configDiagnostics,
  names,
  gateway,
  useLanAddress,
}: {
  configId: string;
  target: Target;
  configDiagnostics: DiagnosticLike[];
  names: Map<string, string>;
  gateway: GatewayStatus;
  useLanAddress: boolean;
}) {
  const wb = useWorkbench();
  const client = useQueryClient();
  const { message } = App.useApp();
  const action = useAction(
    queryScope.configurations, queryScope.artifact, queryScope.subscription, queryScope.ruleSets,
  );
  const [rotateConfirm, setRotateConfirm] = useState<ConfirmCard>();
  const [exportConfirm, setExportConfirm] = useState<ConfirmCard>();
  const [overwriteConfirm, setOverwriteConfirm] = useState<ConfirmCard>();

  const request = { id: target.id };
  const artifact = useQuery({
    queryKey: queryKeys.artifact(target.id),
    queryFn: () => read(ConfigService.GetArtifactStatus(request)),
  });
  const subscription = useQuery({
    queryKey: queryKeys.subscription(target.id),
    queryFn: () => read(ConfigService.GetSubscriptionStatus(request)),
  });
  const subEnabled = subscription.data?.state === 'enabled';
  const subUrl = useQuery({
    queryKey: queryKeys.subscriptionURL(target.id),
    queryFn: () => read(ConfigService.GetSubscriptionURL(request)),
    enabled: subEnabled,
  });
  const lanEligible = useLanAddress && canCopySubscriptionLANURL(gateway, subEnabled);
  const subLanUrl = useQuery({
    queryKey: [...queryKeys.subscriptionLANURL(target.id), gateway.lanHost, gateway.port],
    queryFn: () => read(ConfigService.GetSubscriptionLANURL(request)),
    enabled: lanEligible,
  });
  const copyState = resolveSubscriptionCopyState({
    useLan: lanEligible,
    localUrl: subUrl.data,
    lanUrl: subLanUrl.data,
    lanLoading: subLanUrl.isPending || subLanUrl.isFetching,
    lanError: subLanUrl.isError,
  });
  const activeSubscriptionUrl = copyState.url;

  const formatLabel = TargetBadgeFormats[target.format] ?? target.format;
  const targetView = buildDeliveryTargetView({
    target,
    formatLabel,
    artifact: artifact.isError
      ? { readError: true }
      : artifact.data
        ? {
            state: artifact.data.state,
            digest: artifact.data.digest,
            lastSuccess: artifact.data.lastSuccess,
            diagnostics: artifact.data.diagnostics,
          }
        : undefined,
    subscription: subscription.data
      ? {
          state: subscription.data.state,
          port: subscription.data.port,
          diagnostic: subscription.data.diagnostic,
        }
      : undefined,
    subscriptionUrl: activeSubscriptionUrl,
    subscriptionUrlStatus: copyState.pending ? 'pending' : copyState.error ? 'error' : 'ready',
    configDiagnostics,
    names,
    configId,
    busy: action.busy,
  });

  function handleExport() {
    const digest = targetView.artifactDigest;
    if (!digest) return;
    setExportConfirm({
      title: t('cfg.target.export.title', { format: formatLabel }),
      subject: formatLabel,
      description: targetView.artifactStale
        ? t('cfg.target.export.staleNotice')
        : t('cfg.target.export.secretsNotice'),
      tone: 'warning',
      confirmText: t('cfg.target.export.choosePath'),
      onConfirm: async () => {
        const result = await read(ConfigService.ExportArtifact({
          targetId: target.id,
          expectedDigest: digest,
          confirmSecrets: true,
        }));
        if (result.overwriteRequired && result.path) {
          const targetPath = result.path;
          setOverwriteConfirm({
            title: t('cfg.target.export.overwriteTitle'),
            subject: targetPath,
            description: t('cfg.target.export.overwriteDesc'),
            tone: 'danger',
            confirmText: t('cfg.target.export.overwriteConfirm'),
            onConfirm: async () => {
              await read(ConfigService.ExportArtifact({
                targetId: target.id,
                expectedDigest: digest,
                confirmSecrets: true,
                path: targetPath,
                overwrite: true,
              }));
              await invalidateScopes(client, queryScope.configurations, queryScope.artifact);
            },
          });
          return;
        }
        await invalidateScopes(client, queryScope.configurations, queryScope.artifact);
      },
    });
  }

  function handleRotate() {
    setRotateConfirm({
      title: t('cfg.target.subscription.rotate'),
      subject: formatLabel,
      description: t('cfg.detail.delivery.rotateConfirmDesc'),
      tone: 'warning',
      confirmText: t('cfg.target.subscription.rotateAction'),
      onConfirm: async () => {
        await read(ConfigService.ResetSubscriptionCredential(request));
        await client.invalidateQueries({ queryKey: queryScope.subscription });
      },
    });
  }

  // The path carries the bearer token, so a failed read (stopped listener or a
  // rotated credential) reports the same way a denied clipboard does.
  async function handleCopyPath() {
    try {
      const path = await read(ConfigService.GetSubscriptionPath(request));
      await navigator.clipboard.writeText(path);
      void message.success(t('cfg.detail.delivery.copyPathDone', { path }));
    } catch {
      void message.error(t('ui.address.copyFailed'));
    }
  }

  return (
    <>
      {action.notice}
      <DeliveryTargetCard
        view={targetView}
        onToggleSubscription={(enabled) => {
          action.run(async () => {
            await read(ConfigService.SetSubscriptionEnabled({ id: target.id, enabled }));
            await client.invalidateQueries({ queryKey: queryScope.subscription });
          });
        }}
        onExport={handleExport}
        onRotateCredential={handleRotate}
        canCopyPath={canCopySubscriptionPath(gateway, subEnabled) && !gateway.lanHost}
        onCopyPath={() => { void handleCopyPath(); }}
        onNavigateRepair={(intent) => wb.navigate(intent)}
      />
      <ConfirmImpactModal card={rotateConfirm} close={() => setRotateConfirm(undefined)} />
      <ConfirmImpactModal card={exportConfirm} close={() => setExportConfirm(undefined)} />
      <ConfirmImpactModal card={overwriteConfirm} close={() => setOverwriteConfirm(undefined)} />
    </>
  );
}
