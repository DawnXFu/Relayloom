import { useCallback, useEffect, useMemo, useState } from 'react';
import { Select, Space } from 'antd';
import { DeleteOutlined, EditOutlined, PlusOutlined } from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import { PolicyService } from '../../bindings/relayloom/internal/desktop';
import type { Configuration, RoutingPolicy } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { useConfigurations, useRoutingPolicies, useRuleSets } from '../../shared/catalog';
import { t } from '../../shared/i18nCore';
import { invalidateScopes, queryScope } from '../../shared/queryKeys';
import { useAction, useWorkbench } from '../../shared/workbench';
import { useScopedPolicyPage } from '../../shared/useScopedPolicyPage';
import { ConfirmImpactModal, ObjectRow, PageToolbar } from '../../ui/patterns';
import type { ConfirmCard } from '../../ui/patterns';
import { Button, IconButton, Metadata, Notice, Pill, Search } from '../../ui/primitives';
import { CatalogPage, CollectionPage } from '../../ui/templates';
import { RoutingPolicyDetailPage } from './RoutingPolicyDetailPage';
import { buildRoutingCatalogItem } from './presentation/routingViewModels';

/**
 * Configuration-private routing policy view: lists configurations with their
 * owned routing policies (filtered by config scope like GroupsPage) and opens
 * the full-page editor bound to the owning configuration.
 */
export function RoutingPoliciesPage() {
  const wb = useWorkbench();
  const action = useAction(queryScope.routingPolicies, queryScope.ruleSets, queryScope.configurations);
  const client = useQueryClient();
  const policiesQuery = useRoutingPolicies();
  const configsQuery = useConfigurations();
  const ruleSetsQuery = useRuleSets();

  const [scope, setScope] = useState<string>(() => wb.intent.configScopeId ?? 'all');
  const [search, setSearch] = useState('');
  const [creatingForConfigId, setCreatingForConfigId] = useState<string>();
  const [notice, setNotice] = useState('');
  const [deleteConfirm, setDeleteConfirm] = useState<ConfirmCard>();

  const { fallbackMissingObject } = wb;
  const returnTo = wb.intent.returnTo;
  const activeObjectId = wb.intent.page === 'routing' ? wb.intent.objectId : undefined;
  const configScopeId = wb.intent.page === 'routing' ? wb.intent.configScopeId : undefined;

  const policies = useMemo(() => policiesQuery.data ?? [], [policiesQuery.data]);
  const configurations = useMemo(() => configsQuery.data ?? [], [configsQuery.data]);

  useEffect(() => {
    if (configScopeId) {
      setScope(configScopeId);
    } else if (wb.isReturnNavigation && wb.intent.page === 'routing') {
      setScope('all');
    }
  }, [configScopeId, wb.isReturnNavigation, wb.intent.page]);

  const policyById = useMemo(
    () => new Map(policies.map((policy) => [policy.id, policy])),
    [policies],
  );
  const configById = useMemo(
    () => new Map(configurations.map((cfg) => [cfg.id, cfg])),
    [configurations],
  );

  const scopeConfig = configScopeId ? configById.get(configScopeId) : undefined;
  const scopePolicy = scopeConfig?.routingPolicyRef
    ? policyById.get(scopeConfig.routingPolicyRef)
    : undefined;

  // When navigated from a configuration that has no routing policy yet, jump
  // directly into creating its private routing policy.
  const autoCreateConfig = (!creatingForConfigId && !activeObjectId && scopeConfig && !scopePolicy && policiesQuery.isSuccess)
    ? scopeConfig
    : undefined;

  const detailId = (creatingForConfigId || autoCreateConfig) ? undefined : (activeObjectId ?? scopePolicy?.id);
  const detailPolicy = detailId ? policyById.get(detailId) : undefined;
  const detailOwner = detailPolicy
    ? (configById.get(detailPolicy.configId)
      ?? configurations.find((cfg) => cfg.routingPolicyRef === detailPolicy.id)
      ?? scopeConfig)
    : undefined;

  const activeCreateConfig = creatingForConfigId
    ? configById.get(creatingForConfigId)
    : autoCreateConfig;

  useEffect(() => {
    if (!activeCreateConfig && activeObjectId && policiesQuery.isSuccess && !detailPolicy) {
      fallbackMissingObject('routing');
    }
  }, [activeCreateConfig, activeObjectId, policiesQuery.isSuccess, detailPolicy, fallbackMissingObject]);

  const locateTitle = activeCreateConfig ? t('pol.routing.newTitle') : detailPolicy?.name;
  const cancelCreate = useCallback(() => setCreatingForConfigId(undefined), []);
  const scopedPage = useScopedPolicyPage({
    page: 'routing',
    configurations,
    configScope: scopeConfig,
    returnTo,
    locateTitle,
    isCreating: Boolean(creatingForConfigId),
    cancelCreate,
  });
  const { backTarget, backLabel, goBack, navigate, navigateAfterCreate, deleteImpacts } = scopedPage;

  function freshPolicy(policy: RoutingPolicy): RoutingPolicy {
    const cached = client.getQueryData<RoutingPolicy[]>(['routingPolicies']);
    return cached?.find((item) => item.id === policy.id) ?? policy;
  }

  function requestDelete(stale: RoutingPolicy) {
    const policy = freshPolicy(stale);
    action.run(async () => {
      const impact = await read(PolicyService.GetRoutingPolicyDeleteImpact({
        id: policy.id,
        expectedRevision: policy.revision ?? '',
      }));
      const usage = impact.usage ?? [];
      setDeleteConfirm({
        title: t('pol.page.deleteRouting'),
        subject: policy.name,
        description: usage.length > 0 ? t('pol.page.deleteDescribe') : t('pol.page.noDirectRefs'),
        impacts: deleteImpacts(usage, impact.targetIds),
        tone: 'danger',
        confirmText: t('pol.action.confirmDelete'),
        onConfirm: async () => {
          await read(PolicyService.DeleteRoutingPolicy({
            id: policy.id,
            expectedRevision: impact.revision,
            token: impact.token,
            confirmed: true,
          }));
          if (detailPolicy?.id === policy.id) navigate(backTarget, { isReturn: true });
          await invalidateScopes(
            client,
            queryScope.routingPolicies,
            queryScope.ruleSets,
            queryScope.configurations,
          );
        },
      });
    });
  }

  const knownRuleSetIds = useMemo(
    () => (ruleSetsQuery.isSuccess ? new Set((ruleSetsQuery.data ?? []).map((set) => set.id)) : undefined),
    [ruleSetsQuery.data, ruleSetsQuery.isSuccess],
  );

  const visibleConfigs = useMemo(() => {
    const scoped = scope === 'all' ? configurations : configurations.filter((cfg) => cfg.id === scope);
    const q = search.trim().toLocaleLowerCase();
    if (!q) return scoped;
    return scoped.filter((cfg) => {
      const pol = cfg.routingPolicyRef ? policyById.get(cfg.routingPolicyRef) : undefined;
      return cfg.name.toLocaleLowerCase().includes(q)
        || (pol?.name.toLocaleLowerCase().includes(q) ?? false);
    });
  }, [configurations, scope, search, policyById]);

  if (!activeCreateConfig && (detailPolicy || (activeObjectId && policiesQuery.isPending))) {
    if (!detailPolicy || !detailOwner) {
      return (
        <CatalogPage
          title={t('pol.page.routingTitle')}
          description={t('pol.page.routingDescription')}
          loading
        />
      );
    }
    return (
      <>
        <RoutingPolicyDetailPage
          key={detailPolicy.id}
          ownerConfig={detailOwner}
          policy={detailPolicy}
          creating={false}
          backLabel={backLabel}
          onBack={goBack}
          onDelete={requestDelete}
          onCreated={() => undefined}
          ruleSets={ruleSetsQuery.data ?? []}
          configurations={configurations}
          loading={ruleSetsQuery.isPending || configsQuery.isPending}
          externalNotice={action.notice}
          externalBusy={action.busy}
        />
        <ConfirmImpactModal card={deleteConfirm} close={() => setDeleteConfirm(undefined)} />
      </>
    );
  }

  if (activeCreateConfig) {
    return (
      <>
        <RoutingPolicyDetailPage
          key={`new-${activeCreateConfig.id}`}
          ownerConfig={activeCreateConfig}
          creating
          backLabel={backLabel}
          onBack={goBack}
          onDelete={() => undefined}
          onCreated={(saved) => {
            setCreatingForConfigId(undefined);
            setNotice(t('pol.notice.created'));
            navigateAfterCreate(saved.id, activeCreateConfig.id);
          }}
          ruleSets={ruleSetsQuery.data ?? []}
          configurations={configurations}
          loading={ruleSetsQuery.isPending || configsQuery.isPending}
        />
        <ConfirmImpactModal card={deleteConfirm} close={() => setDeleteConfirm(undefined)} />
      </>
    );
  }

  return (
    <>
      <CollectionPage
        title={t('pol.page.routingTitle')}
        description={t('pol.page.routingDescription')}
        back={returnTo || scopeConfig ? { label: backLabel, onClick: goBack } : undefined}
        toolbar={configurations.length > 0 ? (
          <PageToolbar
            search={(
              <Search
                value={search}
                placeholder={t('pol.page.searchRouting')}
                onChange={setSearch}
              />
            )}
            filters={(
              <Select
                size="small"
                aria-label={t('pol.page.routingTitle')}
                value={scope}
                style={{ minWidth: 160 }}
                options={[
                  { value: 'all', label: t('grp.scope.all') },
                  ...configurations.map((cfg) => ({ value: cfg.id, label: cfg.name })),
                ]}
                onChange={setScope}
              />
            )}
          />
        ) : undefined}
        notice={
          <>
            {action.notice}
            {notice && <Notice tone="success" title={notice} closable onClose={() => setNotice('')} />}
          </>
        }
        loading={policiesQuery.isPending || configsQuery.isPending}
        error={policiesQuery.error ?? configsQuery.error}
        empty={!configsQuery.isPending && visibleConfigs.length === 0}
        emptyTitle={search ? t('pol.page.noMatchRouting') : t('pol.page.emptyNoConfigs')}
        emptyDescription={search ? t('pol.page.tryAnother') : t('pol.page.emptyNoConfigsHint')}
        emptyAction={!search ? (
          <Button variant="primary" onClick={() => navigate({ page: 'configurations' })}>
            {t('pol.page.goConfigurations')}
          </Button>
        ) : undefined}
      >
        {visibleConfigs.length > 0 && (
          <div className="rl-ruleset-list">
            {visibleConfigs.map((cfg) => {
              const policy = cfg.routingPolicyRef ? policyById.get(cfg.routingPolicyRef) : undefined;
              if (!policy) {
                return (
                  <UnboundRoutingRow
                    key={cfg.id}
                    config={cfg}
                    disabled={action.busy}
                    onCreate={() => setCreatingForConfigId(cfg.id)}
                  />
                );
              }
              const item = buildRoutingCatalogItem(policy, 1, knownRuleSetIds);
              return (
                <ObjectRow
                  key={cfg.id}
                  title={cfg.name}
                  description={`${policy.name} · ${t('pol.page.finalSummary', { name: item.finalName })}`}
                  status={(
                    <Space size={6} wrap>
                      <Pill tone="accent">{item.modeLabel}</Pill>
                      {item.upstreamMissing && <Pill tone="warn">{t('pol.routing.noUpstream')}</Pill>}
                      {item.missingRuleSetCount > 0 && (
                        <Pill tone="warn">
                          {t('pol.routing.missingRuleSetCount', { count: item.missingRuleSetCount })}
                        </Pill>
                      )}
                    </Space>
                  )}
                  meta={(
                    <Metadata
                      items={[
                        t('pol.page.effectiveRuleCount', { count: item.effectiveRuleCount }),
                      ]}
                    />
                  )}
                  onClick={() => navigate({
                    page: 'routing',
                    objectId: policy.id,
                    configScopeId: cfg.id,
                    returnTo: returnTo ?? { page: 'routing' },
                  })}
                  actions={(
                    <Space size={4}>
                      <IconButton
                        title={t('common.edit')}
                        icon={<EditOutlined />}
                        disabled={action.busy}
                        onClick={() => navigate({
                          page: 'routing',
                          objectId: policy.id,
                          configScopeId: cfg.id,
                          returnTo: returnTo ?? { page: 'routing' },
                        })}
                      />
                      <IconButton
                        title={t('pol.action.delete')}
                        danger
                        icon={<DeleteOutlined />}
                        disabled={action.busy}
                        onClick={() => requestDelete(policy)}
                      />
                    </Space>
                  )}
                />
              );
            })}
          </div>
        )}
      </CollectionPage>

      <ConfirmImpactModal card={deleteConfirm} close={() => setDeleteConfirm(undefined)} />
    </>
  );
}

function UnboundRoutingRow({
  config,
  disabled,
  onCreate,
}: {
  config: Configuration;
  disabled: boolean;
  onCreate: () => void;
}) {
  return (
    <ObjectRow
      title={config.name}
      description={t('cfg.config.routing.unset')}
      status={<Pill tone="muted">{t('cfg.detail.edit.policyUnbound')}</Pill>}
      onClick={onCreate}
      actions={(
        <Button size="sm" variant="primary" icon={<PlusOutlined />} disabled={disabled} onClick={onCreate}>
          {t('pol.page.configureRouting')}
        </Button>
      )}
    />
  );
}
