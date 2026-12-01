import { useEffect, useState } from 'react';
import { Alert, Button, Input } from 'antd';
import { EditOutlined } from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { SourceService } from '../../bindings/relayloom/internal/desktop';
import type { DefinitionSummary, ManualImportIssue, ManualImportResult, SourceSummary } from '../../bindings/relayloom/internal/desktop/models';
import { read } from '../../shared/api';
import { parseManualUrisJson, reorderItems, serializeManualUrisJson } from '../../shared/editorJson';
import { SortableCardList, SplitEditorModal } from '../../shared/SplitEditor';
import { IconAction, Pill } from '../../shared/CardList';
import { DetailModal, Field } from '../../shared/workbench';
import type { ConfirmCard } from '../../shared/workbench';
import { ConfirmCardModal } from '../../shared/workbench';
import { previewNodeRemoval } from './sourceImpact';

export function ManualEditor({ existing, sourceId, close }: {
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
export function SourceEditor({ source, close }: { source: SourceSummary; close: () => void }) {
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
      const { card, needsConfirmation } = await previewNodeRemoval(definition, source.id, async () => {
        setConfirm(undefined);
        await list.refetch();
        await client.invalidateQueries({ queryKey: ['sources'] });
      });
      if (needsConfirmation) {
        setConfirm(card);
        return;
      }
      await card.onConfirm();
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
