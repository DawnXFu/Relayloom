import { Tooltip } from 'antd';
import { CopyOutlined, DeleteOutlined, ReloadOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { WorkbenchIcon } from '../../../ui/foundation/WorkbenchIcon';
import { t } from '../../../shared/i18nCore';
import { Button, IconButton, Metadata, Pill, StatusPill } from '../../../ui/primitives';
import type { ConfigurationSummary } from './configurationViewModels';

/**
 * Equal-status configuration card for the Configuration Overview grid.
 * Displays strictly composition counts, policy summaries, target health pills,
 * and unified action syntax without Wails or query coupling.
 */
export function ConfigurationCard({
  summary,
  refreshing = false,
  busy = false,
  onManage,
  onRefreshOrGenerate,
  onCopy,
  onDelete,
}: {
  summary: ConfigurationSummary;
  refreshing?: boolean;
  busy?: boolean;
  onManage: () => void;
  onRefreshOrGenerate: () => void;
  onCopy: () => void;
  onDelete: () => void;
}) {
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

        <div className="rl-cfg-targets" aria-label={t('cfg.config.field.formats')}>
          {summary.targets.length > 0 ? (
            summary.targets.map((target) => (
              <Tooltip key={target.id} title={target.tooltip}>
                <span className="rl-cfg-target-pill">
                  <StatusPill tone={target.tone} dot={false} text={target.shortLabel} />
                </span>
              </Tooltip>
            ))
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
          <Button
            variant="ghost"
            size="sm"
            icon={summary.isRemote ? <ReloadOutlined /> : <ThunderboltOutlined />}
            loading={refreshing}
            disabled={busy}
            onClick={onRefreshOrGenerate}
          >
            {t(summary.isRemote ? 'cfg.config.action.refreshGenerate' : 'cfg.config.action.generate')}
          </Button>
        </div>
        <div className="rl-cfg-card-actions-icon">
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
