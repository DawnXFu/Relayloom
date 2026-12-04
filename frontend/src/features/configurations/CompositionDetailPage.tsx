import { useMemo, useRef, useState } from 'react';
import { Input, Space } from 'antd';
import { ReloadOutlined } from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ConfigService } from '../../bindings/relayloom/internal/desktop';
import type { Configuration, Ref } from '../../bindings/relayloom/internal/domain/resources/models';
import { failureMessage, fieldIssueText, read, ServiceError } from '../../shared/api';
import { useDnsPolicies, useResourceNames, useRoutingPolicies, useRuleSets } from '../../shared/catalog';
import { t } from '../../shared/i18nCore';
import { queryKeys, queryScope, invalidateScopes } from '../../shared/queryKeys';
import { draftChanged } from '../../shared/presentation';
import { useAction, useDraftGuard, useWorkbench } from '../../shared/workbench';
import { ConfirmImpactModal, ScopeTags, SectionGroup } from '../../ui/patterns';
import type { ConfirmCard } from '../../ui/patterns';
import { Button, Notice, Pill, StatusPill } from '../../ui/primitives';
import { ObjectDetailPage } from '../../ui/templates';
import { useDiagnostics } from '../../shared/diagnostics';
import { refToKey } from './configHelpers';
import type { CompositionPartId } from './presentation/CompositionSummaryCard';
import { buildCompositionGroup } from './presentation/configurationViewModels';
import type { DiagnosticLike } from './presentation/configurationViewModels';
import { CompositionDeliverySection } from './CompositionDeliverySection';
import { CompositionEditPanel } from './CompositionEditPanel';
import { CompositionSummaryGrid } from './CompositionSummaryGrid';

const initialExpandedParts: CompositionPartId[] = ['sources', 'groups', 'routing', 'dns'];

export function CompositionDetailPage({
  cfg,
  onClose,
  importNotice,
  clearNotice,
}: {
  cfg: Configuration;
  onClose: () => void;
  importNotice?: { summary: string; issues: string[] };
  clearNotice: () => void;
}) {
  const client = useQueryClient();
  const wb = useWorkbench();
  const action = useAction(
    queryScope.configurations, queryScope.artifact, queryScope.subscription, queryScope.ruleSets,
  );
  const names = useResourceNames();
  const routingPolicies = useRoutingPolicies();
  const dnsPolicies = useDnsPolicies();
  const ruleSets = useRuleSets();

  const [draft, setDraft] = useState<Configuration>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [expanded, setExpanded] = useState<Set<CompositionPartId>>(() => new Set(initialExpandedParts));
  const [confirmCard, setConfirmCard] = useState<ConfirmCard>();
  const declineConfirm = useRef<(() => void) | undefined>(undefined);

  const tree = useQuery({
    queryKey: queryKeys.configurationTree(cfg.id),
    queryFn: () => read(ConfigService.GetConfigurationTree({ configId: cfg.id })),
  });
  const diagnosticsQuery = useDiagnostics(cfg.id);

  const view = draft ?? cfg;
  const changed = Boolean(draft && draftChanged(cfg, draft));

  const routingPolicy = useMemo(
    () => (view.routingPolicyRef
      ? (routingPolicies.data ?? []).find((policy) => policy.id === view.routingPolicyRef)
      : undefined),
    [routingPolicies.data, view.routingPolicyRef],
  );
  const dnsPolicy = useMemo(
    () => (view.dnsPolicyRef
      ? (dnsPolicies.data ?? []).find((policy) => policy.id === view.dnsPolicyRef)
      : undefined),
    [dnsPolicies.data, view.dnsPolicyRef],
  );
  const ruleSetNames = useMemo(
    () => new Map((ruleSets.data ?? []).map((set) => [set.id, set.name])),
    [ruleSets.data],
  );

  const allNodes = useMemo(
    () => (tree.data?.sources ?? []).flatMap((item) => item.nodes ?? []),
    [tree.data],
  );

  const scopeNodes = useMemo(() => {
    const seen = new Set<string>();
    const nodes = new Map(allNodes.filter((node) => !node.missing).map((node) => [node.id, node]));
    const sources = new Map((tree.data?.sources ?? []).filter((source) => !source.missing).map((source) => [source.id, source]));
    const groups = new Map((view.groups ?? []).map((group) => [group.id, group]));
    const invalids = new Set(
      (tree.data?.members ?? [])
        .filter((edge) => edge.invalidatedAt)
        .map((edge) => `${edge.groupId}/${refToKey(edge.target)}`),
    );
    const result: { id: string; name: string }[] = [];
    function visit(ref: Ref) {
      const key = refToKey(ref);
      if (seen.has(key)) return;
      seen.add(key);
      if (ref.kind === 'source') {
        for (const node of sources.get(ref.id)?.nodes ?? []) visit({ kind: 'node', id: node.id });
      } else if (ref.kind === 'node') {
        const node = nodes.get(ref.id);
        if (node) result.push(node);
      } else if (ref.kind === 'group') {
        for (const member of groups.get(ref.id)?.members ?? []) {
          if (!invalids.has(`${ref.id}/${refToKey(member)}`)) visit(member);
        }
      }
    }
    for (const ref of view.scope ?? []) visit(ref);
    for (const group of view.groups ?? []) visit({ kind: 'group', id: group.id });
    return result;
  }, [view.scope, view.groups, allNodes, tree.data]);

  const composition = useMemo(
    () => buildCompositionGroup(view, tree.data, scopeNodes, routingPolicy, dnsPolicy, ruleSetNames),
    [view, tree.data, scopeNodes, routingPolicy, dnsPolicy, ruleSetNames],
  );

  async function refresh() {
    await invalidateScopes(
      client, queryScope.configurations, queryScope.artifact, queryScope.subscription, queryScope.ruleSets,
    );
  }

  async function confirmImpact(token: string, description: string, removedTargets?: string[] | null): Promise<boolean> {
    return new Promise<boolean>((resolve) => {
      declineConfirm.current = () => resolve(false);
      setConfirmCard({
        title: t('cfg.config.confirm.title'),
        description,
        detail: <ScopeTags items={removedTargets ?? []} />,
        tone: 'warning',
        confirmText: t('cfg.config.confirm.save'),
        onConfirm: async () => {
          await read(ConfigService.ConfirmImpact({ token }));
          resolve(true);
        },
      });
    });
  }

  async function saveDefinition(definition: Configuration): Promise<boolean> {
    if (busy) return false;
    setError(undefined);
    setBusy(true);
    const request = { definition, expectedRevision: definition.revision };
    try {
      try {
        await read(ConfigService.Update(request));
      } catch (err) {
        if (!(err instanceof ServiceError) || err.problem?.code !== 'CONFIRMATION_REQUIRED') throw err;
        const impact = await read(ConfigService.PreviewImpact(request));
        const proceed = await confirmImpact(
          impact.token,
          t('cfg.config.confirm.impact', {
            targets: impact.removedTargets?.length ?? 0,
            bindings: impact.missingBindings?.length ?? 0,
          }),
          impact.removedTargets,
        );
        if (!proceed) {
          setConfirmCard(undefined);
          return false;
        }
        setConfirmCard(undefined);
      }
      setDraft(undefined);
      await refresh();
      return true;
    } catch (err) {
      setError(err);
      return false;
    } finally {
      setBusy(false);
    }
  }

  async function save(): Promise<boolean> {
    if (!draft) return false;
    return saveDefinition(draft);
  }

  useDraftGuard(changed, save, () => setDraft(undefined));

  function togglePart(part: CompositionPartId) {
    setExpanded((current) => {
      const next = new Set(current);
      if (next.has(part)) next.delete(part);
      else next.add(part);
      return next;
    });
  }

  const routingMissing = Boolean(view.routingPolicyRef) && routingPolicies.isSuccess && !routingPolicy;
  const dnsMissing = Boolean(view.dnsPolicyRef) && dnsPolicies.isSuccess && !dnsPolicy;

  const formattedError = error != null
    ? {
        title: failureMessage(error),
        description: error instanceof ServiceError && error.problem?.fieldIssues?.length
          ? error.problem.fieldIssues.map((issue) => `${issue.path} · ${fieldIssueText(issue)}`).join(t('workbench.fieldIssueSeparator'))
          : undefined,
      }
    : undefined;

  return (
    <>
      <ObjectDetailPage
        title={
          <Input
            className="rl-detail-name-input"
            value={view.name}
            aria-label={t('cfg.config.field.name')}
            onChange={(event) => setDraft({ ...view, name: event.target.value })}
          />
        }
        status={
          <Space size={6} wrap>
            <StatusPill
              tone={changed ? 'accent' : 'success'}
              text={t(changed ? 'cfg.config.status.unsaved' : 'cfg.config.status.saved')}
            />
            <Pill tone={tree.data?.hasOrigin ? 'accent' : 'muted'}>
              {t(tree.data?.hasOrigin ? 'cfg.owned.subscriptionManaged' : 'cfg.config.origin.local')}
            </Pill>
          </Space>
        }
        back={{
          label: wb.intent.returnTo ? t('nav.backToList') : t('cfg.detail.backToOverview'),
          onClick: onClose,
        }}
        actions={
          <Space wrap>
            {tree.data?.remote && (
              <Button
                size="sm"
                icon={<ReloadOutlined />}
                loading={action.busy}
                disabled={changed || busy}
                onClick={() => action.run(async () => {
                  await read(ConfigService.RefreshConfiguration({ configId: cfg.id }));
                })}
              >
                {t('cfg.owned.refreshConfig')}
              </Button>
            )}
            {changed && (
              <>
                <Button size="sm" disabled={busy} onClick={() => setDraft(undefined)}>
                  {t('cfg.detail.edit.discard')}
                </Button>
                <Button variant="primary" size="sm" loading={busy} onClick={() => void save()}>
                  {t('cfg.config.action.save')}
                </Button>
              </>
            )}
          </Space>
        }
        notice={
          <>
            {action.notice}
            {routingMissing && (
              <Notice tone="error" title={t('cfg.detail.routing.missing')} description={t('cfg.detail.routing.missingHint')} />
            )}
            {dnsMissing && (
              <Notice tone="error" title={t('cfg.detail.dns.missing')} description={t('cfg.detail.dns.missingHint')} />
            )}
            {importNotice && (
              <Notice
                tone={importNotice.issues.length ? 'info' : 'success'}
                title={importNotice.summary}
                description={importNotice.issues.length > 0 ? (
                  <ul className="rl-notice-list">
                    {importNotice.issues.map((issue, index) => <li key={index}>{issue}</li>)}
                  </ul>
                ) : undefined}
                closable
                onClose={clearNotice}
              />
            )}
            {formattedError && (
              <Notice tone="error" title={formattedError.title} description={formattedError.description} />
            )}
          </>
        }
        loading={tree.isPending}
        error={tree.error}
      >
        {tree.data && (
          <>
            <SectionGroup
              title={t('cfg.detail.composition.title')}
              description={t('cfg.detail.composition.desc')}
            >
              <CompositionSummaryGrid
                cfg={cfg}
                composition={composition}
                expanded={expanded}
                onToggle={togglePart}
              />
              <CompositionEditPanel
                cfg={cfg}
                view={view}
                composition={composition}
                changed={changed}
                busy={busy}
                remote={Boolean(tree.data.remote)}
                onDraft={setDraft}
                onDiscard={() => setDraft(undefined)}
                onSave={() => void save()}
              />
            </SectionGroup>

            <CompositionDeliverySection
              cfg={cfg}
              remote={Boolean(tree.data.remote)}
              changed={changed}
              busy={busy}
              diagnostics={(diagnosticsQuery.data ?? []) as DiagnosticLike[]}
              onGenerate={() => void saveDefinition(cfg)}
            />
          </>
        )}
      </ObjectDetailPage>

      <ConfirmImpactModal
        card={confirmCard}
        close={() => {
          setConfirmCard(undefined);
          const decline = declineConfirm.current;
          declineConfirm.current = undefined;
          decline?.();
        }}
      />
    </>
  );
}
