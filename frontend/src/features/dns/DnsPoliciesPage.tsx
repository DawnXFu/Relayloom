import { useCallback, useEffect, useMemo, useState } from 'react';
import { Select, Space } from 'antd';
import { DeleteOutlined, PlusOutlined } from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import { PolicyService } from '../../bindings/relayloom/internal/desktop';
import type { Configuration, DnsPolicy } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { useConfigurations, useDnsPolicies, useRuleSets } from '../../shared/catalog';
import { t } from '../../shared/i18nCore';
import { invalidateScopes, queryScope } from '../../shared/queryKeys';
import { useAction, useWorkbench } from '../../shared/workbench';
import { useScopedPolicyPage } from '../../shared/useScopedPolicyPage';
import { ConfirmImpactModal, ObjectRow, PageToolbar } from '../../ui/patterns';
import type { ConfirmCard } from '../../ui/patterns';
import { Button, IconButton, Metadata, Notice, Pill, Search } from '../../ui/primitives';
import { CatalogPage, CollectionPage } from '../../ui/templates';
import { DnsPolicyDetailPage } from './DnsPolicyDetailPage';
import { buildDnsCatalogItem } from './presentation/dnsViewModels';

/**
 * Configuration-private DNS policy view: lists configurations with their owned
 * DNS policies (filtered by config scope like GroupsPage and RoutingPoliciesPage)
 * and opens the full-page editor bound to the owning configuration.
 */
export function DnsPoliciesPage() {
  const wb = useWorkbench();
  const action = useAction(queryScope.dnsPolicies, queryScope.ruleSets, queryScope.configurations);
  const client = useQueryClient();
  const policiesQuery = useDnsPolicies();
  const configsQuery = useConfigurations();
  const ruleSetsQuery = useRuleSets();

  const [scope, setScope] = useState<string>(() => wb.intent.configScopeId ?? 'all');
  const [search, setSearch] = useState('');
  const [creatingForConfigId, setCreatingForConfigId] = useState<string>();
  const [notice, setNotice] = useState('');
  const [deleteConfirm, setDeleteConfirm] = useState<ConfirmCard>();

  const { fallbackMissingObject } = wb;
  const returnTo = wb.intent.returnTo;
  const activeObjectId = wb.intent.page === 'dns' ? wb.intent.objectId : undefined;
  const configScopeId = wb.intent.page === 'dns' ? wb.intent.configScopeId : undefined;

  const policies = useMemo(() => policiesQuery.data ?? [], [policiesQuery.data]);
  const configurations = useMemo(() => configsQuery.data ?? [], [configsQuery.data]);

  useEffect(() => {
    if (configScopeId) {
      setScope(configScopeId);
    } else if (wb.isReturnNavigation && wb.intent.page === 'dns') {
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
  const scopePolicy = scopeConfig?.dnsPolicyRef
    ? policyById.get(scopeConfig.dnsPolicyRef)
    : undefined;

  const autoCreateConfig = (!creatingForConfigId && !activeObjectId && scopeConfig && !scopePolicy && policiesQuery.isSuccess)
    ? scopeConfig
    : undefined;

  const detailId = (creatingForConfigId || autoCreateConfig) ? undefined : (activeObjectId ?? scopePolicy?.id);
  const detailPolicy = detailId ? policyById.get(detailId) : undefined;
  const detailOwner = detailPolicy
    ? (configById.get(detailPolicy.configId)
      ?? configurations.find((cfg) => cfg.dnsPolicyRef === detailPolicy.id)
      ?? scopeConfig)
    : undefined;

  const activeCreateConfig = creatingForConfigId
    ? configById.get(creatingForConfigId)
    : autoCreateConfig;

  useEffect(() => {
    if (!activeCreateConfig && activeObjectId && policiesQuery.isSuccess && !detailPolicy) {
      fallbackMissingObject('dns');
    }
  }, [activeCreateConfig, activeObjectId, policiesQuery.isSuccess, detailPolicy, fallbackMissingObject]);

  const locateTitle = activeCreateConfig ? t('pol.dns.newTitle') : detailPolicy?.name;
  const cancelCreate = useCallback(() => setCreatingForConfigId(undefined), []);
  const scopedPage = useScopedPolicyPage({
    page: 'dns',
    configurations,
    configScope: scopeConfig,
    returnTo,
    locateTitle,
    isCreating: Boolean(creatingForConfigId),
    cancelCreate,
  });
  const { backTarget, backLabel, goBack, navigate, navigateAfterCreate, deleteImpacts } = scopedPage;

  function freshPolicy(policy: DnsPolicy): DnsPolicy {
    const cached = client.getQueryData<DnsPolicy[]>(['dnsPolicies']);
    return cached?.find((item) => item.id === policy.id) ?? policy;
  }

  function requestDelete(stale: DnsPolicy) {
    const policy = freshPolicy(stale);
    action.run(async () => {
      const impact = await read(PolicyService.GetDnsPolicyDeleteImpact({
        id: policy.id,
        expectedRevision: policy.revision ?? '',
      }));
      const usage = impact.usage ?? [];
      setDeleteConfirm({
        title: t('pol.page.deleteDns'),
        subject: policy.name,
        description: usage.length > 0 ? t('pol.page.deleteDescribe') : t('pol.page.noDirectRefs'),
        impacts: deleteImpacts(usage, impact.targetIds),
        tone: 'danger',
        confirmText: t('pol.action.confirmDelete'),
        onConfirm: async () => {
          await read(PolicyService.DeleteDnsPolicy({
            id: policy.id,
            expectedRevision: impact.revision,
            token: impact.token,
            confirmed: true,
          }));
          if (detailPolicy?.id === policy.id) navigate(backTarget, { isReturn: true });
          await invalidateScopes(
            client,
            queryScope.dnsPolicies,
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
      const pol = cfg.dnsPolicyRef ? policyById.get(cfg.dnsPolicyRef) : undefined;
      return cfg.name.toLocaleLowerCase().includes(q)
        || (pol?.name.toLocaleLowerCase().includes(q) ?? false);
    });
  }, [configurations, scope, search, policyById]);

  if (!activeCreateConfig && (detailPolicy || (activeObjectId && policiesQuery.isPending))) {
    if (!detailPolicy || !detailOwner) {
      return (
        <CatalogPage
          title={t('pol.page.dnsTitle')}
          description={t('pol.page.dnsDescription')}
          loading
        />
      );
    }
    return (
      <>
        <DnsPolicyDetailPage
          key={detailPolicy.id}
          ownerConfig={detailOwner}
          policy={detailPolicy}
          creating={false}
          backLabel={backLabel}
          onBack={goBack}
          onDelete={requestDelete}
          onCreated={() => undefined}
          ruleSets={ruleSetsQuery.data ?? []}
          ruleSetsReady={ruleSetsQuery.isSuccess}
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
        <DnsPolicyDetailPage
          key={`new-${activeCreateConfig.id}`}
          ownerConfig={activeCreateConfig}
          creating
          backLabel={backLabel}
          onBack={goBack}
          onDelete={() => undefined}
          onCreated={(saved) => {
            setCreatingForConfigId(undefined);
            setNotice(t('pol.dns.notice.created'));
            navigateAfterCreate(saved.id, activeCreateConfig.id);
          }}
          ruleSets={ruleSetsQuery.data ?? []}
          ruleSetsReady={ruleSetsQuery.isSuccess}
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
        title={t('pol.page.dnsTitle')}
        description={t('pol.page.dnsDescription')}
        back={returnTo || scopeConfig ? { label: backLabel, onClick: goBack } : undefined}
        toolbar={configurations.length > 0 ? (
          <PageToolbar
            search={(
              <Search
                value={search}
                placeholder={t('pol.page.searchDns')}
                onChange={setSearch}
              />
            )}
            filters={(
              <Select
                size="small"
                aria-label={t('pol.page.dnsTitle')}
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
        emptyTitle={search ? t('pol.page.noMatchDns') : t('pol.page.emptyNoConfigs')}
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
              const policy = cfg.dnsPolicyRef ? policyById.get(cfg.dnsPolicyRef) : undefined;
              if (!policy) {
                return (
                  <UnboundDnsRow
                    key={cfg.id}
                    config={cfg}
                    disabled={action.busy}
                    onCreate={() => setCreatingForConfigId(cfg.id)}
                  />
                );
              }
              const item = buildDnsCatalogItem(policy, 1, knownRuleSetIds);
              return (
                <ObjectRow
                  key={cfg.id}
                  title={cfg.name}
                  description={`${policy.name} · ${t('pol.page.defaultResolver', { name: item.defaultResolverName })}`}
                  status={(
                    <Space size={6} wrap>
                      <Pill tone="accent">{item.modeLabel}</Pill>
                      {item.upstreamMissing && <Pill tone="warn">{t('pol.dns.noUpstream')}</Pill>}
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
                        t('pol.page.resolverCount', { count: item.resolverCount }),
                        t('pol.page.matchCount', { count: item.matchCount }),
                      ]}
                    />
                  )}
                  onClick={() => navigate({
                    page: 'dns',
                    objectId: policy.id,
                    configScopeId: cfg.id,
                    returnTo: returnTo ?? { page: 'dns' },
                  })}
                  actions={(
                    <IconButton
                      title={t('pol.action.delete')}
                      danger
                      icon={<DeleteOutlined />}
                      disabled={action.busy}
                      onClick={() => requestDelete(policy)}
                    />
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

function UnboundDnsRow({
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
      description={t('cfg.config.dns.nativeDefault')}
      status={<Pill tone="muted">{t('cfg.detail.edit.policyUnbound')}</Pill>}
      onClick={onCreate}
      actions={(
        <Button size="sm" variant="primary" icon={<PlusOutlined />} disabled={disabled} onClick={onCreate}>
          {t('pol.page.configureDns')}
        </Button>
      )}
    />
  );
}
