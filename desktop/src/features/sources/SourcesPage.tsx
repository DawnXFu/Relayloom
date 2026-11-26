"use client";

/**
 * /sources — the source domain (#31).
 *
 * A source is either an airport subscription URL (rendered as a mihomo
 * `proxy-providers` entry the kernel refreshes at runtime) or an inline node
 * collection (rendered into `proxies`). A configuration references sources in order.
 *
 * Plaintext subscription URLs never come back from the backend — the list
 * shows `masked_url` only, and this page never logs or echoes what was typed
 * after the create call returns.
 */

import { useCallback, useMemo, useState } from 'react';
import {
  Button,
  Card,
  Checkbox,
  Empty,
  Input,
  Modal,
  Popconfirm,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd';
import type { TableProps } from 'antd';
import { PlusOutlined, ReloadOutlined } from '@ant-design/icons';

import {
  ApiCallError,
  createSource,
  deleteSource,
  getSource,
  listSources,
  refreshSource,
  updateSource,
} from '../../api/client';
import type { Source } from '../../types';
import { errorText, PageHeader, Status, useBooted } from '../ui';
import { useStartup } from '../../app/startup';

const KIND_LABEL: Record<string, string> = {
  subscription: '机场订阅',
  inline: '内联节点',
};

const REGION_OPTIONS = [
  ['HK', '香港'], ['TW', '台湾'], ['JP', '日本'], ['SG', '新加坡'],
  ['US', '美国'], ['KR', '韩国'], ['UK', '英国'], ['DE', '德国'],
  ['FR', '法国'], ['NL', '荷兰'], ['CA', '加拿大'], ['AU', '澳大利亚'],
  ['RU', '俄罗斯'], ['IN', '印度'], ['TR', '土耳其'], ['AE', '阿联酋'],
  ['TH', '泰国'], ['MY', '马来西亚'], ['PH', '菲律宾'], ['VN', '越南'],
  ['ID', '印度尼西亚'], ['BR', '巴西'],
].map(([value, label]) => ({ value, label: `${label} (${value})` }));

function when(value: string | null): string {
  if (!value) return '—';
  return value.replace('T', ' ').replace(/\..*$/, '');
}

/** Field-level diagnostics from the node parser (line numbers included). */
function lineDiagnostics(err: unknown): string | null {
  if (!(err instanceof ApiCallError)) return null;
  const parts: string[] = [];
  for (const detail of err.details as Array<Record<string, unknown>>) {
    if (!detail || typeof detail !== 'object') continue;
    const line = typeof detail.line === 'number' ? detail.line : null;
    const message = typeof detail.message === 'string' ? detail.message : err.message;
    if (line !== null) {
      parts.push(`第 ${line} 行：${message}`);
    } else {
      parts.push(message);
    }
  }
  return parts.length > 0 ? parts.join('；') : null;
}

export function SourcesPage() {
  const startup = useStartup();
  const [items, setItems] = useState<Source[] | null>(null);
  const [revision, setRevision] = useState(1);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [createKind, setCreateKind] = useState<'subscription' | 'inline' | null>(null);
  const [draftName, setDraftName] = useState('');
  const [draftUrl, setDraftUrl] = useState('');
  const [draftNodes, setDraftNodes] = useState('');
  const [createError, setCreateError] = useState<string | null>(null);
  const [excludeFor, setExcludeFor] = useState<Source | null>(null);
  const [excluded, setExcluded] = useState<Record<string, boolean>>({});
  const [regionSource, setRegionSource] = useState<Source | null>(null);
  const [draftRegions, setDraftRegions] = useState<string[]>([]);
  const [regionError, setRegionError] = useState<string | null>(null);

  const load = useCallback(async () => {
    const list = await listSources();
    setItems(list.data.items);
    setRevision(list.data.revision);
  }, []);

  const { booted, failed, error: bootError, reconnect } = useBooted(async () => {
    setError(null);
    if (!startup.ready) {
      setItems(null);
      return;
    }
    await load();
  }, [startup.ready, startup.retryKey, load]);

  async function run(fn: () => Promise<void>) {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      await fn();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }

  const enabledSubscriptions = useMemo(
    () => (items ?? []).filter((s) => s.enabled && s.kind === 'subscription').length,
    [items],
  );
  const enabledInlineNodes = useMemo(
    () => (items ?? []).filter((s) => s.enabled && s.kind === 'inline').reduce((sum, s) => sum + s.node_count, 0),
    [items],
  );
  const excludedCount = useMemo(
    () => (items ?? []).reduce((sum, s) => sum + s.excluded.length, 0),
    [items],
  );

  function openCreate(kind: 'subscription' | 'inline') {
    setCreateKind(kind);
    setDraftName('');
    setDraftUrl('');
    setDraftNodes('');
    setCreateError(null);
  }

  async function submitCreate() {
    if (!createKind) return;
    setCreateError(null);
    setBusy(true);
    try {
      if (createKind === 'subscription') {
        await createSource({ kind: 'subscription', name: draftName.trim(), url: draftUrl.trim() });
      } else {
        const lines = draftNodes.split(/\r?\n/);
        const nodes = lines
          .map((line, index) => ({ line: index + 1, uri: line.trim() }))
          .filter((entry) => entry.uri.length > 0)
          .map((entry) => ({ uri: entry.uri }));
        if (nodes.length === 0) {
          setCreateError('请至少粘贴一行 vless:// 节点链接。');
          return;
        }
        await createSource({ kind: 'inline', name: draftName.trim(), nodes });
      }
      setCreateKind(null);
      setNotice('已创建来源。生成时会使用这份配置。');
      await load();
    } catch (err) {
      const detailed = createKind === 'inline' ? lineDiagnostics(err) : null;
      setCreateError(detailed ?? errorText(err));
    } finally {
      setBusy(false);
    }
  }

  async function refresh(source: Source) {
    await run(async () => {
      const resp = await refreshSource(source.id);
      setItems((prev) => (prev ?? []).map((s) => (s.id === source.id ? resp.data : s)));
      setNotice(
        resp.data.preview?.error
          ? `刷新失败：${resp.data.preview.error.message}（保留上一次预览）`
          : `已刷新，预览到 ${resp.data.preview?.nodes.length ?? 0} 个节点。`,
      );
    });
  }

  function openExclude(source: Source) {
    void run(async () => {
      const resp = await getSource(source.id);
      const names = resp.data.preview?.nodes.map((node) => node.name) ?? [];
      setExcluded(Object.fromEntries(names.map((name) => [name, source.excluded.includes(name)])));
      setExcludeFor(resp.data);
    });
  }

  async function saveExcluded() {
    if (!excludeFor) return;
    const names = Object.entries(excluded).filter(([, on]) => on).map(([name]) => name);
    await run(async () => {
      const resp = await updateSource(excludeFor.id, {
        expected_revision: excludeFor.revision,
        excluded: names,
      });
      setItems((prev) => (prev ?? []).map((s) => (s.id === excludeFor.id ? resp.data : s)));
      setExcludeFor(null);
      setNotice(`已排除 ${names.length} 个节点。`);
    });
  }

  function openRegions(source: Source) {
    setRegionSource(source);
    setDraftRegions(source.regions);
    setRegionError(null);
  }

  async function saveRegions() {
    if (!regionSource) return;
    setBusy(true);
    setRegionError(null);
    try {
      await updateSource(regionSource.id, {
        expected_revision: regionSource.revision,
        regions: draftRegions,
      });
      setRegionSource(null);
      setNotice('已保存地区筛选，下次生成时生效。');
      await load();
    } catch (err) {
      setRegionError(errorText(err));
    } finally {
      setBusy(false);
    }
  }

  async function toggle(source: Source, enabled: boolean) {
    await run(async () => {
      const resp = await updateSource(source.id, { expected_revision: source.revision, enabled });
      setItems((prev) => (prev ?? []).map((s) => (s.id === source.id ? resp.data : s)));
    });
  }

  async function remove(source: Source) {
    await run(async () => {
      await deleteSource(source.id, source.revision);
      setNotice(`已删除来源「${source.name}」。`);
      await load();
    });
  }

  if (!startup.ready) return <Status tone="pending">后端未就绪，来源页面等待连接。</Status>;
  if (failed) {
    return (
      <div>
        <Status tone="error">{bootError}</Status>
        <Button disabled={busy} onClick={reconnect}>重新连接</Button>
      </div>
    );
  }
  if (!booted || items === null) return <Status tone="pending">正在读取来源…</Status>;

  const columns: TableProps<Source>["columns"] = [
    {
      title: "名称",
      render: (_: unknown, s: Source) => (
        <Space direction="vertical" size={0}>
          <Typography.Text strong>{s.name}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {s.kind === "subscription" ? s.masked_url : `${s.node_count} 个内联节点`}
          </Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {s.regions.length ? `地区 ${s.regions.join('、')}` : '地区不限'}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: "类型",
      width: 110,
      render: (_: unknown, s: Source) => <Tag>{KIND_LABEL[s.kind]}</Tag>,
    },
    {
      title: "启用",
      width: 80,
      render: (_: unknown, s: Source) => (
        <Button
          size="small"
          type={s.enabled ? "primary" : "default"}
          data-pc-testid="source-toggle"
          data-source-id={s.id}
          disabled={busy}
          onClick={() => void toggle(s, !s.enabled)}
        >
          {s.enabled ? "启用中" : "已停用"}
        </Button>
      ),
    },
    {
      title: "节点数",
      width: 80,
      render: (_: unknown, s: Source) => s.node_count,
    },
    {
      title: "已排除",
      width: 80,
      render: (_: unknown, s: Source) => s.excluded.length,
    },
    {
      title: "最后刷新",
      width: 170,
      render: (_: unknown, s: Source) => (
        <Space direction="vertical" size={0}>
          <Typography.Text style={{ fontSize: 12 }}>
            {s.kind === "subscription" ? when(s.preview?.fetched_at ?? null) : "内联，无需刷新"}
          </Typography.Text>
          {s.preview?.error && (
            <Typography.Text type="danger" style={{ fontSize: 12 }}>
              {s.preview.error.code}: {s.preview.error.message}
            </Typography.Text>
          )}
        </Space>
      ),
    },
    {
      title: "操作",
      render: (_: unknown, s: Source) => (
        <Space wrap>
          <Button size="small" data-pc-testid="source-regions" data-source-id={s.id} disabled={busy} onClick={() => openRegions(s)}>
            地区筛选
          </Button>
          {s.kind === "subscription" && (
            <>
              <Button
                size="small"
                icon={<ReloadOutlined />}
                data-pc-testid="source-refresh"
                data-source-id={s.id}
                disabled={busy}
                onClick={() => void refresh(s)}
              >
                刷新预览
              </Button>
              <Button
                size="small"
                data-pc-testid="source-exclude"
                data-source-id={s.id}
                disabled={busy || s.node_count === 0}
                onClick={() => openExclude(s)}
              >
                排除节点
              </Button>
            </>
          )}
          <Popconfirm
            title="删除来源"
            description={`删除「${s.name}」？已生成的版本不受影响。`}
            okText="删除"
            okButtonProps={{ danger: true }}
            cancelText="取消"
            onConfirm={() => void remove(s)}
          >
            <Button
              size="small"
              danger
              data-pc-testid="source-delete"
              data-source-id={s.id}
              disabled={busy}
            >
              删除
            </Button>
          </Popconfirm>
        </Space>
      ),
    },
  ];

  return (
    <div data-pc-testid="sources-page">
      <PageHeader title="来源">机场订阅与自建 VPS 节点由配置有序引用，生成后下载并手动导入客户端。</PageHeader>

      {notice && <Status tone="ok">{notice}</Status>}
      {error && <div data-pc-testid="sources-error"><Status tone="error">{error}</Status></div>}

      <Card
        title="来源列表"
        extra={
          <Space>
            <Typography.Text type="secondary" style={{ fontSize: 12 }} data-pc-testid="sources-summary">
              {enabledSubscriptions} 个启用订阅 · {enabledInlineNodes} 个内联节点 · {excludedCount} 个已排除 · 修订 {revision}
            </Typography.Text>
            <Button data-pc-testid="sources-refresh" icon={<ReloadOutlined />} disabled={busy} onClick={() => void run(load)}>
              刷新
            </Button>
            <Button data-pc-testid="source-create-subscription" icon={<PlusOutlined />} type="primary" disabled={busy} onClick={() => openCreate("subscription")}>
              新建订阅
            </Button>
            <Button data-pc-testid="source-create-inline" icon={<PlusOutlined />} disabled={busy} onClick={() => openCreate("inline")}>
              新建内联
            </Button>
          </Space>
        }
      >
        {items.length === 0 ? (
          <div className="pc-empty">
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description="还没有来源 —— 新建机场订阅或粘贴 vless:// 节点后再生成。"
            />
          </div>
        ) : (
          <Table<Source>
            size="small"
            rowKey="id"
            pagination={false}
            onRow={(s) => ({ "data-pc-source-id": s.id } as React.HTMLAttributes<HTMLTableRowElement>)}
            columns={columns}
            dataSource={items}
          />
        )}
        <Typography.Paragraph type="secondary" style={{ margin: "12px 0 0", fontSize: 12 }}>
          订阅会写成 mihomo proxy-providers（path 为 ./providers/&lt;source_id&gt;.yaml，内核按 3600 秒刷新）；
          内联节点直接写入 proxies。明文订阅 URL 与节点凭据不会出现在列表、日志或错误里。
        </Typography.Paragraph>
      </Card>

      <Modal
        open={createKind !== null}
        title={createKind === "subscription" ? "新建机场订阅" : "新建内联节点"}
        footer={null}
        onCancel={() => setCreateKind(null)}
        destroyOnClose
      >
        <Space direction="vertical" size={12} style={{ width: "100%" }}>
          <div>
            <Typography.Text>名称</Typography.Text>
            <Input
              data-pc-testid="source-name-input"
              value={draftName}
              maxLength={80}
              placeholder={createKind === "subscription" ? "例如：机场 A" : "例如：自建东京"}
              onChange={(e) => setDraftName(e.target.value)}
            />
          </div>
          {createKind === "subscription" ? (
            <div>
              <Typography.Text>订阅 URL</Typography.Text>
              <Input
                data-pc-testid="source-url-input"
                value={draftUrl}
                placeholder="https://…"
                onChange={(e) => setDraftUrl(e.target.value)}
              />
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                仅接受 https://；创建后只回显 scheme 与 host。
              </Typography.Text>
            </div>
          ) : (
            <div>
              <Typography.Text>节点链接（每行一条 vless://）</Typography.Text>
              <Input.TextArea
                data-pc-testid="source-inline-input"
                value={draftNodes}
                rows={6}
                placeholder={"vless://…\nvless://…"}
                onChange={(e) => setDraftNodes(e.target.value)}
              />
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                逐行解析；解析失败会指出具体行号与字段。
              </Typography.Text>
            </div>
          )}
          {createError && (
            <div data-pc-testid="source-create-error">
              <Status tone="error">{createError}</Status>
            </div>
          )}
          <Space>
            <Button type="primary" data-pc-testid="source-submit" loading={busy} onClick={() => void submitCreate()}>
              创建
            </Button>
            <Button onClick={() => setCreateKind(null)}>取消</Button>
          </Space>
        </Space>
      </Modal>

      <Modal
        open={regionSource !== null}
        title={`地区筛选${regionSource ? ` — ${regionSource.name}` : ''}`}
        footer={[
          <Button key="cancel" disabled={busy} onClick={() => setRegionSource(null)}>取消</Button>,
          <Button key="save" type="primary" data-pc-testid="source-regions-save" loading={busy} onClick={() => void saveRegions()}>
            保存地区
          </Button>,
        ]}
        onCancel={() => setRegionSource(null)}
      >
        <Typography.Paragraph type="secondary">
          按节点名称匹配，可多选，全部取消即不限地区。启用筛选时，仅保留能识别为所选地区的节点。
        </Typography.Paragraph>
        <div data-pc-testid="source-region-options">
          <Checkbox.Group options={REGION_OPTIONS} value={draftRegions} onChange={setDraftRegions} />
        </div>
        {regionError && <Status tone="error">{regionError}</Status>}
      </Modal>

      <Modal
        open={excludeFor !== null}
        title={`排除节点${excludeFor ? ` — ${excludeFor.name}` : ""}`}
        footer={null}
        onCancel={() => setExcludeFor(null)}
        destroyOnClose
      >
        <Typography.Paragraph type="secondary" style={{ fontSize: 12 }}>
          勾选后，生成配置会通过 provider 的 exclude-filter 排除这些节点（全名匹配，不会误伤同前缀节点）。
        </Typography.Paragraph>
        <Space direction="vertical" style={{ width: "100%", maxHeight: 360, overflow: "auto" }}>
          {(excludeFor?.preview?.nodes ?? []).map((node) => (
            <Checkbox
              key={node.name}
              data-pc-testid="source-exclude-node"
              data-node-name={node.name}
              checked={!!excluded[node.name]}
              onChange={(e) => setExcluded((prev) => ({ ...prev, [node.name]: e.target.checked }))}
            >
              <Space size={6}>
                <Typography.Text>{node.name}</Typography.Text>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {node.type} · {node.masked_endpoint}
                </Typography.Text>
              </Space>
            </Checkbox>
          ))}
          {(excludeFor?.preview?.nodes.length ?? 0) === 0 && (
            <Typography.Text type="secondary">还没有预览节点，请先刷新预览。</Typography.Text>
          )}
        </Space>
        <Space style={{ marginTop: 12 }}>
          <Button type="primary" data-pc-testid="source-exclude-save" loading={busy} onClick={() => void saveExcluded()}>
            保存排除
          </Button>
          <Button onClick={() => setExcludeFor(null)}>取消</Button>
        </Space>
      </Modal>
    </div>
  );
}
