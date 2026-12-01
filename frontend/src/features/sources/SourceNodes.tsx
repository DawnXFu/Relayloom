import { useMemo } from 'react';
import { Button, Table } from 'antd';
import { DeleteOutlined, EditOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { SourceService, TasksService, WorkspaceService } from '../../bindings/relayloom/internal/desktop';
import type { DefinitionSummary, SourceNodeSummary, SourceSummary } from '../../bindings/relayloom/internal/desktop/models';
import type { Task as DetectionTask } from '../../bindings/relayloom/internal/application/detection/models';
import type { Result as DetectionResult } from '../../bindings/relayloom/internal/domain/detection/models';
import { read } from '../../shared/api';
import { IconAction, MiniItemCard, MiniNodeGrid, Pill, ProbeResultBadge } from '../../shared/CardList';
import { detectionUrlHost, diagnosticLabel } from '../../shared/presentation';
import { DataState } from '../../shared/workbench';
import { isActiveDetection } from './useSourceDetection';

export function SourceNodes({ source, tasks, pendingDefs, scopePending, onDetect, onEdit, onDelete }: {
  source: SourceSummary;
  tasks: DetectionTask[];
  pendingDefs: Record<string, number>;
  scopePending: boolean;
  onDetect: (definition: DefinitionSummary) => void;
  onEdit: (definition: DefinitionSummary) => void;
  onDelete: (definition: DefinitionSummary) => void;
}) {
  const nodes = useQuery({ queryKey: ['sources', source.id, 'nodes'],
    queryFn: () => read(SourceService.ListNodes({ sourceId: source.id })) });
  const results = useQuery({ queryKey: ['detection', 'source', source.id, 'results'],
    queryFn: () => read(TasksService.ListDetectionResults({ scope: 'source', subjectId: source.id })) });
  const settings = useQuery({ queryKey: ['settings'], queryFn: () => read(WorkspaceService.GetSettings()) });
  const batchTask = tasks.find((item) => isActiveDetection(item) &&
    (item.scope === 'all' || (item.scope === 'source' && item.subjectId === source.id)));
  const latest = useMemo(() => {
    const map = new Map<string, DetectionResult>();
    for (const row of results.data ?? []) {
      const previous = map.get(row.definitionId);
      if (!previous || new Date(row.checkedAt).getTime() >= new Date(previous.checkedAt).getTime()) map.set(row.definitionId, row);
    }
    return map;
  }, [results.data]);
  function label(node: SourceNodeSummary, definition: DefinitionSummary) {
    return definition.name && definition.name !== node.name ? `${node.name} / ${definition.name}` : node.name;
  }
  const editable = source.manual || source.kind !== 'url';
  const activeTarget = settings.data?.detectionTargets?.find(
    (target) => target.id === settings.data?.activeDetectionTargetId);
  const endpointName = activeTarget?.name ?? detectionUrlHost(settings.data?.detectionUrl);
  return <DataState loading={nodes.isPending} error={nodes.error} empty={!nodes.data?.length} text="该来源暂无逻辑节点"
    subtext="刷新来源或检查解析记录后重试。">
    <MiniNodeGrid>
      {(nodes.data ?? []).flatMap((node) => (node.definitions ?? []).map((definition) => {
        const result = latest.get(definition.id);
        const text = label(node, definition);
        const task = tasks.find((item) => isActiveDetection(item) &&
          item.scope === 'definition' && item.subjectId === definition.id);
        // A batch starts spinning every node that has no result from this run,
        // so results light up one by one as the probes finish.
        const batchStartedAt = batchTask?.startedAt ? new Date(batchTask.startedAt).getTime() : undefined;
        const waitingInBatch = Boolean(batchTask || scopePending) &&
          (!result || batchStartedAt == null || new Date(result.checkedAt).getTime() < batchStartedAt);
        // The click frame marks the definition as pending before the IPC round
        // trip returns, so the spinner starts immediately and never remounts.
        const pendingAt = pendingDefs[definition.id];
        const optimistic = pendingAt != null && (!result || new Date(result.checkedAt).getTime() < pendingAt);
        const loading = Boolean(task || waitingInBatch || optimistic);
        return <MiniItemCard key={definition.id} title={text}
          pills={<>
            <Pill tone="accent">{definition.protocol}</Pill>
            {definition.transport && <Pill>{definition.transport}</Pill>}
            {definition.tls && <Pill>TLS</Pill>}
            {definition.udp && <Pill>UDP</Pill>}
            {definition.manual && <Pill tone="muted">自建</Pill>}
          </>}
          right={<ProbeResultBadge result={result} loading={loading}
            endpointName={result ? endpointName : undefined} />}
          actions={<>
            {loading
              ? <IconAction title="检测中" icon={<ThunderboltOutlined />} disabled onClick={() => {}} />
              : <IconAction title="检测" icon={<ThunderboltOutlined />} onClick={() => onDetect(definition)} />}
            {editable && <IconAction title="编辑节点" icon={<EditOutlined />} onClick={() => onEdit(definition)} />}
            {editable && <IconAction title="删除节点" danger icon={<DeleteOutlined />} onClick={() => onDelete(definition)} />}
          </>}
          onClick={() => { if (!loading) onDetect(definition); }}
        />;
      }))}
    </MiniNodeGrid>
  </DataState>;
}

export function RawRecords({ entryId }: { entryId: string }) {
  const records = useInfiniteQuery({ queryKey: ['sources', 'records', entryId], initialPageParam: 0,
    queryFn: ({ pageParam }) => read(SourceService.ListRawRecords({ entryId, after: pageParam })),
    getNextPageParam: (page) => page.next || undefined });
  return <DataState loading={records.isPending} error={records.error}>
    <Table rowKey="index" pagination={false} size="small" dataSource={records.data?.pages.flatMap((page) => page.items ?? [])}
      columns={[
        { title: '序号', dataIndex: 'index', width: 70 }, { title: '协议', dataIndex: 'protocol', width: 110 },
        { title: '解析状态', dataIndex: 'state', width: 110, render: (state: string) => ({ complete: '完整', unsupported: '暂未支持', error: '异常', non_node: '非节点' }[state] ?? state) },
        { title: '诊断', render: (_, record) => record.identityConflict ? '节点身份关联冲突' : record.code && diagnosticLabel(record.code) },
      ]} />
    {records.hasNextPage && <Button onClick={() => void records.fetchNextPage()}>更多记录</Button>}
  </DataState>;
}
