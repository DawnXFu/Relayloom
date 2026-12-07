import { useState } from 'react';
import { Tooltip } from 'antd';
import { CheckOutlined, CopyOutlined, DeleteOutlined, ReloadOutlined } from '@ant-design/icons';
import { WorkbenchIcon } from '../../../ui/foundation/WorkbenchIcon';
import { t } from '../../../shared/i18nCore';
import { Button, IconButton, Metadata, Pill, Switch } from '../../../ui/primitives';
import { capabilityLabel, clientApps, clientName } from '../deliveryClients';
import type { DeliveryClientDef, DeliveryClientId } from '../deliveryClients';
import { ClientAppIcon } from './ClientAppIcon';
import type { ConfigurationSummary, TargetHealthSummary } from './configurationViewModels';

export interface ClientDeliveryTile {
  client: DeliveryClientDef;
  targetId: string;
  health?: TargetHealthSummary;
  subscriptionEnabled: boolean;
}

/**
 * Equal-status configuration card for the Configuration Overview grid.
 * Presents a subscription master switch, compact policy summaries, and
 * click-to-copy client delivery tiles with app icons.
 */
export function ConfigurationCard({
  summary,
  clientTiles,
  subscriptionEnabled = false,
  subscriptionDisabled = false,
  refreshing = false,
  busy = false,
  onManage,
  onToggleSubscription,
  onCopyClientUrl,
  onRefreshRemote,
  onCopy,
  onDelete,
}: {
  summary: ConfigurationSummary;
  clientTiles: ClientDeliveryTile[];
  subscriptionEnabled?: boolean;
  subscriptionDisabled?: boolean;
  refreshing?: boolean;
  busy?: boolean;
  onManage: () => void;
  onToggleSubscription: (enabled: boolean) => void;
  onCopyClientUrl: (tile: ClientDeliveryTile) => Promise<boolean> | boolean;
  onRefreshRemote?: () => void;
  onCopy: () => void;
  onDelete: () => void;
}) {
  const [copiedId, setCopiedId] = useState<DeliveryClientId>();

  async function handleTileClick(tile: ClientDeliveryTile) {
    const ok = await onCopyClientUrl(tile);
    if (ok) {
      setCopiedId(tile.client.id);
      setTimeout(() => {
        setCopiedId((current) => (current === tile.client.id ? undefined : current));
      }, 1600);
    }
  }

  return (
    <article className="rl-cfg-card">
      <header className="rl-cfg-card-head">
        <div className="rl-cfg-card-identity">
          <span className="rl-cfg-card-icon" aria-hidden="true">
            <WorkbenchIcon name="configurations" />
          </span>
          <div className="rl-cfg-card-title-wrap">
            <h2 className="rl-cfg-card-title">{summary.name}</h2>
            <div className="rl-cfg-card-origin">
              <Pill tone={summary.hasOrigin ? 'accent' : 'muted'}>
                {t(summary.hasOrigin ? 'cfg.owned.subscriptionManaged' : 'cfg.config.origin.local')}
              </Pill>
            </div>
          </div>
          <div className="rl-cfg-card-sub-switch">
            <Switch
              size="small"
              checked={subscriptionEnabled}
              disabled={busy || subscriptionDisabled}
              ariaLabel={t('cfg.card.subSwitchAria', { name: summary.name })}
              label={t(subscriptionEnabled ? 'cfg.card.subOn' : 'cfg.card.subOff')}
              onChange={onToggleSubscription}
            />
          </div>
        </div>
      </header>

      <div className="rl-cfg-card-body">
        <Metadata
          items={[
            t('cfg.config.meta.sourcesCount', { count: summary.sourceCount }),
            t('cfg.config.meta.nodesCount', { count: summary.nodeCount }),
            t('cfg.config.meta.groupsCount', { count: summary.groupCount }),
          ]}
        />

        <dl className="rl-cfg-bindings">
          <div className="rl-cfg-binding-item">
            <dt>{t('cfg.config.field.routing')}</dt>
            <dd>{summary.routingSummary}</dd>
          </div>
          <div className="rl-cfg-binding-item">
            <dt>{t('cfg.config.field.dns')}</dt>
            <dd>{summary.dnsSummary}</dd>
          </div>
        </dl>

        <div className="rl-cfg-clients" aria-label={t('cfg.config.field.clients')}>
          {clientTiles.length > 0 ? (
            <div className="rl-client-grid">
              {clientTiles.map((tile) => {
                const name = clientName(tile.client);
                const apps = clientApps(tile.client);
                const cap = capabilityLabel(tile.client.capability);
                const isCopied = copiedId === tile.client.id;
                const statusClass = tile.health?.state === 'error'
                  ? 'rl-dot-error'
                  : tile.health?.state === 'warning'
                    ? 'rl-dot-warning'
                    : tile.subscriptionEnabled && tile.health?.state === 'ready'
                      ? 'rl-dot-active'
                      : 'rl-dot-idle';
                const tooltipText = tile.subscriptionEnabled
                  ? t('cfg.client.tileTooltipReady', { client: name, apps, capability: cap })
                  : t('cfg.client.tileTooltipPaused', { client: name, apps, capability: cap });

                return (
                  <Tooltip key={tile.client.id} title={tooltipText}>
                    <button
                      type="button"
                      className={[
                        'rl-client-tile',
                        tile.subscriptionEnabled ? 'rl-client-tile-live' : 'rl-client-tile-paused',
                        isCopied ? 'rl-client-tile-copied' : '',
                      ].filter(Boolean).join(' ')}
                      onClick={() => { void handleTileClick(tile); }}
                    >
                      <ClientAppIcon client={tile.client.id} size={22} />
                      <span className="rl-client-tile-text">
                        <span className="rl-client-tile-name">{name}</span>
                        <span className="rl-client-tile-sub">{apps}</span>
                      </span>
                      <span className="rl-client-tile-trailing">
                        <span className={`rl-client-status-dot ${statusClass}`} aria-hidden="true" />
                        <span className="rl-client-tile-copy" aria-hidden="true">
                          {isCopied ? <CheckOutlined /> : <CopyOutlined />}
                        </span>
                      </span>
                    </button>
                  </Tooltip>
                );
              })}
            </div>
          ) : (
            <span className="rl-muted">{t('cfg.config.target.none')}</span>
          )}
        </div>
      </div>

      <footer className="rl-cfg-card-footer">
        <div className="rl-cfg-card-actions-main">
          <Button size="sm" onClick={onManage}>
            {t('cfg.config.action.manage')}
          </Button>
        </div>
        <div className="rl-cfg-card-actions-icon">
          {summary.isRemote && onRefreshRemote && (
            <IconButton
              title={t('cfg.config.action.refreshUpstream')}
              icon={<ReloadOutlined spin={refreshing} />}
              disabled={busy || refreshing}
              onClick={onRefreshRemote}
            />
          )}
          <IconButton
            title={t('cfg.config.action.copy')}
            icon={<CopyOutlined />}
            disabled={busy}
            onClick={onCopy}
          />
          <IconButton
            title={t('common.delete')}
            danger
            icon={<DeleteOutlined />}
            disabled={busy}
            onClick={onDelete}
          />
        </div>
      </footer>
    </article>
  );
}
