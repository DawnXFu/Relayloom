import { useEffect, useState } from 'react';
import { Alert, Button, Input, Segmented, Space, Table } from 'antd';
import { useInfiniteQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import { Events } from '@wailsio/runtime';
import { DefinitionChanged, WorkspaceChanged } from '../../bindings/events';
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

  useEffect(() => {
    const invalidate = () => { void client.invalidateQueries({ queryKey: sourcesKey }); };
    const offSources = Events.On(DefinitionChanged, invalidate);
    const offWorkspace = Events.On(WorkspaceChanged, invalidate);
    return () => { offSources(); offWorkspace(); };
  }, [client]);

  const sources = useInfiniteQuery({
    queryKey: sourcesKey,
    initialPageParam: '',
    queryFn: async ({ pageParam }) => unwrap(await SourceService.List({ cursor: pageParam })),
    getNextPageParam: (last) => last.nextCursor || undefined,
  });
  const records = useInfiniteQuery({
    queryKey: [...sourcesKey, 'records', selected?.entryId],
    enabled: Boolean(selected),
    initialPageParam: 0,
    queryFn: async ({ pageParam }) => {
      if (!selected) throw new Error('请选择一个来源。');
      return unwrap(await SourceService.ListRawRecords({ entryId: selected.entryId, after: pageParam }));
    },
    getNextPageParam: (last) => last.next || undefined,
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
      setPreview(undefined);
      void client.invalidateQueries({ queryKey: sourcesKey });
    },
  });
  const busy = pick.isPending || analyze.isPending || commit.isPending;
  const error = commit.error ?? analyze.error ?? pick.error ?? sources.error ?? records.error;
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
        <Input
          aria-label="来源名称" placeholder="来源名称" value={name} maxLength={160} disabled={busy}
          onChange={(event) => { edit(); setName(event.target.value); }}
        />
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
            disabled={busy || !name.trim() || !(kind === 'file' ? fileHandle : input.trim())}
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
        aria-label="来源列表" rowKey="entryId" pagination={false} size="small" loading={sources.isPending}
        dataSource={sources.data?.pages.flatMap((page) => page.items ?? []).filter((item) => item !== null)}
        columns={[
          { title: '名称', render: (_, item) => <Button type="link" onClick={() => setSelected(item)}>{item.name}</Button> },
          { title: '入口类型', dataIndex: 'kind', render: (value: InputKind) => ({ url: '订阅地址', file: '本机文件', text: '粘贴输入' })[value] },
        ]}
      />
      {sources.hasNextPage && <Button loading={sources.isFetchingNextPage} onClick={() => void sources.fetchNextPage()}>更多来源</Button>}
      {selected && <>
        <h3>{selected.name}的解析记录</h3>
        <Table
          aria-label="脱敏解析记录" rowKey="index" pagination={false} size="small" loading={records.isPending}
          dataSource={records.data?.pages.flatMap((page) => page.items ?? []).filter((item) => item !== null)}
          columns={[
            { title: '序号', dataIndex: 'index' },
            { title: '协议', dataIndex: 'protocol' },
            { title: '状态', dataIndex: 'state', render: (state: string) => ({
              complete: '完整', unsupported: '暂不支持', error: '异常', non_node: '非节点',
            })[state] ?? state },
            { title: '诊断', dataIndex: 'code' },
          ]}
        />
        {records.hasNextPage && <Button loading={records.isFetchingNextPage} onClick={() => void records.fetchNextPage()}>更多记录</Button>}
      </>}
    </section>
  );
}
