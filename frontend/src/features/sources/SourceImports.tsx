import { useState } from 'react';
import { Alert, Button, Space } from 'antd';
import { DeleteOutlined, EditOutlined, FileSearchOutlined, ReloadOutlined, StopOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { useInfiniteQuery, useQueryClient } from '@tanstack/react-query';
import { SourceService } from '../../bindings/relayloom/internal/desktop';
import type { DefinitionSummary, SourceSummary } from '../../bindings/relayloom/internal/desktop/models';
import { read } from '../../shared/api';
import { EntityCard, IconAction, Pill } from '../../shared/CardList';
import { PageHeader } from '../../shared/PageHeader';
import { diagnosticLabel } from '../../shared/presentation';
import { DataState, useAction, useWorkbench } from '../../shared/workbench';
import type { ConfirmCard } from '../../shared/workbench';
import { ConfirmCardModal } from '../../shared/workbench';
import { SourceImportModal } from './SourceImportModal';
import { ManualEditor, SourceEditor } from './SourceEditor';
import { RawRecords, SourceNodes } from './SourceNodes';
import { DependencySummary, previewNodeRemoval } from './sourceImpact';
import { useSourceDetection } from './useSourceDetection';

const sourceKindLabel: Record<string, string> = { url: '订阅', file: '本机文件', text: '粘贴导入', manual: '自建节点' };
const kindLabel = (source: SourceSummary) => (source.manual ? '自建节点' : sourceKindLabel[source.kind] ?? source.kind);

const refreshStates: Record<string, string> = { updated: '已更新', unchanged: '无变化', failed: '刷新失败', pending: '待刷新', static: '静态' };
const refreshTone = (state: string) => state === 'failed' ? 'warn' as const : state === 'updated' ? 'success' as const : 'muted' as const;

export function SourceImports() {
  const wb = useWorkbench();
  const action = useAction();
  const client = useQueryClient();
  const [opened, setOpened] = useState<string>();
  const [editingSource, setEditingSource] = useState<SourceSummary>();
  const [editingNode, setEditingNode] = useState<{ definition: DefinitionSummary; sourceId: string }>();
  const [importing, setImporting] = useState(false);
  const [importNotice, setImportNotice] = useState<string>();
  const [confirm, setConfirm] = useState<ConfirmCard>();
  const sources = useInfiniteQuery({ queryKey: ['sources'], initialPageParam: '',
    queryFn: ({ pageParam }) => read(SourceService.List({ cursor: pageParam })),
    getNextPageParam: (page) => page.nextCursor || undefined });
  const rows = sources.data?.pages.flatMap(page => page.items ?? []) ?? [];
  const { tasks, activeTask, detectScope, detectDefinition, cancelTask, pendingDefs, pendingScope } = useSourceDetection();

  function previewDelete(row: SourceSummary) {
    action.run(async () => {
      const impact = await read(SourceService.PreviewDelete({ id: row.id, expectedRevision: row.revision }));
      setConfirm({
        title: '删除来源',
        subject: row.name,
        description: `将删除 ${impact.entryCount} 个入口和 ${impact.nodeCount} 个逻辑节点。依赖者保留，缺失的引用需要重新选择。`,
        detail: <DependencySummary groups={impact.groupIds ?? []} configurations={impact.configurationIds ?? []} />,
        confirmText: '确认删除来源',
        onConfirm: async () => {
          await read(SourceService.Delete({ token: impact.token }));
          setOpened((id) => id === row.id ? undefined : id);
          await client.invalidateQueries();
        },
      });
    });
  }
  function previewDeleteNode(definition: DefinitionSummary, sourceId: string) {
    action.run(async () => {
      const { card } = await previewNodeRemoval(definition, sourceId, () => client.invalidateQueries());
      setConfirm(card);
    });
  }

  function actionsFor(source: SourceSummary) {
    const url = source.kind === 'url' && !source.manual;
    const sourceTask = activeTask('source', source.id);
    return <>
      {url && <IconAction title="刷新" icon={<ReloadOutlined />}
        onClick={() => action.run(async () => { await read(SourceService.RefreshSource({ sourceId: source.id })); })} />}
      {sourceTask
        ? <IconAction title="取消检测" danger icon={<StopOutlined />} onClick={() => void cancelTask(sourceTask.id)} />
        : <IconAction title="检测" icon={<ThunderboltOutlined />} onClick={() => { setOpened(source.id); detectScope('source', source.id); }} />}
      {!source.manual && <IconAction title="解析记录" icon={<FileSearchOutlined />}
        onClick={() => wb.drawer('解析记录 · ' + source.name, <RawRecords entryId={source.entryId} />)} />}
      <IconAction title="编辑来源" icon={<EditOutlined />} onClick={() => setEditingSource(source)} />
      <IconAction title="删除" danger icon={<DeleteOutlined />} onClick={() => previewDelete(source)} />
    </>;
  }

  const allTask = activeTask('all');
  return <section className="page-grid">
    <PageHeader title="代理来源" actions={<Space wrap>
      {allTask
        ? <Button danger icon={<StopOutlined />} onClick={() => void cancelTask(allTask.id)}>
          停止检测 ({allTask.progress}/{allTask.total})
        </Button>
        : <Button onClick={() => detectScope('all')}>检测全部</Button>}
      <Button type="primary" onClick={() => setImporting(true)}>导入来源</Button>
    </Space>} />
    {action.notice}
    {importNotice && <Alert type="warning" closable showIcon title={importNotice} onClose={() => setImportNotice(undefined)} />}
    <DataState loading={sources.isPending} error={sources.error} empty={!rows.length}
      text="暂无代理来源" subtext="导入订阅、本机文件或粘贴节点。"
      action={<Button type="primary" onClick={() => setImporting(true)}>导入来源</Button>}>
      <div className="card-list">
        {rows.map((source) => <EntityCard key={source.id} count={source.nodeCount}
          title={source.name}
          status={<>
            <Pill tone="accent">{kindLabel(source)}</Pill>
            <Pill tone={refreshTone(source.refreshState)}>{refreshStates[source.refreshState] ?? source.refreshState}</Pill>
            {source.issueCount > 0 && <Pill tone="warn">{source.issueCount} 条异常</Pill>}
            {activeTask('source', source.id) && <Pill tone="accent">
              检测中 {activeTask('source', source.id)?.progress}/{activeTask('source', source.id)?.total}
            </Pill>}
          </>}
          meta={<SourceMeta source={source} />}
          actions={actionsFor(source)}
          expanded={opened === source.id}
          onToggle={() => setOpened((id) => id === source.id ? undefined : source.id)}>
          <SourceNodes source={source} tasks={tasks} pendingDefs={pendingDefs}
            scopePending={Boolean(pendingScope && (pendingScope.scope === 'all' || pendingScope.subjectId === source.id))}
            onDetect={(definition) => detectDefinition(definition.id)}
            onEdit={(definition) => setEditingNode({ definition, sourceId: source.id })}
            onDelete={(definition) => previewDeleteNode(definition, source.id)} />
        </EntityCard>)}
      </div>
    </DataState>
    {sources.hasNextPage && <Button onClick={() => void sources.fetchNextPage()}>加载更多来源</Button>}
    {importing && <SourceImportModal close={() => setImporting(false)}
      onImported={(issues) => setImportNotice(issues > 0
        ? `已导入来源，其中 ${issues} 条节点未通过解析。可在来源卡片的“解析记录”中查看原因。`
        : undefined)} />}
    {editingSource && <SourceEditor source={editingSource} close={() => setEditingSource(undefined)} />}
    {editingNode && <ManualEditor existing={editingNode.definition} sourceId={editingNode.sourceId}
      close={() => setEditingNode(undefined)} />}
    <ConfirmCardModal card={confirm} close={() => setConfirm(undefined)} />
  </section>;
}

function SourceMeta({ source }: { source: SourceSummary }) {
  const parts: string[] = [];
  const subscription = source.kind === 'url' && !source.manual;
  if (source.refreshState === 'updated') {
    parts.push(`增 ${source.added} · 删 ${source.removed} · 改 ${source.changed}`);
    if (source.metadataChanged) parts.push('服务信息已更新');
    if (source.conflicts > 0) parts.push(`身份冲突 ${source.conflicts}`);
  }
  if (subscription) {
    parts.push(source.lastSuccess ? `上次成功 ${new Date(source.lastSuccess).toLocaleString()}` : '尚未成功刷新');
    if (source.refreshCode) parts.push(diagnosticLabel(source.refreshCode));
  } else if (source.importedAt) {
    parts.push(`导入于 ${new Date(source.importedAt).toLocaleString()}`);
  } else {
    parts.push('自建节点集合');
  }
  return <>{parts.map((text, index) => <span key={index}>{index > 0 ? ' · ' : ''}{text}</span>)}</>;
}
