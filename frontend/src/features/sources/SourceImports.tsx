import { useEffect, useRef, useState } from 'react';
import { Alert, Button, Collapse, Input, Modal, Segmented, Select, Space, Table, Tabs, Tag } from 'antd';
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { SourceService, TasksService, WorkspaceService } from '../../bindings/relayloom/internal/desktop';
import type { DefinitionSummary, DetectionScope, ImportPreview, EntryRemovalPreview, SourceDeleteImpact, SourceEntrySummary, SourceSummary } from '../../bindings/relayloom/internal/desktop/models';
import { read } from '../../shared/api';
import { useResourceNames, useSources } from '../../shared/catalog';
import { detectionCounts, diagnosticLabel } from '../../shared/presentation';
import { DataState, DetailModal, Field, useAction, useDraftGuard, useWorkbench } from '../../shared/workbench';

const kinds = { url: '订阅地址', file: '本机文件', text: '粘贴节点' };
type Kind = keyof typeof kinds;

export function SourceImports() {
  const wb = useWorkbench();
  const action = useAction();
  const client = useQueryClient();
  const [opened, open] = useState<string>();
  const [renaming, setRenaming] = useState<SourceSummary>();
  const [importing, setImporting] = useState<{ source?: SourceSummary; manual?: boolean }>();
  const [importNotice, setImportNotice] = useState<string>();
  const sources = useInfiniteQuery({ queryKey: ['sources'], initialPageParam: '',
    queryFn: ({ pageParam }) => read(SourceService.List({ cursor: pageParam })),
    getNextPageParam: (page) => page.nextCursor || undefined });
  const rows = sources.data?.pages.flatMap(page => page.items ?? []) ?? [];
  const selected = rows.find((row) => row.id === opened);
  useEffect(() => {
    wb.locate(selected && { title: selected.name, close: () => open(undefined) });
    return () => wb.locate(undefined);
  }, [selected?.id, selected?.name]);

  function previewDelete(row: SourceSummary) {
    action.run(async () => {
      const impact = await read(SourceService.PreviewDelete({ id: row.id, expectedRevision: row.revision }));
      wb.drawer('删除来源', <SourceDeleteConfirmation name={row.name} impact={impact}
        onDeleted={() => open((id) => id === row.id ? undefined : id)} />);
    });
  }

  return <section className="page">
    <div className="page-header"><h1>代理来源</h1><Space wrap>
      <Button onClick={() => setImporting({ manual: true })}>新增自建节点</Button>
      <Button onClick={() => wb.drawer('检测全部节点', <DetectionPanel scope="all" autoStart />)}>检测全部</Button>
      <Button type="primary" onClick={() => setImporting({})}>导入来源</Button>
    </Space></div>
    {action.notice}
    {importNotice && <Alert type="warning" closable showIcon title={importNotice} onClose={() => setImportNotice(undefined)} />}
    <DataState loading={sources.isPending} error={sources.error} empty={!sources.data?.pages.some(page => page.items?.length)} text="暂无来源">
      <Table<SourceSummary> rowKey="id" size="small" pagination={false}
        dataSource={rows}
        expandable={{ expandedRowKeys: opened ? [opened] : [], onExpand: (next, row) => wb.guard(() => open(next ? row.id : undefined)),
          expandedRowRender: (row) => <SourceDetail source={row} /> }}
        columns={[
          { title: '名称', ellipsis: true, render: (_, row) => <Button type="link" onClick={() => wb.guard(() => open(opened === row.id ? undefined : row.id))}>{row.name}</Button> },
          { title: '导入日期', width: 180, render: (_, row) => row.importedAt ? new Date(row.importedAt).toLocaleString() : '—' },
          { title: '操作', width: 500, render: (_, row) => <Space size={4} className="table-actions">
            <Button size="small" onClick={() => setImporting({ source: row })}>追加入口</Button>
            <Button size="small" onClick={() => action.run(async () => { await read(SourceService.RefreshSource({ sourceId: row.id })); })}>刷新来源</Button>
            <Button size="small" onClick={() => wb.drawer('来源检测 · ' + row.name, <DetectionPanel scope="source" subjectId={row.id} subjectName={row.name} autoStart />)}>检测</Button>
            <Button size="small" onClick={() => wb.guard(() => setRenaming(row))}>重命名</Button>
            <Button size="small" danger disabled={action.busy} onClick={() => wb.guard(() => previewDelete(row))}>删除来源</Button>
          </Space> },
        ]} />
    </DataState>
    {sources.hasNextPage && <Button onClick={() => void sources.fetchNextPage()}>更多来源</Button>}
    {renaming && <DetailModal title="重命名来源" initial={renaming.name} close={() => setRenaming(undefined)}
      save={async (name) => {
        await read(SourceService.Update({ id: renaming.id, name, expectedRevision: renaming.revision }));
        await client.invalidateQueries();
      }}>{(name, update) => <Field label="来源名称"><Input value={name} onChange={(event) => update(event.target.value)} /></Field>}</DetailModal>}
    {importing?.manual ? <ManualEditor close={() => setImporting(undefined)} />
      : importing && <ImportModal source={importing.source} close={() => setImporting(undefined)}
        onImported={(issues) => setImportNotice(issues > 0
          ? `已导入来源，其中 ${issues} 条节点未通过解析。请在来源详情的“解析记录”中查看原因。`
          : undefined)} />}
  </section>;
}

function SourceDeleteConfirmation({ name, impact, onDeleted }: {
  name: string; impact: SourceDeleteImpact; onDeleted: () => void;
}) {
  const wb = useWorkbench();
  const action = useAction();
  return <div className="editor-grid">
    {action.notice}
    <strong>{name}</strong>
    <p>将删除 {impact.entryCount} 个入口和 {impact.nodeCount} 个逻辑节点。依赖者保留，缺失的引用需要重新选择。</p>
    <DependencyList label="受影响的代理组" ids={impact.groupIds ?? []} />
    <DependencyList label="受影响的配置" ids={impact.configurationIds ?? []} />
    <Space>
      <Button onClick={wb.closeDrawer}>取消</Button>
      <Button danger type="primary" loading={action.busy} onClick={() => action.run(async () => {
        await read(SourceService.Delete({ token: impact.token }));
        onDeleted();
        wb.closeDrawer();
      })}>确认删除来源</Button>
    </Space>
  </div>;
}

function DependencyList({ label, ids }: { label: string; ids: string[] }) {
  const names = useResourceNames();
  return <div><strong>{label}（{ids.length}）</strong>
    {ids.length > 0 && <ul>{ids.map((id) => <li key={id}>{names.get(id) ?? <code>{id}</code>}</li>)}</ul>}
  </div>;
}

function ImportModal({ source, close, onImported }: {
  source?: SourceSummary; close: () => void; onImported: (issues: number) => void;
}) {
  const wb = useWorkbench();
  const client = useQueryClient();
  const action = useAction();
  const [name, setName] = useState('');
  const [kind, setKind] = useState<Kind>('url');
  const [input, setInput] = useState('');
  const [handle, setHandle] = useState('');
  const [preview, setPreview] = useState<ImportPreview>();
  const canImport = !action.busy && Boolean(source || name.trim()) && Boolean(kind === 'file' ? handle : input.trim());
  async function importNow() {
    const result = await read(SourceService.PreviewImport({ name, kind, sourceId: source?.id,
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
  return <Modal open centered title={source ? '追加入口 · ' + source.name : '导入来源'} onCancel={() => wb.guard(close)} mask={{ closable: false }}
    footer={<Space>
      <Button onClick={() => wb.guard(close)}>取消</Button>
      <Button type="primary" loading={action.busy} disabled={!canImport}
        onClick={() => action.run(async () => { await importNow(); })}>导入</Button>
    </Space>}>
    <div className="editor-grid">
      {action.notice}
      {!source && <Field label="来源名称"><Input value={name} onChange={(e) => { setName(e.target.value); setPreview(undefined); }} /></Field>}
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

function SourceDetail({ source }: { source: SourceSummary }) {
  const wb = useWorkbench();
  const client = useQueryClient();
  const action = useAction();
  const [entry, setEntry] = useState<SourceEntrySummary>();
  const [editing, setEditing] = useState<SourceEntrySummary>();
  const [tab, setTab] = useState('entries');
  const [manual, setManual] = useState<DefinitionSummary>();
  const [removal, setRemoval] = useState<EntryRemovalPreview>();
  const [deleteManual, setDeleteManual] = useState<{ definition: DefinitionSummary; impact: EntryRemovalPreview }>();
  const entries = useQuery({ queryKey: ['sources', source.id, 'entries'],
    queryFn: () => read(SourceService.ListEntries({ sourceId: source.id })) });
  const nodes = useQuery({ queryKey: ['sources', source.id, 'nodes'], enabled: tab === 'nodes',
    queryFn: () => read(SourceService.ListNodes({ sourceId: source.id })) });
  return <div className="inline-detail">{action.notice}
    <Tabs size="small" activeKey={tab} onChange={(next) => wb.guard(() => setTab(next))} items={[
      { key: 'entries', label: '来源入口与记录', children: <>
        <DataState loading={entries.isPending} error={entries.error}>
          <Table<SourceEntrySummary> rowKey="id" dataSource={entries.data ?? []} size="small" pagination={false} columns={[
            { title: '入口类型', width: 110, render: (_, row) => kinds[row.kind as Kind] ?? row.kind },
            { title: '刷新状态', render: (_, row) => <>
              <Tag color={row.status.refresh.state === 'failed' ? 'warning' : 'default'}>{({ updated: '已更新', unchanged: '无变化', failed: '刷新失败', pending: '待刷新', static: '静态' } as Record<string, string>)[row.status.refresh.state] ?? row.status.refresh.state}</Tag>
              {row.status.refresh.code && <span>{diagnosticLabel(row.status.refresh.code)}</span>}
              {row.status.refresh.state === 'updated' && <small className="refresh-delta">
                增 {row.status.refresh.added} · 删 {row.status.refresh.removed} · 改 {row.status.refresh.changed}
                {row.status.refresh.metadataChanged && ' · 服务信息已更新'}
                {row.status.refresh.conflicts > 0 && ' · 身份冲突 ' + row.status.refresh.conflicts}
              </small>}
            </> },
            { title: '上次成功', width: 180, render: (_, row) => row.status.refresh.lastSuccess ? new Date(row.status.refresh.lastSuccess).toLocaleString() : '—' },
            { title: '操作', width: 300, render: (_, row) => <Space size={4} className="table-actions">
              <Button size="small" onClick={() => setEntry(entry?.id === row.id ? undefined : row)}>解析记录</Button>
              {row.kind === 'url' && <>
                <Button size="small" onClick={() => action.run(async () => { await read(SourceService.RefreshEntry({ entryId: row.id })); })}>刷新</Button>
                <Button size="small" onClick={() => setEditing(row)}>更换地址</Button>
              </>}
              {!row.manual && <Button size="small" danger onClick={() => action.run(async () => {
                setRemoval(await read(SourceService.PreviewRemoveEntry({ entryId: row.id })));
              })}>移除</Button>}
            </Space> },
          ]} />
        </DataState>
        {entry && <RawRecords entry={entry} />}
      </> },
      { key: 'nodes', label: '逻辑节点与检测', children: <div className="editor-grid">
        <Space><Button onClick={() => wb.drawer('来源检测 · ' + source.name, <DetectionPanel scope="source" subjectId={source.id} subjectName={source.name} />)}>检测概况</Button></Space>
        <DataState loading={nodes.isPending} error={nodes.error} empty={!nodes.data?.length} text="暂无逻辑节点">
          {(nodes.data ?? []).map((node) => <div className="panel" key={node.id}>
            <div className="section-header"><strong>{node.name}</strong>
              <Button size="small" onClick={() => wb.drawer('逻辑节点检测 · ' + node.name, <DetectionPanel scope="node" subjectId={node.id} subjectName={node.name} />)}>检测节点</Button></div>
            <Table<DefinitionSummary> rowKey="id" dataSource={node.definitions ?? []} size="small" pagination={false} columns={[
              { title: '连接定义', dataIndex: 'name', ellipsis: true },
              { title: '协议', width: 180, render: (_, row) => [row.protocol, row.transport, row.tls && 'TLS'].filter(Boolean).join(' · ') },
              { title: '操作', width: 280, render: (_, row) => <Space size={4} className="table-actions">
                <Button size="small" onClick={() => wb.drawer('连接定义检测 · ' + row.name, <DetectionPanel scope="definition" subjectId={row.id} subjectName={row.name} />)}>检测结果</Button>
                {row.manual && <><Button size="small" onClick={() => setManual(row)}>编辑</Button><Button size="small" danger onClick={() => wb.guard(() => action.run(async () => {
                  const impact = await read(SourceService.PreviewDeleteManualDefinition({ id: row.id, expectedRevision: row.revision }));
                  setDeleteManual({ definition: row, impact });
                }))}>删除</Button></>}
              </Space> },
            ]} />
          </div>)}
        </DataState>
      </div> },
    ]} />
    {editing && <DetailModal title="更换订阅地址" initial="" close={() => setEditing(undefined)}
      save={async (url) => {
        await read(SourceService.UpdateEntry({ entryId: editing.id, url, expectedRevision: editing.status.revision }));
        await client.invalidateQueries({ queryKey: ['sources'] });
      }}>{(url, update) => <Field label="新的订阅地址"><Input.Password value={url} onChange={(e) => update(e.target.value)} /></Field>}</DetailModal>}
    {manual && <ManualEditor existing={manual} close={() => setManual(undefined)} />}
    <Modal open={Boolean(removal)} title="移除来源入口" okText="确认移除" cancelText="取消" okButtonProps={{ danger: true }}
      onCancel={() => setRemoval(undefined)} onOk={() => action.run(async () => {
        if (!removal) return;
        await read(SourceService.RemoveEntry({ token: removal.token }));
        setRemoval(undefined);
        setEntry(undefined);
      })}>
      <p>移除后有 {removal?.missingNodes ?? 0} 个逻辑节点失去来源，已有引用会显示缺失影响。</p>
      <DependencyList label="受影响的资源与配置" ids={(removal?.dependents ?? []).map(({ id }) => id)} />
    </Modal>
    <Modal open={Boolean(deleteManual)} title="删除自建节点" okText="确认删除" cancelText="取消" okButtonProps={{ danger: true }}
      onCancel={() => setDeleteManual(undefined)} onOk={() => action.run(async () => {
        if (!deleteManual) return;
        await read(SourceService.DeleteManualDefinition({ token: deleteManual.impact.token }));
        setDeleteManual(undefined);
      })}>
      <p>删除 {deleteManual?.definition.name} 的连接定义后，{deleteManual?.impact.missingNodes ?? 0} 个逻辑节点失去来源。</p>
      <DependencyList label="受影响的资源与配置" ids={(deleteManual?.impact.dependents ?? []).map(({ id }) => id)} />
    </Modal>
  </div>;
}

function ManualEditor({ existing, close }: { existing?: DefinitionSummary; close: () => void }) {
  const client = useQueryClient();
  return <DetailModal title={existing ? '编辑自建节点' : '新增自建节点'} initial={{ name: existing?.name ?? '', uri: '' }} close={close} save={async (value) => {
    await read(existing ? SourceService.UpdateManualDefinition({ ...value, definitionId: existing.id, expectedRevision: existing.revision })
      : SourceService.CreateManualDefinition(value));
    await client.invalidateQueries({ queryKey: ['sources'] });
  }}>{(value, update) => <>
    <Field label="节点名称"><Input value={value.name} onChange={(e) => update({ ...value, name: e.target.value })} /></Field>
    <Field label={existing ? '替换连接链接' : '连接链接'}><Input.Password value={value.uri} onChange={(e) => update({ ...value, uri: e.target.value })} /></Field>
  </>}</DetailModal>;
}

function RawRecords({ entry }: { entry: SourceEntrySummary }) {
  const records = useInfiniteQuery({ queryKey: ['sources', 'records', entry.id], initialPageParam: 0,
    queryFn: ({ pageParam }) => read(SourceService.ListRawRecords({ entryId: entry.id, after: pageParam })),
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

const probeState: Record<string, string> = { pass: '通过', fail: '失败', not_tested: '未检测', indeterminate: '无法确认' };

function DetectionPanel(scope: DetectionScope & { autoStart?: boolean; subjectName?: string }) {
  const action = useAction();
  const [endpointIds, setEndpoints] = useState<string[]>([]);
  const autoStarted = useRef(false);
  const key = ['detection', scope.scope, scope.subjectId];
  const summary = useQuery({ queryKey: [...key, 'summary'], queryFn: () => read(TasksService.GetDetectionSummary(scope)) });
  const results = useQuery({ queryKey: [...key, 'results'], queryFn: () => read(TasksService.ListDetectionResults(scope)) });
  const settings = useQuery({ queryKey: ['workspace', 'settings'], queryFn: () => read(WorkspaceService.GetSettings()) });
  const nodes = useQuery({
    queryKey: ['source-nodes', scope.subjectId],
    queryFn: () => read(SourceService.ListNodes({ sourceId: scope.subjectId! })),
    enabled: scope.scope === 'source' && Boolean(scope.subjectId),
  });
  const sources = useSources();
  const allNodes = useQuery({
    queryKey: ['detection-nodes', 'all'],
    enabled: scope.scope === 'all' && Boolean(sources.data),
    queryFn: async () => {
      const pages = await Promise.all((sources.data ?? []).map((source) => read(SourceService.ListNodes({ sourceId: source.id }))));
      return pages.flatMap((page) => page ?? []);
    },
  });
  const nodeDetail = useQuery({
    queryKey: ['detection-node', scope.subjectId],
    enabled: scope.scope === 'node' && Boolean(scope.subjectId),
    queryFn: () => read(SourceService.GetNode({ id: scope.subjectId! })),
  });
  const endpoints = settings.data?.detectionEndpoints ?? [];
  const names = new Map<string, string>();
  const knownNodes = scope.scope === 'all' ? allNodes.data ?? [] : scope.scope === 'source' ? nodes.data ?? [] : [nodeDetail.data];
  for (const node of knownNodes) {
    if (!node) continue;
    for (const definition of node.definitions ?? []) {
      names.set(definition.id, definition.name && definition.name !== node.name ? `${node.name} / ${definition.name}` : node.name);
    }
  }
  async function start() {
    await read(TasksService.StartDetection({
      ...scope, requestId: crypto.randomUUID(), endpointIds: endpointIds.length ? endpointIds : undefined,
    }));
    window.setTimeout(() => {
      void summary.refetch();
      void results.refetch();
    }, 1500);
    window.setTimeout(() => {
      void summary.refetch();
      void results.refetch();
    }, 5000);
  }
  useEffect(() => {
    if (!scope.autoStart || autoStarted.current || !settings.data) return;
    autoStarted.current = true;
    void start();
    // Auto-start only once per opened panel; explicit re-runs use the button.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [settings.data]);
  return <div className="editor-grid">
    {action.notice}
    <Space><Button type="primary" loading={action.busy} onClick={() => action.run(start)}>重新检测</Button>
      <span>使用默认连通性检测端点，打开面板时会自动开始一次。</span></Space>
    <Collapse ghost items={[{ key: 'advanced', label: '高级：自定义检测端点', children:
      <Field label="检测端点"><Select mode="multiple" value={endpointIds} onChange={setEndpoints} placeholder="使用工作区默认端点"
        options={endpoints.map((endpoint) => ({ value: endpoint.id, label: endpoint.name }))} /></Field> }]} />
    <DataState loading={summary.isPending} error={summary.error}>
      <Space wrap>{detectionCounts(summary.data).map((item) => <Tag key={item.label} color={item.color}>{item.label} {item.count}</Tag>)}</Space>
    </DataState>
    <DataState loading={results.isPending} error={results.error} empty={!results.data?.length} text="暂无当前连接参数的检测结果">
      {(results.data ?? []).map((result) => <div className="panel" key={result.definitionId + '/' + result.endpointId}>
        <strong>{names.get(result.definitionId) ?? scope.subjectName ?? result.definitionId}</strong>
        <p>TCP {probeState[result.tcpState] ?? result.tcpState} · UDP {probeState[result.udpState] ?? result.udpState}
          {result.latencyMs !== undefined && <span> · {result.latencyMs} ms</span>}</p>
        <small>{[endpoints.find((endpoint) => endpoint.id === result.endpointId)?.name ?? result.endpointId,
          result.exitIp, result.geo, result.reason && diagnosticLabel(result.reason),
          new Date(result.checkedAt).toLocaleString()].filter(Boolean).join(' · ')}</small>
      </div>)}
    </DataState>
  </div>;
}
