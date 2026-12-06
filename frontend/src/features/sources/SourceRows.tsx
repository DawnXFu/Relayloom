import { useMemo } from 'react';
import { DeleteOutlined, ReloadOutlined, StopOutlined, SwapOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { SourceService, TasksService, WorkspaceService } from '../../bindings/relayloom/internal/desktop';
import type { ConfigurationTree, ConfigurationTreeSource, SourceSummary } from '../../bindings/relayloom/internal/desktop/models';
import type { Ref } from '../../bindings/relayloom/internal/domain/resources/models';
import type { Task as DetectionTask } from '../../bindings/relayloom/internal/application/detection/models';
import type { Result as DetectionResult } from '../../bindings/relayloom/internal/domain/detection/models';
import { read } from '../../shared/api';
import { t } from '../../shared/i18nCore';
import { detectionUrlHost, diagnosticLabel } from '../../shared/presentation';
import { invalidateScopes, queryKeys, queryScope } from '../../shared/queryKeys';
import { canRestore } from '../../shared/ownedResource';
import type { ResourceOperation } from '../../shared/ownedResource';
import { DragHandle, ObjectGrid, useSortableOrder } from '../../ui/patterns';
import { IconButton, Metadata, Notice } from '../../ui/primitives';
import { NodeCard } from './presentation/NodeCard';
import { isActiveDetection } from './useSourceDetection';

/** Node grid for a source owned by a configuration, with per-node detection state. */
export function ConfigSourceNodes({
  source,
  tree,
  search = '',
  tasks,
  pendingDefs,
  scopePending,
  blocked,
  onDetect,
  onCancel,
  onResourceAction,
}: {
  source: ConfigurationTreeSource;
  tree: ConfigurationTree;
  search?: string;
  tasks: DetectionTask[];
  pendingDefs: Record<string, number>;
  scopePending: boolean;
  blocked: boolean;
  onDetect: (definitionId: string) => void;
  onCancel: (taskId: string) => void;
  onResourceAction: (kind: ResourceOperation, resource: Ref, name: string) => void;
}) {
  const results = useQuery({
    queryKey: queryKeys.detectionResults(source.id),
    queryFn: () => read(TasksService.ListDetectionResults({ scope: 'source', subjectId: source.id })),
  });
  const settings = useQuery({
    queryKey: queryKeys.workspaceSettings(),
    queryFn: () => read(WorkspaceService.GetSettings()),
  });

  const batchTask = tasks.find((item) => isActiveDetection(item) &&
    (item.scope === 'all' || (item.scope === 'source' && item.subjectId === source.id)));

  const latest = useMemo(() => {
    const map = new Map<string, DetectionResult>();
    for (const row of results.data ?? []) {
      const previous = map.get(row.definitionId);
      if (!previous || new Date(row.checkedAt).getTime() >= new Date(previous.checkedAt).getTime()) {
        map.set(row.definitionId, row);
      }
    }
    return map;
  }, [results.data]);

  const activeTarget = settings.data?.detectionTargets?.find(
    (target) => target.id === settings.data?.activeDetectionTargetId,
  );
  const endpointName = activeTarget?.name ?? detectionUrlHost(settings.data?.detectionUrl);
  const client = useQueryClient();
  const allNodes = source.nodes ?? [];
  const trimmedSearch = search.trim().toLocaleLowerCase();
  const nodes = trimmedSearch && !source.name.toLocaleLowerCase().includes(trimmedSearch)
    ? allNodes.filter((node) => node.name.toLocaleLowerCase().includes(trimmedSearch))
    : allNodes;
  const sortable = useSortableOrder({
    items: nodes,
    getId: (node) => node.id,
    scope: `nodes:config:${source.id}`,
    disabled: blocked || nodes.length !== allNodes.length,
    onReorder: async (nodeIds) => {
      await read(SourceService.ReorderSourceNodes({ sourceId: source.id, nodeIds }));
      await invalidateScopes(client, queryScope.sources, queryScope.configurations, queryScope.artifact);
    },
  });

  if (nodes.length === 0) {
    return <Notice tone="info" title={t('src.nodes.emptyTitle')} description={t('src.nodes.emptySubtext')} />;
  }

  return (
    <ObjectGrid>
      {sortable.orderedItems.map((node) => {
        const result = node.definitionId ? latest.get(node.definitionId) : undefined;
        const task = node.definitionId
          ? tasks.find((item) => isActiveDetection(item) && item.scope === 'definition' && item.subjectId === node.definitionId)
          : undefined;
        const batchStartedAt = batchTask?.startedAt ? new Date(batchTask.startedAt).getTime() : undefined;
        const waitingInBatch = Boolean(batchTask || scopePending) &&
          (!result || batchStartedAt == null || new Date(result.checkedAt).getTime() < batchStartedAt);
        const pendingAt = node.definitionId ? pendingDefs[node.definitionId] : undefined;
        const optimistic = pendingAt != null && (!result || new Date(result.checkedAt).getTime() < pendingAt);
        const loading = Boolean(task || waitingInBatch || optimistic);
        const resource: Ref = { kind: 'node', id: node.id };

        return (
          <div key={node.id} {...sortable.getItemProps(node.id)}>
          <NodeCard
            leading={<DragHandle {...sortable.getHandleProps(node.id)} />}
            title={node.name}
            missing={node.missing}
            fields={{ managed: node.managed, missing: node.missing }}
            probeResult={result}
            probeLoading={loading}
            endpointName={endpointName}
            onClick={node.definitionId && !node.missing && !loading ? () => onDetect(node.definitionId) : undefined}
            actions={
              <>
                {node.definitionId && !node.missing && (
                  loading
                    ? (task
                        ? <IconButton title={t('src.action.cancelDetection')} danger icon={<StopOutlined />} onClick={() => onCancel(task.id)} />
                        : <IconButton title={t('src.action.detecting')} icon={<ThunderboltOutlined />} disabled onClick={() => {}} />)
                    : <IconButton title={t('src.action.detect')} icon={<ThunderboltOutlined />} onClick={() => onDetect(node.definitionId)} />
                )}
                {node.managed && !node.missing && (
                  <IconButton
                    title={t('cfg.owned.takeOver')}
                    icon={<SwapOutlined />}
                    disabled={blocked}
                    onClick={() => onResourceAction('take-over', resource, node.name)}
                  />
                )}
                {canRestore(tree, resource) && (
                  <IconButton
                    title={t('cfg.owned.restore')}
                    icon={<ReloadOutlined />}
                    disabled={blocked}
                    onClick={() => onResourceAction('restore-management', resource, node.name)}
                  />
                )}
                {!node.missing && (
                  <IconButton
                    title={t('common.delete')}
                    danger
                    icon={<DeleteOutlined />}
                    disabled={blocked}
                    onClick={() => onResourceAction('delete-resource', resource, node.name)}
                  />
                )}
              </>
            }
          />
          </div>
        );
      })}
    </ObjectGrid>
  );
}

/** Metadata line for a standalone (imported or subscribed) source. */
export function StandaloneSourceMeta({ source }: { source: SourceSummary }) {
  const parts: string[] = [];
  const subscription = source.kind === 'url' && !source.manual;
  if (source.refreshState === 'updated') {
    parts.push(t('src.meta.changes', { added: source.added, removed: source.removed, changed: source.changed }));
    if (source.metadataChanged) parts.push(t('src.meta.metadataChanged'));
    if (source.conflicts > 0) parts.push(t('src.meta.conflicts', { count: source.conflicts }));
  }
  if (subscription) {
    parts.push(source.lastSuccess
      ? t('src.meta.lastSuccess', { time: new Date(source.lastSuccess).toLocaleString() })
      : t('src.meta.neverRefreshed'));
    if (source.refreshCode) parts.push(diagnosticLabel(source.refreshCode));
  } else if (source.importedAt) {
    parts.push(t('src.meta.importedAt', { time: new Date(source.importedAt).toLocaleString() }));
  } else {
    parts.push(t('src.meta.manualSet'));
  }
  return <Metadata items={parts} />;
}
