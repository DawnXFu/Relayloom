import { useEffect, useState } from 'react';
import { App, Checkbox, Input, Radio, Space } from 'antd';
import { ImportOutlined } from '@ant-design/icons';
import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { ConfigService, PolicyService } from '../../bindings/relayloom/internal/desktop';
import type { Configuration } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { useConfigurations, useDnsPolicies, useRoutingPolicies } from '../../shared/catalog';
import { canCopySubscriptionLANURL, useGatewayStatus } from '../../shared/useGatewayStatus';
import { t } from '../../shared/i18nCore';
import { loadConfigSearch, persistConfigSearch } from '../../shared/navigation';
import { queryKeys, queryScope, invalidateScopes } from '../../shared/queryKeys';
import { useAction, useWorkbench } from '../../shared/workbench';
import { ConfirmImpactModal, DetailModal, PageToolbar, ScopeTags } from '../../ui/patterns';
import type { ConfirmCard } from '../../ui/patterns';
import { Button, Field, Search } from '../../ui/primitives';
import { CollectionPage } from '../../ui/templates';
import { CompositionDetailPage } from './CompositionDetailPage';
import { ConfigurationImportModal } from './ConfigImports';
import { createEmptyConfig, standardPresetRoutingPolicy } from './configHelpers';
import type { ConfigPreset } from './configHelpers';
import { ConfigurationCard } from './presentation/ConfigurationCard';
import type { ClientDeliveryTile } from './presentation/ConfigurationCard';
import { buildConfigurationSummary } from './presentation/configurationViewModels';
import type { ArtifactLike } from './presentation/configurationViewModels';
import { clientName, DELIVERY_CLIENTS, formatOptionLabel } from './deliveryClients';
import { TargetBadgeFormats } from './targetFormats';

export function NodeConfigurations() {
  const data = useConfigurations();
  const query = useQueryClient();
  const wb = useWorkbench();
  const action = useAction(
    queryScope.configurations, queryScope.artifact, queryScope.subscription,
    queryScope.ruleSets, queryScope.routingPolicies, queryScope.dnsPolicies,
  );
  const refresh = () => invalidateScopes(
    query, queryScope.configurations, queryScope.artifact, queryScope.subscription,
    queryScope.ruleSets, queryScope.routingPolicies, queryScope.dnsPolicies,
  );

  const [search, setSearch] = useState(() => loadConfigSearch());
  const [create, setCreate] = useState(false);
  const [importing, setImporting] = useState(false);
  const [importNotice, setImportNotice] = useState<{ id: string; summary: string; issues: string[] }>();
  const [copy, setCopy] = useState<Configuration>();
  const [removing, setRemoving] = useState<ConfirmCard>();
  const [refreshingId, setRefreshingId] = useState<string>();

  const { fallbackMissingObject, locate, navigate } = wb;
  const activeObjectId = wb.intent.page === 'configurations' ? wb.intent.objectId : undefined;
  const selected = activeObjectId ? data.data?.find((cfg) => cfg.id === activeObjectId) : undefined;

  useEffect(() => {
    if (data.isSuccess && activeObjectId && !selected) {
      fallbackMissingObject('configurations');
    }
  }, [data.isSuccess, activeObjectId, selected, fallbackMissingObject]);

  useEffect(() => {
    if (selected) {
      locate({
        title: selected.name,
        close: () => navigate(wb.intent.returnTo ?? { page: 'configurations' }, { isReturn: true }),
      });
      return () => locate(undefined);
    }
    locate(undefined);
  }, [selected?.id, selected?.name, wb.intent.returnTo, locate, navigate]);

  const trimmedSearch = search.trim().toLocaleLowerCase();
  const rows = (data.data ?? []).filter((cfg) =>
    !trimmedSearch || cfg.name.toLocaleLowerCase().includes(trimmedSearch),
  );

  function openConfig(id: string) {
    wb.navigate({ page: 'configurations', objectId: id });
  }

  function remove(cfg: Configuration) {
    setRemoving({
      title: t('cfg.config.delete.title'),
      subject: cfg.name,
      description: t('cfg.config.delete.description'),
      detail: (
        <>
          <div><strong>{t('cfg.config.delete.removed')}</strong></div>
          <ScopeTags items={(cfg.targets ?? []).map((target) => TargetBadgeFormats[target.format] ?? target.format)} />
        </>
      ),
      confirmText: t('cfg.config.delete.confirm'),
      onConfirm: async () => {
        await read(ConfigService.DeleteConfiguration({ configId: cfg.id, expectedRevision: cfg.revision, confirmed: true }));
        if (activeObjectId === cfg.id) wb.navigate({ page: 'configurations' }, { isReturn: true });
        await refresh();
      },
    });
  }

  if (selected) {
    return (
      <CompositionDetailPage
        key={selected.id}
        cfg={selected}
        onClose={() => wb.navigate(wb.intent.returnTo ?? { page: 'configurations' }, { isReturn: true })}
        importNotice={importNotice?.id === selected.id ? importNotice : undefined}
        clearNotice={() => setImportNotice(undefined)}
      />
    );
  }

  return (
    <>
      <CollectionPage
        className="rl-cfg-collection"
        title={t('nav.configurations')}
        actions={
          <Space wrap>
            <Button onClick={() => wb.guard(() => setCreate(true))}>
              {t('cfg.config.create')}
            </Button>
            <Button variant="primary" icon={<ImportOutlined />} onClick={() => wb.guard(() => setImporting(true))}>
              {t('cfg.import.action')}
            </Button>
          </Space>
        }
        toolbar={
          ((data.data?.length ?? 0) > 0 || search) ? (
            <PageToolbar
              search={
                <Search
                  value={search}
                  placeholder={t('cfg.config.search')}
                  onChange={(value) => {
                    setSearch(value);
                    persistConfigSearch(value);
                  }}
                />
              }
            />
          ) : undefined
        }
        notice={action.notice}
        error={data.error}
        loading={data.isPending}
        empty={!rows.length}
        emptyTitle={search ? t('cfg.config.empty.search') : t('cfg.config.empty.none')}
        emptyDescription={search ? t('cfg.config.empty.searchHint') : t('cfg.config.empty.hint')}
        emptyAction={
          !search ? (
            <Space wrap>
              <Button onClick={() => wb.guard(() => setCreate(true))}>
                {t('cfg.config.create')}
              </Button>
              <Button variant="primary" icon={<ImportOutlined />} onClick={() => wb.guard(() => setImporting(true))}>
                {t('cfg.import.action')}
              </Button>
            </Space>
          ) : undefined
        }
      >
        <div className="rl-cfg-grid">
          {rows.map((cfg) => (
            <ConfigurationCardItem
              key={cfg.id}
              cfg={cfg}
              refreshing={refreshingId === cfg.id}
              busy={action.busy}
              onManage={() => openConfig(cfg.id)}
              onToggleSubscription={(enabled) => {
                const targets = cfg.targets ?? [];
                if (targets.length === 0) return;
                action.run(async () => {
                  await Promise.all(
                    targets.map((target) =>
                      read(ConfigService.SetSubscriptionEnabled({ id: target.id, enabled })),
                    ),
                  );
                });
              }}
              onRefreshRemote={() => {
                setRefreshingId(cfg.id);
                action.run(async () => {
                  try {
                    await read(ConfigService.RefreshConfiguration({ configId: cfg.id }));
                  } finally {
                    setRefreshingId(undefined);
                  }
                });
              }}
              onCopy={() => wb.guard(() => setCopy(cfg))}
              onDelete={() => wb.guard(() => remove(cfg))}
            />
          ))}
        </div>
      </CollectionPage>

      {importing && (
        <ConfigurationImportModal
          close={() => setImporting(false)}
          onImported={(config, summary, issues) => {
            setImporting(false);
            query.setQueryData<Configuration[]>(['configurations'], (current) => [...(current ?? []), config]);
            setImportNotice({ id: config.id, summary, issues });
            openConfig(config.id);
            void refresh();
          }}
        />
      )}

      {create && (
        <DetailModal
          title={t('cfg.config.create')}
          width={540}
          initial={{ name: '', preset: 'standard' as ConfigPreset, formats: ['mihomo', 'singbox', 'uri_base64'] as string[] }}
          close={() => setCreate(false)}
          save={async (value) => {
            const definition = createEmptyConfig(value.name.trim(), value.formats, value.preset);
            const cfg = await read(ConfigService.Create({ definition }));
            if (value.preset === 'standard') {
              await read(PolicyService.CreateRoutingPolicy({
                definition: standardPresetRoutingPolicy(cfg.id),
                expectedRevision: '',
              }));
            }
            await refresh();
            openConfig(cfg.id);
          }}
        >
          {(value, set) => (
            <>
              <Field label={t('cfg.config.field.displayName')}>
                <Input
                  autoFocus
                  placeholder={t('cfg.config.field.displayName')}
                  value={value.name}
                  onChange={(e) => set({ ...value, name: e.target.value })}
                />
              </Field>
              <Field label={t('cfg.config.field.preset')}>
                <Radio.Group value={value.preset} onChange={(e) => set({ ...value, preset: e.target.value as ConfigPreset })}>
                  <Radio value="standard">{t('cfg.config.preset.standard')}</Radio>
                  <Radio value="blank">{t('cfg.config.preset.blank')}</Radio>
                </Radio.Group>
              </Field>
              <Field label={t('cfg.config.field.clients')}>
                <Checkbox.Group
                  value={value.formats}
                  options={Object.keys(TargetBadgeFormats).map((format) => ({
                    value: format,
                    label: formatOptionLabel(format),
                  }))}
                  onChange={(selectedFormats) => set({ ...value, formats: selectedFormats.map(String) })}
                />
              </Field>
            </>
          )}
        </DetailModal>
      )}

      {copy && (
        <DetailModal
          title={t('cfg.config.copy.title')}
          initial={t('cfg.config.copy.defaultName', { name: copy.name })}
          close={() => setCopy(undefined)}
          save={async (name) => {
            const cfg = await read(ConfigService.Copy({ id: copy.id, expectedRevision: copy.revision, name }));
            await refresh();
            openConfig(cfg.id);
          }}
        >
          {(name, set) => (
            <Field label={t('cfg.config.field.displayName')}>
              <Input value={name} onChange={(e) => set(e.target.value)} />
            </Field>
          )}
        </DetailModal>
      )}

      <ConfirmImpactModal card={removing} close={() => setRemoving(undefined)} />
    </>
  );
}

function ConfigurationCardItem({
  cfg,
  refreshing,
  busy,
  onManage,
  onToggleSubscription,
  onRefreshRemote,
  onCopy,
  onDelete,
}: {
  cfg: Configuration;
  refreshing: boolean;
  busy: boolean;
  onManage: () => void;
  onToggleSubscription: (enabled: boolean) => void;
  onRefreshRemote: () => void;
  onCopy: () => void;
  onDelete: () => void;
}) {
  const { message } = App.useApp();
  const gateway = useGatewayStatus();
  const tree = useQuery({
    queryKey: queryKeys.configurationTree(cfg.id),
    queryFn: () => read(ConfigService.GetConfigurationTree({ configId: cfg.id })),
  });
  const routingPolicies = useRoutingPolicies();
  const dnsPolicies = useDnsPolicies();
  const targets = cfg.targets ?? [];
  const artifactQueries = useQueries({
    queries: targets.map((target) => ({
      queryKey: queryKeys.artifact(target.id),
      queryFn: () => read(ConfigService.GetArtifactStatus({ id: target.id })),
    })),
  });
  const subscriptionQueries = useQueries({
    queries: targets.map((target) => ({
      queryKey: queryKeys.subscription(target.id),
      queryFn: () => read(ConfigService.GetSubscriptionStatus({ id: target.id })),
    })),
  });

  const artifactMap: Record<string, ArtifactLike | undefined> = {};
  const subStateByTargetId: Record<string, string | undefined> = {};
  targets.forEach((target, index) => {
    const item = artifactQueries[index];
    if (item) {
      if (item.isError) {
        artifactMap[target.id] = { readError: true };
      } else if (item.data) {
        artifactMap[target.id] = {
          state: item.data.state,
          digest: item.data.digest,
          lastSuccess: item.data.lastSuccess,
          diagnostics: item.data.diagnostics,
        };
      }
    }
    subStateByTargetId[target.id] = subscriptionQueries[index]?.data?.state;
  });

  const routingPolicy = cfg.routingPolicyRef
    ? (routingPolicies.data ?? []).find((policy) => policy.id === cfg.routingPolicyRef)
    : undefined;
  const dnsPolicy = cfg.dnsPolicyRef
    ? (dnsPolicies.data ?? []).find((policy) => policy.id === cfg.dnsPolicyRef)
    : undefined;
  const summary = buildConfigurationSummary(
    cfg,
    tree.data,
    artifactMap,
    TargetBadgeFormats,
    routingPolicy,
    dnsPolicy,
  );

  const targetByFormat = new Map(targets.map((target) => [target.format, target]));
  const healthByTargetId = new Map(summary.targets.map((item) => [item.id, item]));
  const clientTiles: ClientDeliveryTile[] = DELIVERY_CLIENTS.flatMap((client) => {
    const target = targetByFormat.get(client.format);
    if (!target) return [];
    return [{
      client,
      targetId: target.id,
      health: healthByTargetId.get(target.id),
      subscriptionEnabled: subStateByTargetId[target.id] === 'enabled',
    }];
  });

  const subscriptionEnabled = targets.some((target) => subStateByTargetId[target.id] === 'enabled');
  const subscriptionDisabled = targets.length === 0
    || (targets.length > 0 && targets.every((target) => subStateByTargetId[target.id] === 'unavailable'));

  async function handleCopyClientUrl(tile: ClientDeliveryTile): Promise<boolean> {
    if (!tile.subscriptionEnabled) {
      void message.info(t('cfg.client.copyNeedEnable'));
      return false;
    }
    try {
      const url = canCopySubscriptionLANURL(gateway, tile.subscriptionEnabled)
        ? await read(ConfigService.GetSubscriptionLANURL({ id: tile.targetId }))
        : await read(ConfigService.GetSubscriptionURL({ id: tile.targetId }));
      await navigator.clipboard.writeText(url);
      void message.success(t('cfg.client.copied', { client: clientName(tile.client) }));
      return true;
    } catch {
      void message.error(t('ui.address.copyFailed'));
      return false;
    }
  }

  return (
    <ConfigurationCard
      summary={summary}
      clientTiles={clientTiles}
      subscriptionEnabled={subscriptionEnabled}
      subscriptionDisabled={subscriptionDisabled}
      refreshing={refreshing}
      busy={busy}
      onManage={onManage}
      onToggleSubscription={onToggleSubscription}
      onCopyClientUrl={handleCopyClientUrl}
      onRefreshRemote={onRefreshRemote}
      onCopy={onCopy}
      onDelete={onDelete}
    />
  );
}
