import { useEffect, useMemo, useRef, useState } from 'react';
import { Select, Space } from 'antd';
import { ImportOutlined, StopOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { useInfiniteQuery, useQueries, useQueryClient } from '@tanstack/react-query';
import { ConfigService, SourceService } from '../../bindings/relayloom/internal/desktop';
import type { DefinitionSummary, SourceSummary } from '../../bindings/relayloom/internal/desktop/models';
import type { Configuration } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { useConfigurations } from '../../shared/catalog';
import { t } from '../../shared/i18nCore';
import { queryKeys, queryScope, invalidateScopes } from '../../shared/queryKeys';
import { useAction, useWorkbench } from '../../shared/workbench';
import { ConfirmImpactModal, DetailModal, PageToolbar, SectionGroup } from '../../ui/patterns';
import type { ConfirmCard } from '../../ui/patterns';
import { Button, Notice, Search } from '../../ui/primitives';
import { CollectionPage } from '../../ui/templates';
import { OwnedResourceImportModal } from '../../shared/OwnedResourceImportModal';
import { useOwnedResourceAction } from '../../shared/ownedResourceAction';
import { matchesSourceSearch } from './presentation/nodeCardModel';
import { ManualEditor, SourceEditor } from './SourceEditor';
import { DependencySummary, previewNodeRemoval } from './sourceImpact';
import { SourceImportModal } from './SourceImportModal';
import { SourcesBody } from './SourcesBody';
import type { SourceConfigSection } from './SourcesBody';
import { useSourceDetection } from './useSourceDetection';

export function SourcesPage() {
  const wb = useWorkbench();
  const action = useAction(
    queryScope.sources, queryScope.configurations, queryScope.artifact,
    queryScope.detection, queryScope.diagnostics, queryScope.tasks,
  );
  const ownedAction = useOwnedResourceAction();
  const client = useQueryClient();
  const refreshSources = () => invalidateScopes(
    client, queryScope.sources, queryScope.configurations, queryScope.artifact,
    queryScope.detection, queryScope.diagnostics,
  );

  const configs = useConfigurations();
  const sourcesQuery = useInfiniteQuery({
    queryKey: queryKeys.sources(),
    initialPageParam: '',
    queryFn: ({ pageParam }) => read(SourceService.List({ cursor: pageParam })),
    getNextPageParam: (page) => page.nextCursor || undefined,
  });

  const [scope, setScope] = useState<string>(() => wb.intent.configScopeId ?? 'all');
  const [search, setSearch] = useState('');
  const [opened, setOpened] = useState<string>();
  const [editingSource, setEditingSource] = useState<SourceSummary>();
  const [editingNode, setEditingNode] = useState<{ definition: DefinitionSummary; sourceId: string }>();
  const [importingStandalone, setImportingStandalone] = useState(false);
  const [importingOwnedConfig, setImportingOwnedConfig] = useState<Configuration>();
  const [importNotice, setImportNotice] = useState<string>();
  const [standaloneConfirm, setStandaloneConfirm] = useState<ConfirmCard>();

  const {
    tasks,
    hasActiveKernel,
    activeTask,
    detectScope,
    detectDefinition,
    cancelTask,
    pendingDefs,
    pendingScope,
    kernelGuide,
    closeKernelGuide,
  } = useSourceDetection();

  const { fallbackMissingObject } = wb;

  useEffect(() => {
    if (wb.intent.configScopeId) {
      setScope(wb.intent.configScopeId);
    } else if (wb.isReturnNavigation && wb.intent.page === 'sources') {
      setScope('all');
    }
  }, [wb.intent.configScopeId, wb.isReturnNavigation, wb.intent.page]);

  const configList = useMemo(() => configs.data ?? [], [configs.data]);

  useEffect(() => {
    if (configs.isSuccess && scope !== 'all' && !configList.some((cfg) => cfg.id === scope)) {
      setScope('all');
    }
  }, [configs.isSuccess, configList, scope]);

  const scopedConfigs = useMemo(
    () => (scope === 'all' ? configList : configList.filter((cfg) => cfg.id === scope)),
    [configList, scope],
  );

  const treeQueries = useQueries({
    queries: scopedConfigs.map((cfg) => ({
      queryKey: queryKeys.configurationTree(cfg.id),
      queryFn: () => read(ConfigService.GetConfigurationTree({ configId: cfg.id })),
    })),
  });

  const standaloneSources = useMemo(
    () => sourcesQuery.data?.pages.flatMap((page) => page.items ?? []) ?? [],
    [sourcesQuery.data],
  );
  const filteredStandalone = useMemo(
    () => standaloneSources.filter((src) => matchesSourceSearch(search, src.name)),
    [standaloneSources, search],
  );

  const configSections: SourceConfigSection[] = scopedConfigs.map((cfg, index) => {
    const tree = treeQueries[index]?.data;
    const loading = Boolean(treeQueries[index]?.isPending);
    const error = treeQueries[index]?.error;
    const allSources = tree?.sources ?? [];
    const filteredSources = allSources.filter((src) => matchesSourceSearch(search, src.name, src.nodes ?? []));
    return { cfg, tree, loading, error, allSources, filteredSources };
  });

  const treesPending = treeQueries.some((q) => q.isPending);
  const ownedSourceIdsKey = configSections.map((sec) => sec.allSources.map((src) => src.id).join(',')).join('|');
  const standaloneIdsKey = useMemo(() => standaloneSources.map((src) => src.id).join(','), [standaloneSources]);
  const reconciledObjectRef = useRef<string | undefined>(undefined);

  useEffect(() => {
    const targetId = wb.intent.objectId;
    if (!targetId) {
      reconciledObjectRef.current = undefined;
      return;
    }
    if (reconciledObjectRef.current === targetId) return;
    if (!configs.isSuccess || !sourcesQuery.isSuccess || treesPending) return;
    reconciledObjectRef.current = targetId;
    const ownedIds = new Set(ownedSourceIdsKey.split(/[,|]/).filter(Boolean));
    const standaloneIds = new Set(standaloneIdsKey.split(',').filter(Boolean));
    if (standaloneIds.has(targetId) || ownedIds.has(targetId)) {
      setOpened(targetId);
    } else {
      fallbackMissingObject('sources');
    }
  }, [
    wb.intent.objectId,
    configs.isSuccess,
    sourcesQuery.isSuccess,
    treesPending,
    ownedSourceIdsKey,
    standaloneIdsKey,
    fallbackMissingObject,
  ]);

  const selectedConfig = scope !== 'all' ? configList.find((cfg) => cfg.id === scope) : undefined;
  const showStandaloneSection = scope === 'all' && (filteredStandalone.length > 0 || (configList.length === 0 && !search));
  const visibleConfigCount = configSections.filter((sec) => (
    scope !== 'all'
    || sec.loading
    || Boolean(sec.error)
    || sec.filteredSources.length > 0
    || (!search && Boolean(sec.tree?.suppressed?.length))
  )).length;

  const hasAnyVisibleContent = visibleConfigCount > 0 || showStandaloneSection;
  const anyLoading = configs.isPending || (sourcesQuery.isPending && configList.length === 0);
  const allTask = activeTask('all');
  const returnTo = wb.intent.returnTo;

  function previewDeleteStandalone(row: SourceSummary) {
    action.run(async () => {
      const impact = await read(SourceService.PreviewDelete({ id: row.id, expectedRevision: row.revision }));
      setStandaloneConfirm({
        title: t('src.delete.title'),
        subject: row.name,
        description: t('src.delete.description', { entries: impact.entryCount ?? 0, nodes: impact.nodeCount ?? 0 }),
        detail: <DependencySummary groups={impact.groupIds ?? []} configurations={impact.configurationIds ?? []} />,
        confirmText: t('src.delete.confirm'),
        onConfirm: async () => {
          await read(SourceService.Delete({ token: impact.token }));
          setOpened((id) => (id === row.id ? undefined : id));
          await refreshSources();
        },
      });
    });
  }

  function previewDeleteStandaloneNode(definition: DefinitionSummary, sourceId: string) {
    action.run(async () => {
      const { card } = await previewNodeRemoval(definition, sourceId, () => refreshSources());
      setStandaloneConfirm(card);
    });
  }

  const scopeOptions = [
    { value: 'all', label: t('src.scope.all') },
    ...configList.map((cfg) => ({ value: cfg.id, label: cfg.name })),
  ];

  const primaryImportAction = selectedConfig ? (
    <Button
      variant="primary"
      icon={<ImportOutlined />}
      onClick={() => setImportingOwnedConfig(selectedConfig)}
    >
      {t('cfg.owned.importSource')}
    </Button>
  ) : (
    <Button variant="primary" icon={<ImportOutlined />} onClick={() => setImportingStandalone(true)}>
      {t('src.import.open')}
    </Button>
  );

  return (
    <>
      <CollectionPage
        title={t('nav.sources')}
        description={selectedConfig ? t('nav.shell.scopedConfig', { name: selectedConfig.name }) : t('src.page.description')}
        back={returnTo ? {
          label: returnTo.page === 'configurations' ? t('nav.backToConfig') : t('nav.backToList'),
          onClick: () => wb.navigate(returnTo, { isReturn: true }),
        } : undefined}
        actions={
          <Space wrap>
            {allTask ? (
              <Button variant="danger" icon={<StopOutlined />} onClick={() => void cancelTask(allTask.id)}>
                {t('src.detect.stopAll', { done: allTask.progress, total: allTask.total })}
              </Button>
            ) : (
              <Button icon={<ThunderboltOutlined />} onClick={() => detectScope('all')}>
                {t('src.detect.all')}
              </Button>
            )}
            {primaryImportAction}
          </Space>
        }
        toolbar={
          <PageToolbar
            search={
              <Search
                value={search}
                placeholder={t('src.search.placeholder')}
                onChange={setSearch}
              />
            }
            filters={
              configList.length > 0 ? (
                <Select
                  className="rl-toolbar-select"
                  aria-label={t('src.scope.selectAria')}
                  value={scope}
                  options={scopeOptions}
                  popupMatchSelectWidth={false}
                  onChange={setScope}
                />
              ) : undefined
            }
          />
        }
        notice={
          <>
            {action.notice}
            {ownedAction.action.notice}
            {importNotice && (
              <Notice tone="warning" title={importNotice} closable onClose={() => setImportNotice(undefined)} />
            )}
            {!hasActiveKernel && (
              <Notice
                tone="warning"
                title={t('src.kernelGuide.inlineTitle')}
                description={t('src.kernelGuide.inlineDesc')}
                action={
                  <Button
                    size="sm"
                    variant="primary"
                    onClick={() => wb.navigate({
                      page: 'settings',
                      returnTo: { page: 'sources', ...(selectedConfig ? { configScopeId: selectedConfig.id } : {}) },
                    })}
                  >
                    {t('src.kernelGuide.goSettings')}
                  </Button>
                }
              />
            )}
          </>
        }
        loading={anyLoading}
        error={configs.error ?? sourcesQuery.error}
        empty={!anyLoading && !hasAnyVisibleContent}
        emptyTitle={search || scope !== 'all' ? t('src.empty.filtered') : t('src.empty.title')}
        emptyDescription={search || scope !== 'all' ? t('src.empty.filteredHint') : t('src.empty.subtext')}
        emptyAction={!search ? primaryImportAction : undefined}
        footer={
          scope === 'all' && sourcesQuery.hasNextPage ? (
            <div>
              <Button onClick={() => void sourcesQuery.fetchNextPage()}>{t('src.loadMore')}</Button>
            </div>
          ) : undefined
        }
      >
        <SourcesBody
          scope={scope}
          selectedConfig={selectedConfig}
          configList={configList}
          configSections={configSections}
          showStandaloneSection={showStandaloneSection}
          filteredStandalone={filteredStandalone}
          search={search}
          opened={opened}
          tasks={tasks}
          pendingDefs={pendingDefs}
          pendingScope={pendingScope}
          activeTask={activeTask}
          action={action}
          ownedAction={ownedAction}
          onToggle={(id) => setOpened((current) => (current === id ? undefined : id))}
          onDetectScope={detectScope}
          onCancelTask={(taskId) => void cancelTask(taskId)}
          onDetectDefinition={detectDefinition}
          onImportOwned={setImportingOwnedConfig}
          onImportStandalone={() => setImportingStandalone(true)}
          onEditSource={setEditingSource}
          onEditNode={(definition, sourceId) => setEditingNode({ definition, sourceId })}
          onDeleteStandalone={previewDeleteStandalone}
          onDeleteStandaloneNode={previewDeleteStandaloneNode}
        />
      </CollectionPage>

      {importingStandalone && (
        <SourceImportModal
          close={() => setImportingStandalone(false)}
          onImported={(issues) => setImportNotice(issues > 0 ? t('src.import.issues', { count: issues }) : undefined)}
        />
      )}

      {importingOwnedConfig && (
        <OwnedResourceImportModal
          config={importingOwnedConfig}
          kind="source"
          close={() => setImportingOwnedConfig(undefined)}
          onSaved={async () => { await refreshSources(); }}
        />
      )}

      {editingSource && <SourceEditor source={editingSource} close={() => setEditingSource(undefined)} />}
      {editingNode && (
        <ManualEditor
          existing={editingNode.definition}
          sourceId={editingNode.sourceId}
          close={() => setEditingNode(undefined)}
        />
      )}

      <ConfirmImpactModal
        card={standaloneConfirm ?? ownedAction.confirmCard}
        close={() => {
          setStandaloneConfirm(undefined);
          ownedAction.clearConfirm();
        }}
      />

      {kernelGuide && (
        <DetailModal
          title={t('src.kernelGuide.title')}
          initial={{}}
          width={460}
          okText={t('src.kernelGuide.goSettings')}
          close={closeKernelGuide}
          save={async () => {
            closeKernelGuide();
            wb.navigate({
              page: 'settings',
              returnTo: { page: 'sources', ...(selectedConfig ? { configScopeId: selectedConfig.id } : {}) },
            });
          }}
        >
          {() => <p>{t('src.kernelGuide.description')}</p>}
        </DetailModal>
      )}
    </>
  );
}
