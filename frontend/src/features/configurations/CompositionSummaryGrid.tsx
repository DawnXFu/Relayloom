import type { ReactNode } from 'react';
import {
  BranchesOutlined,
  CloudOutlined,
  ClusterOutlined,
  GlobalOutlined,
} from '@ant-design/icons';
import type { Configuration } from '../../bindings/relayloom/internal/domain/resources/models';
import { t, tk } from '../../shared/i18nCore';
import { useWorkbench } from '../../shared/workbench';
import { Pill } from '../../ui/primitives';
import { CompositionSummaryCard } from './presentation/CompositionSummaryCard';
import type { CompositionPartId } from './presentation/CompositionSummaryCard';
import { buildCompositionGroup } from './presentation/configurationViewModels';

type CompositionView = ReturnType<typeof buildCompositionGroup>;

/**
 * The four composition cards (sources, groups, routing, dns) summarizing what a
 * configuration actually resolves to.
 */
export function CompositionSummaryGrid({
  cfg,
  composition,
  expanded,
  onToggle,
  sourcesFooterAction,
}: {
  cfg: Configuration;
  composition: CompositionView;
  expanded: Set<CompositionPartId>;
  onToggle: (part: CompositionPartId) => void;
  sourcesFooterAction?: ReactNode;
}) {
  const wb = useWorkbench();
  const returnToSelf = { page: 'configurations' as const, objectId: cfg.id };

  return (
    <div className="rl-composition-grid">
      <CompositionSummaryCard
        part="sources"
        title={t('cfg.detail.sources.title')}
        subtitle={t('cfg.detail.sources.summary', {
          sources: composition.sources.sourceCount,
          nodes: composition.sources.nodeCount,
        })}
        icon={<CloudOutlined />}
        expanded={expanded.has('sources')}
        onToggle={() => onToggle('sources')}
        footerActions={sourcesFooterAction}
        resourceLink={{
          label: t('cfg.detail.sources.manageLink'),
          onClick: () => wb.navigate({ page: 'sources', configScopeId: cfg.id, returnTo: returnToSelf }),
        }}
      >
        {composition.sources.items.length === 0 && composition.sources.explicitNodes.length === 0 ? (
          <p className="rl-muted rl-comp-empty">{t('cfg.detail.sources.empty')}</p>
        ) : (
          <div className="rl-comp-rows">
            {composition.sources.items.map((src) => (
              <div className="rl-comp-row" key={src.id}>
                <div className="rl-comp-row-main">
                  <span className="rl-comp-row-title">{src.name}</span>
                  <Pill tone={src.missing ? 'warn' : src.managed ? 'accent' : 'muted'}>
                    {t(src.missing ? 'cfg.owned.missing' : src.managed ? 'cfg.owned.subscriptionManaged' : 'cfg.owned.manuallyManaged')}
                  </Pill>
                </div>
                <span className="rl-muted rl-comp-row-meta">
                  {t('cfg.detail.sources.nodeCount', { count: src.activeNodeCount })}
                </span>
              </div>
            ))}
            {composition.sources.explicitNodes.map((node) => (
              <div className="rl-comp-row" key={node.id}>
                <div className="rl-comp-row-main">
                  <span className="rl-comp-row-title">{node.name}</span>
                  <Pill tone="muted">{t('cfg.detail.sources.explicitNode')}</Pill>
                </div>
              </div>
            ))}
          </div>
        )}
      </CompositionSummaryCard>

      <CompositionSummaryCard
        part="groups"
        title={t('cfg.detail.groups.title')}
        subtitle={t('cfg.detail.groups.summary', { count: composition.groups.groupCount })}
        icon={<ClusterOutlined />}
        expanded={expanded.has('groups')}
        onToggle={() => onToggle('groups')}
        resourceLink={{
          label: t('cfg.detail.groups.manageLink'),
          onClick: () => wb.navigate({ page: 'groups', configScopeId: cfg.id, returnTo: returnToSelf }),
        }}
      >
        {composition.groups.items.length === 0 ? (
          <p className="rl-muted rl-comp-empty">{t('cfg.detail.groups.empty')}</p>
        ) : (
          <div className="rl-comp-rows">
            {composition.groups.items.map((group) => (
              <div className="rl-comp-row" key={group.id}>
                <div className="rl-comp-row-main">
                  <span className="rl-comp-row-title">{group.name}</span>
                  <Pill tone="accent">{tk(`res.group.mode.${group.mode}`, undefined, group.mode)}</Pill>
                  {group.invalidCount > 0 && (
                    <Pill tone="warn">
                      {t('cfg.detail.groups.invalidMembers', { count: group.invalidCount })}
                    </Pill>
                  )}
                </div>
                <span className="rl-muted rl-comp-row-meta">
                  {t('cfg.detail.groups.memberCount', { count: group.memberCount })}
                </span>
              </div>
            ))}
          </div>
        )}
      </CompositionSummaryCard>

      <CompositionSummaryCard
        part="routing"
        title={t('cfg.detail.routing.title')}
        subtitle={composition.routing.state === 'bound' && composition.routing.policyName
          ? `${composition.routing.policyName} · ${composition.routing.modeLabel} · ${t('cfg.config.meta.rules', { count: composition.routing.ruleCount })}`
          : composition.routing.modeLabel}
        icon={<BranchesOutlined />}
        expanded={expanded.has('routing')}
        onToggle={() => onToggle('routing')}
        resourceLink={{
          label: t('cfg.detail.routing.viewLink'),
          onClick: () => wb.navigate({ page: 'routing', configScopeId: cfg.id, returnTo: returnToSelf }),
        }}
      >
        {composition.routing.state !== 'bound' ? (
          <p className="rl-muted rl-comp-empty">
            {t(composition.routing.state === 'missing' ? 'cfg.detail.routing.missing' : 'cfg.detail.routing.unbound')}
          </p>
        ) : composition.routing.previewRules.length === 0 ? (
          <p className="rl-muted rl-comp-empty">{t('cfg.detail.routing.empty')}</p>
        ) : (
          <div className="rl-comp-rows">
            {composition.routing.previewRules.map((rule) => (
              <div className="rl-comp-row" key={rule.id}>
                <div className="rl-comp-row-main">
                  <span className="rl-comp-row-index">#{rule.index}</span>
                  <span className="rl-comp-row-title">{rule.name}</span>
                  <Pill tone={rule.layer === 'local' ? 'accent' : 'muted'}>
                    {t(rule.layer === 'local' ? 'cfg.owned.routing.local' : 'cfg.owned.routing.subscription')}
                  </Pill>
                  {rule.isFinal && <Pill tone="muted">{t('cfg.detail.routing.finalBadge')}</Pill>}
                </div>
                <Pill tone={rule.outboundMissing ? 'warn' : undefined}>
                  {rule.outboundLabel}
                </Pill>
              </div>
            ))}
            {composition.routing.remainingCount > 0 && (
              <span className="rl-muted">
                {t('cfg.detail.routing.moreRules', { count: composition.routing.remainingCount })}
              </span>
            )}
            {!composition.routing.previewRules.some((rule) => rule.isFinal) && (
              <div className="rl-comp-row">
                <span className="rl-muted">{t('cfg.detail.routing.finalOutbound')}</span>
                <Pill tone={composition.routing.finalOutboundMissing ? 'warn' : undefined}>
                  {composition.routing.finalOutboundLabel}
                </Pill>
              </div>
            )}
          </div>
        )}
      </CompositionSummaryCard>

      <CompositionSummaryCard
        part="dns"
        title={t('cfg.detail.dns.title')}
        subtitle={
          composition.dns.state === 'bound' && composition.dns.policyName
            ? `${composition.dns.policyName} · ${composition.dns.enabled
                ? t('cfg.detail.dns.summaryCounts', {
                    resolvers: composition.dns.resolverCount,
                    matches: composition.dns.matchCount,
                  })
                : composition.dns.modeLabel}`
            : composition.dns.modeLabel
        }
        icon={<GlobalOutlined />}
        expanded={expanded.has('dns')}
        onToggle={() => onToggle('dns')}
        resourceLink={{
          label: t('cfg.detail.dns.viewLink'),
          onClick: () => wb.navigate({ page: 'dns', configScopeId: cfg.id, returnTo: returnToSelf }),
        }}
      >
        {composition.dns.state !== 'bound' ? (
          <p className="rl-muted rl-comp-empty">
            {t(composition.dns.state === 'missing' ? 'cfg.detail.dns.missing' : 'cfg.detail.dns.nativeNote')}
          </p>
        ) : !composition.dns.enabled ? (
          <p className="rl-muted rl-comp-empty">{t('cfg.detail.dns.nativeNote')}</p>
        ) : composition.dns.resolvers.length === 0 ? (
          <p className="rl-muted rl-comp-empty">{t('cfg.dns.resolversEmpty')}</p>
        ) : (
          <div className="rl-comp-rows">
            {composition.dns.resolvers.map((resolver) => (
              <div className="rl-comp-row" key={resolver.id}>
                <div className="rl-comp-row-main">
                  <span className="rl-comp-row-title">{resolver.name}</span>
                  <Pill mono>{resolver.protocol.toUpperCase()}</Pill>
                  {resolver.isDefault && (
                    <Pill tone="accent">{t('cfg.detail.dns.defaultBadge')}</Pill>
                  )}
                </div>
                <Pill tone={resolver.outboundMissing ? 'warn' : undefined}>
                  {resolver.outboundLabel}
                </Pill>
              </div>
            ))}
          </div>
        )}
      </CompositionSummaryCard>
    </div>
  );
}
