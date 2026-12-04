import { useEffect, useMemo, useState } from 'react';
import { Space } from 'antd';
import { CopyOutlined, DeleteOutlined, PlusOutlined } from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import { PolicyService } from '../../bindings/relayloom/internal/desktop';
import type { RoutingPolicy } from '../../bindings/relayloom/internal/domain/resources/models';
import { read, ServiceError } from '../../shared/api';
import { useConfigurations, useRoutingPolicies, useRuleSets } from '../../shared/catalog';
import { t } from '../../shared/i18nCore';
import { invalidateScopes, queryScope } from '../../shared/queryKeys';
import { useAction, useWorkbench } from '../../shared/workbench';
import { ConfirmImpactModal, ObjectRow } from '../../ui/patterns';
import type { ConfirmCard } from '../../ui/patterns';
import { Button, IconButton, Metadata, Notice, Pill } from '../../ui/primitives';
import { CatalogPage } from '../../ui/templates';
import {
  PolicyCatalogShell,
  PolicyCopyModal,
  PolicyScopeNotice,
  policyDeleteImpacts,
} from '../policies/PolicyCatalog';
import { RoutingPolicyDetailPage } from './RoutingPolicyDetailPage';
import {
  buildRoutingCatalogItem,
  countPolicyReferences,
  filterRoutingCatalogItems,
  formatRoutingIssues,
  resolveRoutingScope,
  validatePolicyCopyName,
} from './presentation/routingViewModels';

/**
 * Workspace routing policy catalog + detail. Editing happens on the detail page
 * with a guarded draft; the catalog only navigates, copies and deletes.
 */
export function RoutingPoliciesPage() {
  const wb = useWorkbench();
  const action = useAction(queryScope.routingPolicies, queryScope.ruleSets, queryScope.configurations);
  const client = useQueryClient();
  const policiesQuery = useRoutingPolicies();
  const configsQuery = useConfigurations();
  const ruleSetsQuery = useRuleSets();

  const [search, setSearch] = useState('');
  const [creating, setCreating] = useState(false);
  const [copying, setCopying] = useState<RoutingPolicy>();
  const [notice, setNotice] = useState('');
  const [deleteConfirm, setDeleteConfirm] = useState<ConfirmCard>();

  const { fallbackMissingObject, locate, navigate } = wb;
  const returnTo = wb.intent.returnTo;
  const activeObjectId = wb.intent.page === 'routing' ? wb.intent.objectId : undefined;
  const configScopeId = wb.intent.page === 'routing' ? wb.intent.configScopeId : undefined;

  const policies = useMemo(() => policiesQuery.data ?? [], [policiesQuery.data]);
  const configurations = useMemo(() => configsQuery.data ?? [], [configsQuery.data]);

  const scopeConfig = configScopeId
    ? configurations.find((config) => config.id === configScopeId)
    : undefined;
  const scopeResolution = useMemo(
    () => resolveRoutingScope(scopeConfig, policies),
    [scopeConfig, policies],
  );
  const scopePolicyId = scopeResolution?.state === 'bound' ? scopeResolution.policy.id : undefined;
  const detailId = creating ? undefined : (activeObjectId ?? scopePolicyId);
  const detailPolicy = detailId ? policies.find((policy) => policy.id === detailId) : undefined;

  const items = useMemo(() => {
    const knownRuleSetIds = ruleSetsQuery.isSuccess
      ? new Set((ruleSetsQuery.data ?? []).map((set) => set.id))
      : undefined;
    return policies.map((policy) => buildRoutingCatalogItem(
      policy,
      countPolicyReferences(policy.id, configurations),
      knownRuleSetIds,
    ));
  }, [policies, configurations, ruleSetsQuery.data, ruleSetsQuery.isSuccess]);
  const filteredItems = useMemo(
    () => filterRoutingCatalogItems(items, search),
    [items, search],
  );

  useEffect(() => {
    if (!creating && activeObjectId && policiesQuery.isSuccess && !detailPolicy) {
      fallbackMissingObject('routing');
    }
  }, [creating, activeObjectId, policiesQuery.isSuccess, detailPolicy, fallbackMissingObject]);

  const backTarget = returnTo
    ?? (scopeConfig
      ? { page: 'configurations' as const, objectId: scopeConfig.id }
      : { page: 'routing' as const });
  const backLabel = returnTo
    ? (returnTo.page === 'configurations' ? t('nav.backToConfig') : t('nav.backToList'))
    : (scopeConfig ? t('nav.backToConfig') : t('nav.backToList'));

  function goBack() {
    if (creating) {
      // `creating` is local view state; only the unsaved-draft question matters.
      wb.guard(() => setCreating(false));
      return;
    }
    navigate(backTarget, { isReturn: true });
  }

  const locateTitle = creating ? t('pol.routing.newTitle') : detailPolicy?.name;
  const backObjectId = returnTo?.objectId ?? scopeConfig?.id;

  useEffect(() => {
    if (locateTitle) {
      locate({ title: locateTitle, close: goBack });
      return () => locate(undefined);
    }
    locate(undefined);
    return undefined;
  }, [locateTitle, backTarget.page, backObjectId, locate, navigate]);

  /** A guard-driven save updates the query cache synchronously; prefer it. */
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
        impacts: policyDeleteImpacts({
          usage,
          targetIds: impact.targetIds,
          configurations,
        }),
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

  async function copyPolicy(name: string) {
    if (!copying) return;
    const issues = validatePolicyCopyName(name);
    if (issues.length > 0) {
      // DetailModal renders ServiceError text; a plain Error would only read
      // as "disconnected", so surface the concrete validation message.
      throw new ServiceError({
        code: 'INVALID_INPUT',
        message: formatRoutingIssues(issues)[0],
        fieldIssues: null,
        diagnosticIds: null,
        retryable: false,
      });
    }
    await read(PolicyService.CopyRoutingPolicy({ id: copying.id, name: name.trim() }));
    setCopying(undefined);
    await invalidateScopes(
      client,
      queryScope.routingPolicies,
      queryScope.ruleSets,
      queryScope.configurations,
    );
  }

  const scopeNotice = (
    <PolicyScopeNotice
      page="routing"
      creating={creating}
      configScopeId={configScopeId}
      configsReady={configsQuery.isSuccess}
      scopeConfig={scopeConfig}
      scopeState={scopeResolution?.state}
    />
  );

  const copyModal = copying ? (
    <PolicyCopyModal
      title={t('pol.page.copyRouting')}
      sourceName={copying.name}
      close={() => setCopying(undefined)}
      save={copyPolicy}
    />
  ) : undefined;

  if (!creating && (detailPolicy || (activeObjectId && policiesQuery.isPending))) {
    if (!detailPolicy) {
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
          policy={detailPolicy}
          creating={false}
          backLabel={backLabel}
          onBack={goBack}
          onCopy={(selected) => setCopying(freshPolicy(selected))}
          onDelete={requestDelete}
          onCreated={() => undefined}
          ruleSets={ruleSetsQuery.data ?? []}
          configurations={configurations}
          loading={ruleSetsQuery.isPending || configsQuery.isPending}
          externalNotice={action.notice}
          externalBusy={action.busy}
        />
        <ConfirmImpactModal card={deleteConfirm} close={() => setDeleteConfirm(undefined)} />
        {copyModal}
      </>
    );
  }

  if (creating) {
    return (
      <>
        <RoutingPolicyDetailPage
          key="new"
          creating
          backLabel={t('nav.backToList')}
          onBack={goBack}
          onCopy={() => undefined}
          onDelete={() => undefined}
          onCreated={() => {
            setCreating(false);
            setNotice(t('pol.notice.created'));
          }}
          ruleSets={ruleSetsQuery.data ?? []}
          configurations={configurations}
          loading={ruleSetsQuery.isPending || configsQuery.isPending}
        />
        <ConfirmImpactModal card={deleteConfirm} close={() => setDeleteConfirm(undefined)} />
        {copyModal}
      </>
    );
  }

  return (
    <>
      <PolicyCatalogShell
        title={t('pol.page.routingTitle')}
        description={scopeConfig
          ? `${t('pol.page.routingDescription')} · ${t('pol.scope.context', { name: scopeConfig.name })}`
          : t('pol.page.routingDescription')}
        back={returnTo || scopeConfig ? { label: backLabel, onClick: goBack } : undefined}
        newLabel={t('pol.page.newRouting')}
        newDisabled={action.busy}
        onNew={() => {
          setSearch('');
          setCreating(true);
        }}
        search={items.length > 0 ? {
          value: search,
          placeholder: t('pol.page.searchRouting'),
          onChange: setSearch,
        } : undefined}
        notice={
          <>
            {action.notice}
            {notice && <Notice tone="success" title={notice} closable onClose={() => setNotice('')} />}
            {scopeNotice}
          </>
        }
        loading={policiesQuery.isPending || (Boolean(configScopeId) && configsQuery.isPending)}
        error={policiesQuery.error ?? configsQuery.error}
        empty={!policiesQuery.isPending && filteredItems.length === 0}
        emptyTitle={search ? t('pol.page.noMatchRouting') : t('pol.page.emptyRouting')}
        emptyDescription={search ? t('pol.page.tryAnother') : t('pol.page.emptyHint')}
        emptyAction={
          !search ? (
            <Button variant="primary" icon={<PlusOutlined />} onClick={() => setCreating(true)}>
              {t('pol.page.newRouting')}
            </Button>
          ) : undefined
        }
      >
        {filteredItems.length > 0 && (
          <div className="rl-ruleset-list">
            {filteredItems.map((item) => (
              <RoutingCatalogRow
                key={item.id}
                item={item}
                disabled={action.busy}
                onOpen={() => navigate({
                  page: 'routing',
                  objectId: item.id,
                  ...(configScopeId ? { configScopeId } : {}),
                  ...(returnTo ? { returnTo } : {}),
                })}
                onCopy={() => {
                  const policy = policies.find((entry) => entry.id === item.id);
                  if (policy) setCopying(policy);
                }}
                onDelete={() => {
                  const policy = policies.find((entry) => entry.id === item.id);
                  if (policy) requestDelete(policy);
                }}
              />
            ))}
          </div>
        )}
      </PolicyCatalogShell>

      <ConfirmImpactModal card={deleteConfirm} close={() => setDeleteConfirm(undefined)} />
      {copyModal}
    </>
  );
}

function RoutingCatalogRow({
  item,
  disabled,
  onOpen,
  onCopy,
  onDelete,
}: {
  item: ReturnType<typeof buildRoutingCatalogItem>;
  disabled: boolean;
  onOpen: () => void;
  onCopy: () => void;
  onDelete: () => void;
}) {
  return (
    <ObjectRow
      title={item.name}
      description={t('pol.page.finalSummary', { name: item.finalName })}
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
            t('pol.page.referenceCount', { count: item.referenceCount }),
            t('pol.page.effectiveRuleCount', { count: item.effectiveRuleCount }),
          ]}
        />
      )}
      detail={<Pill tone="muted">{t('pol.routing.finalBadge')}</Pill>}
      onClick={onOpen}
      actions={(
        <>
          <IconButton
            title={t('pol.action.copy')}
            icon={<CopyOutlined />}
            disabled={disabled}
            onClick={onCopy}
          />
          <IconButton
            title={t('pol.action.delete')}
            danger
            icon={<DeleteOutlined />}
            disabled={disabled}
            onClick={onDelete}
          />
        </>
      )}
    />
  );
}
