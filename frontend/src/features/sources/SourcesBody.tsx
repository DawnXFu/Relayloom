import { Space } from 'antd';
import {
  DeleteOutlined,
  EditOutlined,
  FileSearchOutlined,
  ImportOutlined,
  ReloadOutlined,
  StopOutlined,
  SwapOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import { ConfigService, SourceService } from '../../bindings/relayloom/internal/desktop';
import type {
  ConfigurationTree,
  ConfigurationTreeSource,
  DefinitionSummary,
  SourceSummary,
} from '../../bindings/relayloom/internal/desktop/models';
import type { Configuration, Ref } from '../../bindings/relayloom/internal/domain/resources/models';
import type { Task as DetectionTask } from '../../bindings/relayloom/internal/application/detection/models';
import { read } from '../../shared/api';
import { refKind } from '../../shared/catalog';
import { t, tk } from '../../shared/i18nCore';
import { canRestore, ManagementPills } from '../../shared/ownedResource';
import type { ResourceOperation } from '../../shared/ownedResource';
import type { useOwnedResourceAction } from '../configurations/ownedResourceAction';
import { useWorkbench } from '../../shared/workbench';
import { InsetRegion, ObjectCard, ResourceLink, SectionGroup } from '../../ui/patterns';
import { Button, IconButton, Metadata, Notice, Pill } from '../../ui/primitives';
import { RawRecords, SourceNodes } from './SourceNodes';
import { ConfigSourceNodes, StandaloneSourceMeta } from './SourceRows';

export interface SourceConfigSection {
  cfg: Configuration;
  tree?: ConfigurationTree;
  loading: boolean;
  error: unknown;
  allSources: ConfigurationTreeSource[];
  filteredSources: ConfigurationTreeSource[];
}

type DetectionScope = 'all' | 'source' | 'definition';
type PendingScope = { scope: string; subjectId?: string } | undefined | null;
type OwnedAction = ReturnType<typeof useOwnedResourceAction>;
type SourceAction = { busy: boolean; run: (action: () => Promise<void>) => void };

const kindLabel = (source: SourceSummary) => (
  source.manual
    ? t('src.kind.manual')
    : tk(`src.kind.${source.kind}`, undefined, source.kind)
);

const refreshLabel = (state: string) => tk(`src.refresh.${state}`, undefined, state);
const refreshTone = (state: string) => (
  state === 'failed' ? 'warn' as const : state === 'updated' ? 'success' as const : 'muted' as const
);

/**
 * The source list body: one section per configuration (owned sources) plus the
 * standalone pool. Presentational only — the page owns state, queries and
 * confirmations.
 */
export function SourcesBody({
  scope,
  selectedConfig,
  configList,
  configSections,
  showStandaloneSection,
  filteredStandalone,
  search,
  opened,
  tasks,
  pendingDefs,
  pendingScope,
  activeTask,
  action,
  ownedAction,
  onToggle,
  onDetectScope,
  onCancelTask,
  onDetectDefinition,
  onImportOwned,
  onImportStandalone,
  onEditSource,
  onEditNode,
  onDeleteStandalone,
  onDeleteStandaloneNode,
}: {
  scope: string;
  selectedConfig?: Configuration;
  configList: Configuration[];
  configSections: SourceConfigSection[];
  showStandaloneSection: boolean;
  filteredStandalone: SourceSummary[];
  search: string;
  opened?: string;
  tasks: DetectionTask[];
  pendingDefs: Record<string, number>;
  pendingScope: PendingScope;
  activeTask: (scope: DetectionScope, subjectId?: string) => DetectionTask | undefined;
  action: SourceAction;
  ownedAction: OwnedAction;
  onToggle: (id: string) => void;
  onDetectScope: (scope: 'all' | 'source', subjectId?: string) => void;
  onCancelTask: (taskId: string) => void;
  onDetectDefinition: (definitionId: string) => void;
  onImportOwned: (cfg: Configuration) => void;
  onImportStandalone: () => void;
  onEditSource: (source: SourceSummary) => void;
  onEditNode: (definition: DefinitionSummary, sourceId: string) => void;
  onDeleteStandalone: (source: SourceSummary) => void;
  onDeleteStandaloneNode: (definition: DefinitionSummary, sourceId: string) => void;
}) {
  const wb = useWorkbench();
  const blocked = action.busy || ownedAction.action.busy;
  const visibleConfigSections = configSections.filter((sec) => (
    scope !== 'all'
    || sec.loading
    || Boolean(sec.error)
    || sec.filteredSources.length > 0
    || (!search && Boolean(sec.tree?.suppressed?.length))
  ));

  function standaloneActionsFor(source: SourceSummary) {
    const url = source.kind === 'url' && !source.manual;
    const sourceTask = activeTask('source', source.id);
    return (
      <>
        {url && (
          <IconButton
            title={t('src.action.refresh')}
            icon={<ReloadOutlined />}
            onClick={() => action.run(async () => {
              await read(SourceService.RefreshSource({ sourceId: source.id }));
            })}
          />
        )}
        {sourceTask
          ? <IconButton title={t('src.action.cancelDetection')} danger icon={<StopOutlined />} onClick={() => onCancelTask(sourceTask.id)} />
          : (
            <IconButton
              title={t('src.action.detect')}
              icon={<ThunderboltOutlined />}
              onClick={() => { onToggle(source.id); onDetectScope('source', source.id); }}
            />
          )}
        {!source.manual && (
          <IconButton
            title={t('src.action.rawRecords')}
            icon={<FileSearchOutlined />}
            onClick={() => wb.drawer(t('src.rawRecords.drawer', { name: source.name }), <RawRecords entryId={source.entryId} />)}
          />
        )}
        <IconButton title={t('src.action.editSource')} icon={<EditOutlined />} onClick={() => onEditSource(source)} />
        <IconButton title={t('common.delete')} danger icon={<DeleteOutlined />} onClick={() => onDeleteStandalone(source)} />
      </>
    );
  }

  return (
    <>
      {visibleConfigSections.map(({ cfg, tree, loading, error, filteredSources }) => (
        <SectionGroup
          key={cfg.id}
          className="rl-config-section"
          title={scope === 'all' ? t('src.scope.configSection', { name: cfg.name }) : cfg.name}
          surface="plain"
          actions={
            <Space wrap>
              <Button
                size="sm"
                icon={<ImportOutlined />}
                disabled={blocked}
                onClick={() => onImportOwned(cfg)}
              >
                {t('cfg.owned.importSource')}
              </Button>
              {scope === 'all' && (
                <ResourceLink
                  label={t('src.scope.viewConfig')}
                  onClick={() => wb.navigate({
                    page: 'configurations',
                    objectId: cfg.id,
                    returnTo: { page: 'sources', ...(selectedConfig ? { configScopeId: selectedConfig.id } : {}) },
                  })}
                />
              )}
            </Space>
          }
        >
          {loading ? (
            <Metadata items={[t('app.loading')]} />
          ) : error ? (
            <Notice tone="error" title={t('app.unavailable')} />
          ) : (
            <>
              {filteredSources.length === 0 ? (
                <Notice
                  tone="info"
                  title={search ? t('src.empty.filtered') : t('cfg.scope.empty')}
                  description={search ? t('src.empty.filteredHint') : undefined}
                />
              ) : (
                <div className="card-list">
                  {filteredSources.map((src) => {
                    const nodes = src.nodes ?? [];
                    const activeNodes = nodes.filter((node) => !node.missing).length;
                    const sourceTask = activeTask('source', src.id);

                    return (
                      <ObjectCard
                        key={`${cfg.id}:${src.id}`}
                        title={src.name}
                        count={activeNodes}
                        expanded={opened === src.id}
                        onToggle={() => onToggle(src.id)}
                        status={
                          <>
                            <ManagementPills managed={src.managed} missing={src.missing} />
                            {sourceTask && (
                              <Pill tone="accent">
                                {t('src.detect.progress', { done: sourceTask.progress, total: sourceTask.total })}
                              </Pill>
                            )}
                          </>
                        }
                        meta={
                          <Metadata
                            items={[
                              t(activeNodes === 1 ? 'src.node.count.one' : 'src.node.count.many', { count: activeNodes }),
                            ]}
                          />
                        }
                        actions={
                          <>
                            {src.remote && !src.missing && (
                              <IconButton
                                title={t('cfg.owned.refreshSource')}
                                icon={<ReloadOutlined />}
                                disabled={blocked}
                                onClick={() => action.run(async () => {
                                  await read(ConfigService.RefreshSource({ configId: cfg.id, sourceId: src.id }));
                                })}
                              />
                            )}
                            {!src.missing && (
                              sourceTask
                                ? (
                                  <IconButton
                                    title={t('src.action.cancelDetection')}
                                    danger
                                    icon={<StopOutlined />}
                                    onClick={() => onCancelTask(sourceTask.id)}
                                  />
                                ) : (
                                  <IconButton
                                    title={t('src.detect.source')}
                                    icon={<ThunderboltOutlined />}
                                    onClick={() => { onToggle(src.id); onDetectScope('source', src.id); }}
                                  />
                                )
                            )}
                            {src.managed && !src.missing && (
                              <IconButton
                                title={t('cfg.owned.takeOver')}
                                icon={<SwapOutlined />}
                                disabled={blocked}
                                onClick={() => ownedAction.triggerResourceAction(
                                  cfg,
                                  'take-over',
                                  { kind: 'source', id: src.id },
                                  src.name,
                                )}
                              />
                            )}
                            {tree && canRestore(tree, { kind: 'source', id: src.id }) && (
                              <IconButton
                                title={t('cfg.owned.restore')}
                                icon={<ReloadOutlined />}
                                disabled={blocked}
                                onClick={() => ownedAction.triggerResourceAction(
                                  cfg,
                                  'restore-management',
                                  { kind: 'source', id: src.id },
                                  src.name,
                                )}
                              />
                            )}
                            {!src.missing && (
                              <IconButton
                                title={t('common.delete')}
                                danger
                                icon={<DeleteOutlined />}
                                disabled={blocked}
                                onClick={() => ownedAction.triggerResourceAction(
                                  cfg,
                                  'delete-resource',
                                  { kind: 'source', id: src.id },
                                  src.name,
                                )}
                              />
                            )}
                          </>
                        }
                      >
                        {tree && (
                          <ConfigSourceNodes
                            source={src}
                            tree={tree}
                            tasks={tasks}
                            pendingDefs={pendingDefs}
                            scopePending={Boolean(pendingScope && (pendingScope.scope === 'all' || pendingScope.subjectId === src.id))}
                            blocked={blocked}
                            onDetect={onDetectDefinition}
                            onCancel={onCancelTask}
                            onResourceAction={(op, resource, name) => ownedAction.triggerResourceAction(cfg, op, resource, name)}
                          />
                        )}
                      </ObjectCard>
                    );
                  })}
                </div>
              )}

              {Boolean(tree?.suppressed?.length) && (
                <InsetRegion title={t('cfg.owned.suppressed')}>
                  {tree!.suppressed!.map((resource: Ref, index: number) => {
                    const named = tree!.suppressedLabels?.[`${resource.kind}/${resource.id}`];
                    const label = named || `${refKind(resource.kind)} ${index + 1}`;
                    return (
                      <div className="rl-suppressed-row" key={`${resource.kind}/${resource.id}`}>
                        <span className="rl-suppressed-name">
                          {label} <Pill tone="muted">{refKind(resource.kind)}</Pill>
                        </span>
                        {canRestore(tree!, resource) && (
                          <Button
                            size="sm"
                            disabled={blocked}
                            onClick={() => ownedAction.triggerResourceAction(cfg, 'restore-management', resource, label)}
                          >
                            {t('cfg.owned.restore')}
                          </Button>
                        )}
                      </div>
                    );
                  })}
                </InsetRegion>
              )}
            </>
          )}
        </SectionGroup>
      ))}

      {showStandaloneSection && (
        <SectionGroup
          className="rl-config-section"
          title={t('src.scope.standalone')}
          surface="plain"
          actions={
            configList.length > 0 ? (
              <Button size="sm" icon={<ImportOutlined />} onClick={onImportStandalone}>
                {t('src.import.open')}
              </Button>
            ) : undefined
          }
        >
          <div className="card-list">
            {filteredStandalone.map((source) => {
              const sourceTask = activeTask('source', source.id);
              return (
                <ObjectCard
                  key={source.id}
                  count={source.nodeCount}
                  title={source.name}
                  status={
                    <>
                      <Pill tone="accent">{kindLabel(source)}</Pill>
                      <Pill tone={refreshTone(source.refreshState)}>{refreshLabel(source.refreshState)}</Pill>
                      {source.issueCount > 0 && <Pill tone="warn">{t('src.issues.count', { count: source.issueCount })}</Pill>}
                      {sourceTask && (
                        <Pill tone="accent">
                          {t('src.detect.progress', { done: sourceTask.progress, total: sourceTask.total })}
                        </Pill>
                      )}
                    </>
                  }
                  meta={<StandaloneSourceMeta source={source} />}
                  actions={standaloneActionsFor(source)}
                  expanded={opened === source.id}
                  onToggle={() => onToggle(source.id)}
                >
                  <SourceNodes
                    source={source}
                    tasks={tasks}
                    pendingDefs={pendingDefs}
                    scopePending={Boolean(pendingScope && (pendingScope.scope === 'all' || pendingScope.subjectId === source.id))}
                    onDetect={(definition) => onDetectDefinition(definition.id)}
                    onCancel={onCancelTask}
                    onEdit={(definition) => onEditNode(definition, source.id)}
                    onDelete={(definition) => onDeleteStandaloneNode(definition, source.id)}
                  />
                </ObjectCard>
              );
            })}
          </div>
        </SectionGroup>
      )}
    </>
  );
}

