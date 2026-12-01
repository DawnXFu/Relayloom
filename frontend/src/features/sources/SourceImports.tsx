import { useEffect, useMemo, useState } from 'react';
import { Alert, App, Button, Input, Modal, Segmented, Space, Table } from 'antd';
import {
  DeleteOutlined, EditOutlined, FileSearchOutlined, ReloadOutlined, StopOutlined, ThunderboltOutlined,
} from '@ant-design/icons';
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { SourceService, TasksService, WorkspaceService } from '../../bindings/relayloom/internal/desktop';
import type {
  DefinitionSummary, ImportPreview, ManualImportIssue, ManualImportResult,
  SourceNodeSummary, SourceSummary,
} from '../../bindings/relayloom/internal/desktop/models';
import type { Task as DetectionTask } from '../../bindings/relayloom/internal/application/detection/models';
import type { Result as DetectionResult } from '../../bindings/relayloom/internal/domain/detection/models';
import { failureMessage, read } from '../../shared/api';
import { parseManualUrisJson, reorderItems, serializeManualUrisJson } from '../../shared/editorJson';
import { SortableCardList, SplitEditorModal } from '../../shared/SplitEditor';
import { useResourceNames } from '../../shared/catalog';
import { EntityCard, IconAction, MiniItemCard, MiniNodeGrid, Pill, ProbeResultBadge } from '../../shared/CardList';
import { PageHeader } from '../../shared/PageHeader';
import { detectionUrlHost, diagnosticLabel } from '../../shared/presentation';
import { useTasks } from '../diagnostics/Diagnostics';
import { DataState, DetailModal, Field, useAction, useDraftGuard, useWorkbench } from '../../shared/workbench';
import type { ConfirmCard } from '../../shared/workbench';
import { ConfirmCardModal } from '../../shared/workbench';

const kinds = { url: '订阅地址', file: '本机文件', text: '粘贴节点' };
type Kind = keyof typeof kinds;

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
  const [pendingDefs, setPendingDefs] = useState<Record<string, number>>({});
  const [pendingScope, setPendingScope] = useState<{ scope: 'all' | 'source'; subjectId?: string; startedAt: number }>();
  const sources = useInfiniteQuery({ queryKey: ['sources'], initialPageParam: '',
    queryFn: ({ pageParam }) => read(SourceService.List({ cursor: pageParam })),
    getNextPageParam: (page) => page.nextCursor || undefined });
  const rows = sources.data?.pages.flatMap(page => page.items ?? []) ?? [];
  const { message } = App.useApp();
  const tasks = useTasks();
  const activeTask = (scope: string, subjectId?: string) =>
    (tasks.data ?? []).find((task) => (task.state === 'running' || task.state === 'queued') &&
      task.scope === scope && (!subjectId || task.subjectId === subjectId));
  async function startDetection(scope: 'all' | 'source' | 'definition', subjectId?: string) {
    if (activeTask(scope, subjectId)) {
      message.info('此范围正在检测中，请等待完成或先取消。');
      return false;
    }
    try {
      await read(TasksService.StartDetection({ scope, subjectId, requestId: crypto.randomUUID() }));
      await client.invalidateQueries({ queryKey: ['tasks'] });
      return true;
    } catch (err) {
      message.info(failureMessage(err));
      return false;
    }
  }

  // The task list takes over the spinner as soon as the queued task appears;
  // until then the optimistic scope keeps every target rotating.
  useEffect(() => {
    if (!pendingScope) return;
    const active = (tasks.data ?? []).some((task) => (task.state === 'running' || task.state === 'queued') &&
      task.scope === pendingScope.scope && (!pendingScope.subjectId || task.subjectId === pendingScope.subjectId));
    if (active) setPendingScope(undefined);
  }, [tasks.data, pendingScope]);

  function clearPendingDefinition(id: string, startedAt: number) {
    setPendingDefs((prev) => {
      if (prev[id] !== startedAt) return prev;
      const next = { ...prev };
      delete next[id];
      return next;
    });
  }

  function detectAll() {
    const startedAt = Date.now();
    setPendingScope({ scope: 'all', startedAt });
    window.setTimeout(() => setPendingScope((prev) => prev?.startedAt === startedAt ? undefined : prev), 60000);
    void startDetection('all').then((ok) => {
      if (!ok) setPendingScope((prev) => prev?.startedAt === startedAt ? undefined : prev);
    });
  }
  async function cancelTask(id: string) {
    try {
      await read(TasksService.Cancel({ id }));
      await client.invalidateQueries({ queryKey: ['tasks'] });
    } catch (err) {
      message.info(failureMessage(err));
    }
  }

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
      const impact = await read(SourceService.PreviewDeleteManualDefinition({
        id: definition.id, expectedRevision: definition.revision, sourceId,
      }));
      setConfirm({
        title: '删除节点',
        subject: definition.name,
        description: `删除该连接定义后，${impact.missingNodes ?? 0} 个逻辑节点失去来源。`,
        detail: (impact.dependents ?? []).length > 0
          ? <DependencyList label="受影响的资源与配置" ids={(impact.dependents ?? []).map(({ id }) => id)} />
          : <span className="muted">没有代理组或配置引用该节点。</span>,
        confirmText: '确认删除',
        onConfirm: async () => {
          await read(SourceService.DeleteManualDefinition({ token: impact.token }));
          await client.invalidateQueries();
        },
      });
    });
  }
  function detectSource(source: SourceSummary) {
    const startedAt = Date.now();
    setOpened(source.id);
    setPendingScope({ scope: 'source', subjectId: source.id, startedAt });
    window.setTimeout(() => setPendingScope((prev) => prev?.startedAt === startedAt ? undefined : prev), 60000);
    void startDetection('source', source.id).then((ok) => {
      if (!ok) setPendingScope((prev) => prev?.startedAt === startedAt ? undefined : prev);
    });
  }
  function detectDefinition(definition: DefinitionSummary) {
    const startedAt = Date.now();
    setPendingDefs((prev) => ({ ...prev, [definition.id]: startedAt }));
    window.setTimeout(() => clearPendingDefinition(definition.id, startedAt), 60000);
    void startDetection('definition', definition.id).then((ok) => {
      if (!ok) clearPendingDefinition(definition.id, startedAt);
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
        : <IconAction title="检测" icon={<ThunderboltOutlined />} onClick={() => detectSource(source)} />}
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
        : <Button onClick={detectAll}>检测全部</Button>}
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
          <SourceNodes source={source} tasks={tasks.data ?? []} pendingDefs={pendingDefs}
            scopePending={Boolean(pendingScope && (pendingScope.scope === 'all' || pendingScope.subjectId === source.id))}
            onDetect={detectDefinition}
            onEdit={(definition) => setEditingNode({ definition, sourceId: source.id })}
            onDelete={(definition) => previewDeleteNode(definition, source.id)} />
        </EntityCard>)}
      </div>
    </DataState>
    {sources.hasNextPage && <Button onClick={() => void sources.fetchNextPage()}>加载更多来源</Button>}
    {importing && <ImportModal close={() => setImporting(false)}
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

function DependencySummary({ groups, configurations }: { groups: string[]; configurations: string[] }) {
  if (!groups.length && !configurations.length) {
    return <span className="muted">没有代理组或配置引用这些入口。</span>;
  }
  return <>
    {groups.length > 0 && <DependencyList label="受影响的代理组" ids={groups} />}
    {configurations.length > 0 && <DependencyList label="受影响的配置" ids={configurations} />}
  </>;
}

function DependencyList({ label, ids }: { label: string; ids: string[] }) {
  const names = useResourceNames();
  return <div><strong>{label}（{ids.length}）</strong>
    {ids.length > 0 && <ul>{ids.map((id) => <li key={id}>{names.get(id) ?? <code>{id}</code>}</li>)}</ul>}
  </div>;
}

/** Mode C: inline three-column mini-card grid of a source's logical nodes. */
function SourceNodes({ source, tasks, pendingDefs, scopePending, onDetect, onEdit, onDelete }: {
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
  const batchTask = tasks.find((item) => (item.state === 'running' || item.state === 'queued') &&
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
        const task = tasks.find((item) => (item.state === 'running' || item.state === 'queued') &&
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

function ImportModal({ close, onImported }: { close: () => void; onImported: (issues: number) => void }) {
  const wb = useWorkbench();
  const client = useQueryClient();
  const action = useAction();
  const [name, setName] = useState('');
  const [kind, setKind] = useState<Kind>('url');
  const [input, setInput] = useState('');
  const [handle, setHandle] = useState('');
  const [preview, setPreview] = useState<ImportPreview>();
  const canImport = !action.busy && Boolean(name.trim()) && Boolean(kind === 'file' ? handle : input.trim());
  async function importNow() {
    const result = await read(SourceService.PreviewImport({ name, kind,
      url: kind === 'url' ? input : undefined, text: kind === 'text' ? input : undefined,
      inputHandle: kind === 'file' ? handle : undefined }));
    setHandle('');
    setPreview(result);
    if (!result.token) return false;
    await read(SourceService.CommitImport({ token: result.token }));
    await client.invalidateQueries({ queryKey: ['sources'] });
    onImported(result.issueCount ?? 0);
    close();
    return true;
  }
  useDraftGuard(Boolean(name || input || handle || preview), async () => {
    if (!canImport) return false;
    try { return await importNow(); } catch { return false; }
  }, close);
  return <Modal open centered title="导入来源" onCancel={() => wb.guard(close)} mask={{ closable: false }}
    footer={<Space>
      <Button onClick={() => wb.guard(close)}>取消</Button>
      <Button type="primary" loading={action.busy} disabled={!canImport}
        onClick={() => action.run(async () => { await importNow(); })}>导入</Button>
    </Space>}>
    <div className="editor-grid">
      {action.notice}
      <Field label="来源名称"><Input value={name} onChange={(e) => { setName(e.target.value); setPreview(undefined); }} /></Field>
      <Segmented value={kind} options={(Object.keys(kinds) as Kind[]).map((value) => ({ value, label: kinds[value] }))}
        onChange={(value) => { setKind(value); setInput(''); setHandle(''); setPreview(undefined); }} />
      {kind === 'url' && <Field label="订阅地址"><Input.Password value={input} onChange={(e) => { setInput(e.target.value); setPreview(undefined); }} /></Field>}
      {kind === 'text' && <Field label="节点链接或 Base64"><Input.TextArea rows={5} value={input} onChange={(e) => { setInput(e.target.value); setPreview(undefined); }} /></Field>}
      {kind === 'file' && <Button onClick={() => action.run(async () => {
        const result = await read(SourceService.PickImportFile());
        if (!result.cancelled) { setHandle(result.handle ?? ''); setPreview(undefined); }
      })}>{handle ? '重新选择文件' : '选择本机文件'}</Button>}
      {preview && <Alert type={preview.code || preview.issueCount ? 'warning' : 'info'}
        title={preview.code ? diagnosticLabel(preview.code) : [preview.completeCount + ' 条完整节点', preview.issueCount + ' 条异常', preview.otherCount + ' 条非节点内容'].join(' · ')} />}
    </div>
  </Modal>;
}

function ManualEditor({ existing, sourceId, close }: {
  existing: DefinitionSummary; sourceId: string; close: () => void;
}) {
  const client = useQueryClient();
  return <DetailModal title="编辑节点" initial={{ name: existing.name, uri: '' }} close={close} save={async (value) => {
    await read(SourceService.UpdateManualDefinition({
      ...value, definitionId: existing.id, expectedRevision: existing.revision, sourceId,
    }));
    await client.invalidateQueries();
  }}>{(value, update) => <>
    <Field label="节点名称"><Input value={value.name} onChange={(e) => update({ ...value, name: e.target.value })} /></Field>
    <Field label="新连接链接"><Input.Password value={value.uri} placeholder="留空表示仅修改名称，保留原连接参数"
      onChange={(e) => update({ ...value, uri: e.target.value })} /></Field>
  </>}</DetailModal>;
}

/** Opens the unified source editor: static sources get the node split view, URL subscriptions get name/address. */
function SourceEditor({ source, close }: { source: SourceSummary; close: () => void }) {
  return source.kind === 'url' && !source.manual
    ? <SourceAddressEditor source={source} close={close} />
    : <SourceNodesEditor source={source} close={close} />;
}

function SourceAddressEditor({ source, close }: { source: SourceSummary; close: () => void }) {
  const client = useQueryClient();
  return <DetailModal title="编辑来源" initial={{ name: source.name, url: '' }} close={close}
    save={async ({ name, url }) => {
      // Renaming bumps the workspace revision, so the address update reuses it.
      let revision = source.entryRevision ?? '';
      if (name.trim() !== source.name) {
        const updated = await read(SourceService.Update({
          id: source.id, name: name.trim(), expectedRevision: source.revision,
        }));
        revision = updated.revision;
      }
      if (url.trim()) {
        await read(SourceService.UpdateEntry({ entryId: source.entryId, url: url.trim(), expectedRevision: revision }));
      }
      await client.invalidateQueries();
    }}>{(value, update) => <>
      <Field label="来源名称"><Input value={value.name} onChange={(e) => update({ ...value, name: e.target.value })} /></Field>
      <Field label="订阅地址">
        <Input.Password value={value.url} placeholder="留空表示不修改现有地址"
          onChange={(e) => update({ ...value, url: e.target.value })} />
      </Field>
      <span className="muted">更换地址后，来源会在下一次刷新时拉取新内容。</span>
    </>}</DetailModal>;
}

/** Dual-pane editor for any static source: paste URIs on the left, reorder nodes on the right. */
function SourceNodesEditor({ source, close }: { source: SourceSummary; close: () => void }) {
  const client = useQueryClient();
  const list = useQuery({
    queryKey: ['sources', source.id, 'editable'],
    queryFn: () => read(SourceService.ListEditableDefinitions({ sourceId: source.id })),
  });
  const [name, setName] = useState(source.name);
  const [items, setItems] = useState<DefinitionSummary[]>([]);
  const [revision, setRevision] = useState('');
  const [text, setText] = useState('');
  const [issues, setIssues] = useState<ManualImportIssue[]>([]);
  const [highlight, setHighlight] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [editing, setEditing] = useState<DefinitionSummary>();
  const [confirm, setConfirm] = useState<ConfirmCard>();
  useEffect(() => {
    if (!list.data) return;
    setItems(list.data.items ?? []);
    setRevision(list.data.revision);
  }, [list.data]);

  function apply(result: ManualImportResult) {
    setItems(result.items ?? []);
    setRevision(result.revision);
    setHighlight((result.added ?? []).map((item) => item.id));
    setIssues(result.issues ?? []);
    void client.invalidateQueries({ queryKey: ['sources'] });
  }
  async function batch(position: 'prepend' | 'append') {
    if (!text.trim() || busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const result = await read(SourceService.BatchImportManualDefinitions({
        text, position, expectedRevision: revision || undefined, sourceId: source.id,
      }));
      apply(result);
      if ((result.added ?? []).length) setText('');
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  }
  async function reorder(from: number, to: number) {
    if (busy) return;
    const next = reorderItems(items, from, to);
    const prior = items;
    setItems(next);
    setHighlight([]);
    setBusy(true);
    setError(undefined);
    try {
      const result = await read(SourceService.ReorderManualDefinitions({
        definitionIds: next.map((item) => item.id), expectedRevision: revision || undefined, sourceId: source.id,
      }));
      apply(result);
    } catch (err) {
      setItems(prior);
      setError(err);
    } finally {
      setBusy(false);
    }
  }
  async function previewDelete(definition: DefinitionSummary) {
    if (busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const impact = await read(SourceService.PreviewDeleteManualDefinition({
        id: definition.id, expectedRevision: definition.revision, sourceId: source.id,
      }));
      const remove = async () => {
        await read(SourceService.DeleteManualDefinition({ token: impact.token }));
        setConfirm(undefined);
        await list.refetch();
        await client.invalidateQueries({ queryKey: ['sources'] });
      };
      if ((impact.dependents ?? []).length || impact.missingNodes > 0) {
        setConfirm({
          title: '删除节点',
          subject: definition.name,
          description: `删除该连接定义后，${impact.missingNodes ?? 0} 个逻辑节点失去来源。`,
          detail: (impact.dependents ?? []).length > 0
            ? <DependencyList label="受影响的资源与配置" ids={(impact.dependents ?? []).map(({ id }) => id)} />
            : <span className="muted">没有代理组或配置引用该节点。</span>,
          confirmText: '确认删除',
          onConfirm: remove,
        });
        return;
      }
      await remove();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  }

  return <><SplitEditorModal<{ uris: string[] }>
    title={'编辑来源 · ' + source.name}
    dirty={name.trim() !== source.name}
    error={error ?? list.error}
    onClose={close}
    headerBar={<Field label="来源名称"><Input value={name} onChange={(event) => setName(event.target.value)} /></Field>}
    onSave={async (override) => {
      if (!name.trim()) throw new Error('请填写来源名称。');
      let current = revision;
      if (override) {
        const result = await read(SourceService.ReplaceManualDefinitions({
          text: override.uris.join('\n'), expectedRevision: revision || undefined, sourceId: source.id,
        }));
        if ((result.issues ?? []).length) {
          setIssues(result.issues ?? []);
          throw new Error('部分节点链接未能通过解析：' + (result.issues ?? []).map((issue) => `第 ${issue.line} 行 ${issue.message}`).join('；'));
        }
        apply(result);
        current = result.revision;
      }
      if (name.trim() !== source.name) {
        await read(SourceService.Update({ id: source.id, name: name.trim(), expectedRevision: current }));
        await client.invalidateQueries({ queryKey: ['sources'] });
      }
      return true;
    }}
    left={<div className="rule-form">
      <p className="muted">粘贴 anytls / hysteria2 / vless 等节点链接，每行一条；也支持整段 Base64 编码的订阅内容。</p>
      <Input.TextArea rows={8} value={text} spellCheck={false}
        placeholder="多条 URI 请使用换行分隔（支持 Base64 编码）"
        style={{ minHeight: 160 }} onChange={(event) => setText(event.target.value)} />
      <Button type="primary" className="full-btn" loading={busy} disabled={!text.trim()} onClick={() => void batch('prepend')}>↑ 添加前置代理节点</Button>
      <Button type="primary" className="full-btn" loading={busy} disabled={!text.trim()} onClick={() => void batch('append')}>↓ 添加后置代理节点</Button>
      <p className="muted">新增节点会立即保存；右侧可拖拽排序，顺序决定订阅中的节点顺序。</p>
    </div>}
    right={<>
      <div className="section-toolbar"><strong>已保存节点</strong><span className="muted">{items.length} 个</span></div>
      {issues.length > 0 && <Alert type="warning" showIcon title="部分行未能导入"
        description={<ul>{issues.map((issue, index) => <li key={issue.line + '-' + issue.code + '-' + index}>第 {issue.line} 行：{issue.message}</li>)}</ul>}
        closable onClose={() => setIssues([])} />}
      <SortableCardList items={items} keyOf={(item) => item.id}
        filterText={(item) => item.name + ' ' + item.protocol}
        searchPlaceholder="过滤节点" emptyText="还没有节点，从左侧粘贴节点链接。"
        highlightKeys={highlight}
        onReorder={(from, to) => void reorder(from, to)}
        onDelete={(item) => void previewDelete(item)}
        extraActions={(item) => <IconAction title="编辑节点" icon={<EditOutlined />} onClick={() => setEditing(item)} />}
        renderCard={(item) => <>
          <div className="sortable-card-line"><span className="sortable-card-title">{item.name}</span></div>
          <div className="sortable-card-pills">
            <Pill tone="accent">{item.protocol}</Pill>
            {item.transport && <Pill>{item.transport}</Pill>}
            {item.tls && <Pill>TLS</Pill>}
            {item.udp && <Pill>UDP</Pill>}
          </div>
        </>} />
    </>}
    json={{
      serialize: () => serializeManualUrisJson([]),
      parse: parseManualUrisJson,
      apply: (value) => {
        // Keep pasted URIs when toggling back to visual; JSON save still replaces atomically.
        if (value.uris.length) setText(value.uris.join('\n'));
      },
      hint: '结构：{ "uris": ["anytls://..."] } 或纯 JSON 数组；保存会用此列表整体替换现有节点。',
      notice: <Alert type="warning" showIcon title="已保存节点的凭证在读取时会被遮蔽，JSON 中只显示占位符；替换时请粘贴完整的节点链接列表。" />,
    }}
  />
  <ConfirmCardModal card={confirm} close={() => setConfirm(undefined)} />
  {editing && <ManualEditor existing={editing} sourceId={source.id} close={() => setEditing(undefined)} />}
  </>;
}

function RawRecords({ entryId }: { entryId: string }) {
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
