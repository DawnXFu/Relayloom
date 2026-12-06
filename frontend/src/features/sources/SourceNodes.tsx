import { useMemo } from 'react';
import { Button, Table } from 'antd';
import { DeleteOutlined, EditOutlined, StopOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { SourceService, TasksService, WorkspaceService } from '../../bindings/relayloom/internal/desktop';
import type { DefinitionSummary, SourceNodeSummary, SourceSummary } from '../../bindings/relayloom/internal/desktop/models';
import type { Task as DetectionTask } from '../../bindings/relayloom/internal/application/detection/models';
import type { Result as DetectionResult } from '../../bindings/relayloom/internal/domain/detection/models';
import { read } from '../../shared/api';
import { t, tk } from '../../shared/i18nCore';
import { detectionUrlHost, diagnosticLabel } from '../../shared/presentation';
import { invalidateScopes, queryKeys, queryScope } from '../../shared/queryKeys';
import { DataState, DragHandle, ObjectGrid, useSortableOrder } from '../../ui/patterns';
import { IconButton } from '../../ui/primitives';
import { NodeCard } from './presentation/NodeCard';
import { isActiveDetection } from './useSourceDetection';

export function SourceNodes({ source, tasks, pendingDefs, scopePending, onDetect, onCancel, onEdit, onDelete }: {
  source: SourceSummary;
  tasks: DetectionTask[];
  pendingDefs: Record<string, number>;
  scopePending: boolean;
  onDetect: (definition: DefinitionSummary) => void;
  onCancel: (taskId: string) => void;
  onEdit: (definition: DefinitionSummary) => void;
  onDelete: (definition: DefinitionSummary) => void;
}) {
  const nodes = useQuery({
    queryKey: queryKeys.sourceNodes(source.id),
    queryFn: () => read(SourceService.ListNodes({ sourceId: source.id })),
  });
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

  function label(node: SourceNodeSummary, definition: DefinitionSummary) {
    return definition.name && definition.name !== node.name ? `${node.name} / ${definition.name}` : node.name;
  }

  const client = useQueryClient();
  const editable = source.manual || source.kind !== 'url';
  const activeTarget = settings.data?.detectionTargets?.find(
    (target) => target.id === settings.data?.activeDetectionTargetId,
  );
  const endpointName = activeTarget?.name ?? detectionUrlHost(settings.data?.detectionUrl);
  const nodeList = nodes.data ?? [];
  const sortable = useSortableOrder({
    items: nodeList,
    getId: (node) => node.id,
    scope: `nodes:standalone:${source.id}`,
    disabled: nodes.isPending,
    onReorder: async (nodeIds) => {
      await read(SourceService.ReorderSourceNodes({ sourceId: source.id, nodeIds }));
      await invalidateScopes(client, queryScope.sources, queryScope.configurations, queryScope.artifact);
    },
  });

  return (
    <DataState
      loading={nodes.isPending}
      error={nodes.error}
      empty={!nodeList.length}
      text={t('src.nodes.emptyTitle')}
      subtext={t('src.nodes.emptySubtext')}
    >
      <ObjectGrid>
        {sortable.orderedItems.flatMap((node) => (node.definitions ?? []).map((definition) => {
          const result = latest.get(definition.id);
          const text = label(node, definition);
          const task = tasks.find((item) => isActiveDetection(item) &&
            item.scope === 'definition' && item.subjectId === definition.id);
          const batchStartedAt = batchTask?.startedAt ? new Date(batchTask.startedAt).getTime() : undefined;
          const waitingInBatch = Boolean(batchTask || scopePending) &&
            (!result || batchStartedAt == null || new Date(result.checkedAt).getTime() < batchStartedAt);
          const pendingAt = pendingDefs[definition.id];
          const optimistic = pendingAt != null && (!result || new Date(result.checkedAt).getTime() < pendingAt);
          const loading = Boolean(task || waitingInBatch || optimistic);

          return (
            <div key={definition.id} {...sortable.getItemProps(node.id)}>
            <NodeCard
              leading={<DragHandle {...sortable.getHandleProps(node.id)} />}
              title={text}
              fields={{
                protocol: definition.protocol,
                transport: definition.transport,
                tls: definition.tls,
                udp: definition.udp,
                manual: definition.manual,
              }}
              probeResult={result}
              probeLoading={loading}
              endpointName={endpointName}
              onClick={() => { if (!loading) onDetect(definition); }}
              actions={
                <>
                  {loading
                    ? (task
                        ? <IconButton title={t('src.action.cancelDetection')} danger icon={<StopOutlined />} onClick={() => onCancel(task.id)} />
                        : <IconButton title={t('src.action.detecting')} icon={<ThunderboltOutlined />} disabled onClick={() => {}} />)
                    : <IconButton title={t('src.action.detect')} icon={<ThunderboltOutlined />} onClick={() => onDetect(definition)} />}
                  {editable && <IconButton title={t('src.action.editNode')} icon={<EditOutlined />} onClick={() => onEdit(definition)} />}
                  {editable && <IconButton title={t('src.action.deleteNode')} danger icon={<DeleteOutlined />} onClick={() => onDelete(definition)} />}
                </>
              }
            />
            </div>
          );
        }))}
      </ObjectGrid>
    </DataState>
  );
}

const parseStateKey: Record<string, string> = {
  complete: 'src.records.state.complete',
  unsupported: 'src.records.state.unsupported',
  error: 'src.records.state.error',
  non_node: 'src.records.state.nonNode',
};

export function RawRecords({ entryId }: { entryId: string }) {
  const records = useInfiniteQuery({
    queryKey: queryKeys.sourceRecords(entryId),
    initialPageParam: 0,
    queryFn: ({ pageParam }) => read(SourceService.ListRawRecords({ entryId, after: pageParam })),
    getNextPageParam: (page) => page.next || undefined,
  });

  return (
    <DataState loading={records.isPending} error={records.error}>
      <Table
        rowKey="index"
        pagination={false}
        size="small"
        dataSource={records.data?.pages.flatMap((page) => page.items ?? [])}
        columns={[
          { title: t('src.records.index'), dataIndex: 'index', width: 70 },
          { title: t('src.records.protocol'), dataIndex: 'protocol', width: 110 },
          {
            title: t('src.records.state'),
            dataIndex: 'state',
            width: 110,
            render: (state: string) => {
              const key = parseStateKey[state];
              return key ? tk(key, undefined, state) : state;
            },
          },
          {
            title: t('src.records.diagnostic'),
            render: (_, record) => record.identityConflict
              ? t('src.records.identityConflict')
              : record.code && diagnosticLabel(record.code),
          },
        ]}
      />
      {records.hasNextPage && <Button onClick={() => void records.fetchNextPage()}>{t('src.records.more')}</Button>}
    </DataState>
  );
}
