import { useEffect, useState } from 'react';
import { Alert, Button, Input, Modal, Segmented, Space, Table } from 'antd';
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Events } from '@wailsio/runtime';
import { DefinitionChanged, SourceRefreshChanged, WorkspaceChanged } from '../../bindings/events';
import { SourceService } from '../../bindings/relayloom/internal/desktop';
import type { ImportPreview, Result, SourceSummary } from '../../bindings/relayloom/internal/desktop/models';

const sourcesKey = ['sources'] as const;

const failures: Record<string, string> = {
  EMPTY_INPUT: '输入为空。',
  INPUT_LIMIT: '输入超过大小限制。',
  NON_SUBSCRIPTION_PAGE: '服务器返回了网页，无法导入代理节点。',
  SOURCE_AUTH_FAILED: '服务器拒绝访问，请检查订阅凭据。',
  SOURCE_NETWORK_FAILED: '无法获取订阅，请检查地址与网络。',
  NO_COMPLETE_RECORDS: '未找到连接参数完整且可识别的节点。',
};

function unwrap<T>(result: Result<T>): T {
  if (result.ok && result.data !== null && result.data !== undefined) return result.data;
  throw new SourceProblem(result.error?.message ?? '无法读取来源操作结果，请重新打开来源列表。');
}

class SourceProblem extends Error {}

type InputKind = 'url' | 'file' | 'text';

export function SourceImports() {
  const client = useQueryClient();
  const [name, setName] = useState('');
  const [kind, setKind] = useState<InputKind>('url');
  const [input, setInput] = useState('');
  const [fileHandle, setFileHandle] = useState('');
  const [preview, setPreview] = useState<ImportPreview>();
  const [selected, setSelected] = useState<SourceSummary>();
  const [appendToSource, setAppendToSource] = useState<SourceSummary>();
  const [entryURL, setEntryURL] = useState<string>();
  const [removal, setRemoval] = useState<{ token: string; missingNodes: number }>();

  useEffect(() => {
    const invalidate = () => { void client.invalidateQueries({ queryKey: sourcesKey }); };
    const offSources = Events.On(DefinitionChanged, invalidate);
    const offWorkspace = Events.On(WorkspaceChanged, invalidate);
    const offRefresh = Events.On(SourceRefreshChanged, invalidate);
    return () => { offSources(); offWorkspace(); offRefresh(); };
  }, [client]);

  const sources = useInfiniteQuery({
    queryKey: sourcesKey,
    initialPageParam: '',
    queryFn: async ({ pageParam }) => unwrap(await SourceService.List({ cursor: pageParam })),
    getNextPageParam: (last) => last.nextCursor || undefined,
  });
  const records = useInfiniteQuery({
    queryKey: [...sourcesKey, 'records', selected?.entryId],
    enabled: Boolean(selected?.entryId),
    initialPageParam: 0,
    queryFn: async ({ pageParam }) => {
      if (!selected) throw new Error('请选择一个来源。');
      return unwrap(await SourceService.ListRawRecords({ entryId: selected.entryId, after: pageParam }));
    },
    getNextPageParam: (last) => last.next || undefined,
  });
  const entry = useQuery({
    queryKey: [...sourcesKey, 'entry', selected?.entryId],
    enabled: Boolean(selected?.entryId),
    queryFn: async () => unwrap(await SourceService.GetEntry({ entryId: selected?.entryId ?? '' })),
  });
  const refresh = useMutation({
    mutationFn: async (entryId: string) => unwrap(await SourceService.RefreshEntry({ entryId })),
    onSettled: () => { void client.invalidateQueries({ queryKey: sourcesKey }); },
  });
  const updateEntry = useMutation({
    mutationFn: async ({ entryId, url, expectedRevision }: { entryId: string; url: string; expectedRevision: string }) =>
      unwrap(await SourceService.UpdateEntry({ entryId, url, expectedRevision })),
    onSuccess: () => {
      setEntryURL(undefined);
      void client.invalidateQueries({ queryKey: sourcesKey });
    },
  });
  const previewRemoval = useMutation({
    mutationFn: async (entryId: string) => unwrap(await SourceService.PreviewRemoveEntry({ entryId })),
    onSuccess: setRemoval,
  });
  const removeEntry = useMutation({
    mutationFn: async (token: string) => unwrap(await SourceService.RemoveEntry({ token })),
    onSettled: () => setRemoval(undefined),
    onSuccess: () => {
      setSelected(undefined);
      void client.invalidateQueries({ queryKey: sourcesKey });
    },
  });
  const pick = useMutation({
    mutationFn: async () => unwrap(await SourceService.PickImportFile()),
    onSuccess: (value) => {
      if (!value.cancelled && value.handle) {
        setFileHandle(value.handle);
        setPreview(undefined);
      }
    },
  });
  const analyze = useMutation({
    mutationFn: async () => unwrap(await SourceService.PreviewImport({
      name,
      kind,
      url: kind === 'url' ? input : undefined,
      text: kind === 'text' ? input : undefined,
      inputHandle: kind === 'file' ? fileHandle : undefined,
      sourceId: appendToSource?.id,
    })),
    onMutate: () => { setPreview(undefined); commit.reset(); },
    onSuccess: setPreview,
    onSettled: () => setFileHandle(''),
  });
  const commit = useMutation({
    mutationFn: async (token: string) => unwrap(await SourceService.CommitImport({ token })),
    onSuccess: () => {
      setInput('');
      setName('');
      setAppendToSource(undefined);
      setPreview(undefined);
      void client.invalidateQueries({ queryKey: sourcesKey });
    },
  });
  const busy = pick.isPending || analyze.isPending || commit.isPending;
  const error = commit.error ?? analyze.error ?? pick.error ?? sources.error ?? records.error ??
    refresh.error ?? entry.error ?? previewRemoval.error ?? removeEntry.error;
  const edit = () => {
    setPreview(undefined);
    pick.reset();
    analyze.reset();
    commit.reset();
  };

  return (
    <section aria-labelledby="source-imports-title">
      <h2 id="source-imports-title">代理来源</h2>
      <Space orientation="vertical" size="middle">
        {error && <Alert type="error" title={error instanceof SourceProblem ? error.message : '无法完成来源操作，请重新读取。'} />}
        {appendToSource ? <Space>
          <span>追加入口到 {appendToSource.name}</span>
          <Button onClick={() => { edit(); setAppendToSource(undefined); }}>取消追加</Button>
        </Space> : <Input
          aria-label="来源名称" placeholder="来源名称" value={name} maxLength={160} disabled={busy}
          onChange={(event) => { edit(); setName(event.target.value); }}
        />}
        <Segmented<InputKind>
          value={kind} disabled={busy} options={[
            { label: '订阅地址', value: 'url' },
            { label: '本机文件', value: 'file' },
            { label: '粘贴节点', value: 'text' },
          ]}
          onChange={(next) => { edit(); setKind(next); setInput(''); setFileHandle(''); }}
        />
        {kind === 'url' && <Input.Password
          aria-label="订阅地址" placeholder="https://…" value={input} maxLength={8192} disabled={busy}
          onChange={(event) => { edit(); setInput(event.target.value); }}
        />}
        {kind === 'text' && <Input.TextArea
          aria-label="节点链接或 Base64" placeholder="节点链接或 Base64" value={input} maxLength={262144}
          autoSize={{ minRows: 3, maxRows: 8 }} disabled={busy}
          onChange={(event) => { edit(); setInput(event.target.value); }}
        />}
        {kind === 'file' && <Button loading={pick.isPending} disabled={busy} onClick={() => pick.mutate()}>
          {fileHandle ? '重新选择导入文件' : '选择导入文件'}
        </Button>}
        <Space wrap>
          <Button
            disabled={busy || !(appendToSource || name.trim()) || !(kind === 'file' ? fileHandle : input.trim())}
            loading={analyze.isPending} onClick={() => analyze.mutate()}
          >预览导入</Button>
          {preview?.token && <Button type="primary" disabled={busy} loading={commit.isPending}
            onClick={() => { if (preview.token) commit.mutate(preview.token); }}
          >确认导入</Button>}
        </Space>
        {preview && <Alert type={preview.code || preview.issueCount ? 'warning' : 'info'}
          title={preview.code ? failures[preview.code] ?? `无法导入（${preview.code}）` :
            `${preview.completeCount} 条完整节点，${preview.issueCount} 条异常，${preview.otherCount} 条非节点内容`}
        />}
      </Space>
      <Table<SourceSummary>
        aria-label="来源列表" rowKey={(item) => item.entryId || item.id} pagination={false} size="small" loading={sources.isPending}
        dataSource={sources.data?.pages.flatMap((page) => page.items ?? []).filter((item) => item !== null)}
        columns={[
          { title: '名称', render: (_, item) => <Button type="link" onClick={() => { setSelected(item); refresh.reset(); }}>{item.name}</Button> },
          { title: '入口类型', dataIndex: 'kind', render: (value: InputKind) => ({ url: '订阅地址', file: '本机文件', text: '粘贴输入' })[value] ?? '无入口' },
          { title: '操作', render: (_, item) => <Button disabled={busy} onClick={() => { edit(); setAppendToSource(item); }}>追加入口</Button> },
        ]}
      />
      {sources.hasNextPage && <Button loading={sources.isFetchingNextPage} onClick={() => void sources.fetchNextPage()}>更多来源</Button>}
      {selected?.entryId && <>
        <h3>{selected.name}的解析记录</h3>
        {selected.kind === 'url' && <Space wrap>
          <Button loading={refresh.isPending} onClick={() => refresh.mutate(selected.entryId)}>刷新入口</Button>
          <Button disabled={!entry.data} onClick={() => { updateEntry.reset(); setEntryURL(''); }}>更换订阅地址</Button>
        </Space>}
        <Button danger loading={previewRemoval.isPending} onClick={() => previewRemoval.mutate(selected.entryId)}>移除入口</Button>
        {entry.data?.refresh.state && entry.data.refresh.state !== 'static' && (() => {
          const result = entry.data.refresh;
          const state = ({ updated: '已更新', unchanged: '内容未变化', failed: '刷新失败，保留上次有效内容', pending: '待刷新' } as Record<string, string>)[result.state] ?? result.state;
          return <Alert type={result.state === 'failed' ? 'warning' : 'info'} title={state}
            description={[result.code, result.lastSuccess && `上次成功 ${new Date(result.lastSuccess).toLocaleString()}`,
              result.state === 'updated' && `新增 ${result.added}，移除 ${result.removed}，变更 ${result.changed}`,
              result.metadataChanged && '服务元信息已变化', result.conflicts > 0 && `身份关联冲突 ${result.conflicts} 条`].filter(Boolean).join(' · ')}
          />;
        })()}
        <Table
          aria-label="脱敏解析记录" rowKey="index" pagination={false} size="small" loading={records.isPending}
          dataSource={records.data?.pages.flatMap((page) => page.items ?? []).filter((item) => item !== null)}
          columns={[
            { title: '序号', dataIndex: 'index' },
            { title: '协议', dataIndex: 'protocol' },
            { title: '状态', dataIndex: 'state', render: (state: string) => ({
              complete: '完整', unsupported: '暂不支持', error: '异常', non_node: '非节点',
            })[state] ?? state },
            { title: '诊断', render: (_, row) => row.identityConflict ? '节点身份关联有冲突' : row.code },
          ]}
        />
        {records.hasNextPage && <Button loading={records.isFetchingNextPage} onClick={() => void records.fetchNextPage()}>更多记录</Button>}
      </>}
      <Modal title="更换订阅地址" open={entryURL !== undefined} okText="保存" cancelText="取消"
        confirmLoading={updateEntry.isPending} onCancel={() => setEntryURL(undefined)}
        onOk={() => {
          if (selected && entry.data && entryURL) updateEntry.mutate({ entryId: selected.entryId, expectedRevision: entry.data.revision, url: entryURL });
        }}
      >
        {updateEntry.error && <Alert title={updateEntry.error instanceof SourceProblem ? updateEntry.error.message : '无法保存入口。'} type="error" />}
        <Input.Password aria-label="新的订阅地址" value={entryURL ?? ''} onChange={(event) => setEntryURL(event.target.value)} />
      </Modal>
      <Modal title="移除入口" open={Boolean(removal)} okText="确认移除" cancelText="取消"
        okButtonProps={{ danger: true }} confirmLoading={removeEntry.isPending}
        onCancel={() => setRemoval(undefined)} onOk={() => { if (removal) removeEntry.mutate(removal.token); }}
      >
        <p>移除后有 {removal?.missingNodes ?? 0} 个逻辑节点失去来源。现有引用将保留。</p>
      </Modal>
    </section>
  );
}
