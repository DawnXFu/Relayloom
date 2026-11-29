import { useState } from 'react';
import { Alert, Button, Input, Select, Space, Table, Tabs, Tag } from 'antd';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ResourcesService } from '../../bindings/relayloom/internal/desktop';
import type { RuleNodeDraft, RuleNodeSummary } from '../../bindings/relayloom/internal/desktop/models';
import type { Ref, RuleAtom, RuleSet } from '../../bindings/relayloom/internal/domain/resources/models';
import { read, ServiceError } from '../../shared/api';
import { refKey, useRuleLibrary } from '../../shared/catalog';
import { PageHeader } from '../../shared/PageHeader';
import { DataState, DetailModal, Field, Reorder, ResourcePicker, ScopeTags, moved, useAction, useWorkbench } from '../../shared/workbench';
import type { PickOption } from '../../shared/workbench';

const kinds: Record<string, string> = { manual: '手工', file: '本地文件', remote: '远程', preset: '预置' };
const remoteFormats = [
  { value: 'mihomo_yaml', label: 'Mihomo YAML' }, { value: 'mihomo_text', label: 'Mihomo 文本' },
  { value: 'singbox_source', label: 'sing-box JSON' }, { value: 'singbox_binary', label: 'sing-box SRS' },
];
const matchKinds = [{ value: 'domain', label: '域名' }, { value: 'ip', label: 'IP' }, { value: 'mixed', label: '混合' }];
const atomKinds: Record<string, string> = { domain: 'DOMAIN', suffix: 'DOMAIN-SUFFIX', keyword: 'DOMAIN-KEYWORD', cidr: 'IP-CIDR' };

function parseAtoms(text: string): RuleAtom[] {
  const byLabel = Object.fromEntries(Object.entries(atomKinds).map(([kind, label]) => [label, kind]));
  return text.split(/\r?\n/).map((line) => line.trim()).filter((line) => line && !line.startsWith('#')).map((line) => {
    const [prefix, value, ...extra] = line.split(',').map((part) => part.trim());
    const kind = prefix === 'IP-CIDR6' ? 'cidr' : byLabel[prefix];
    if (!kind || !value || extra.length) throw new ServiceError({ code: 'INVALID_RULE_ATOM', message: '请使用「类型,值」，每行一条。', fieldIssues: [], diagnosticIds: [], retryable: true });
    return { kind, value };
  });
}

export function RulesPage({ owner }: { owner?: string }) {
  const [tab, setTab] = useState(owner ? 'sets' : 'nodes');
  const [search, setSearch] = useState('');
  const library = useRuleLibrary();
  const query = useQueryClient();
  const wb = useWorkbench();
  const action = useAction();
  const [editNode, setEditNode] = useState<RuleNodeSummary | 'new'>();
  const [editSet, setEditSet] = useState<RuleSet | 'new'>();
  const [copy, setCopy] = useState<{ kind: 'node' | 'set'; row: RuleNodeSummary | RuleSet }>();
  const contains = (name: string) => name.toLocaleLowerCase().includes(search.toLocaleLowerCase());
  const nodes = (library.data?.nodes ?? []).filter((row) => contains(row.name));
  const sets = (library.data?.sets ?? []).filter((row) => (row.owner ?? '') === (owner ?? '') && contains(row.name));
  function impact(row: RuleNodeSummary | RuleSet, publish: boolean) {
    action.run(async () => {
      const request = { id: row.id, expectedRevision: row.revision };
      const value = await read(publish ? ResourcesService.PreviewPublicizeRuleSet(request) : ResourcesService.PreviewDeleteRule(request));
      wb.drawer(publish ? '公共化规则集' : '删除规则资源', <div className="editor-grid">
        <strong>{row.name}</strong><p>受影响的直接引用</p><ScopeTags items={value.dependents ?? []} />
        <Button type="primary" danger={!publish} onClick={() => action.run(async () => {
          if (publish) await read(ResourcesService.PublicizeRuleSet({ token: value.token }));
          else await read(ResourcesService.DeleteRule({ token: value.token }));
          wb.closeDrawer();
        })}>{publish ? '确认公共化' : '确认删除'}</Button>
      </div>);
    });
  }
  const setTable = <Table size="small" rowKey="id" dataSource={sets} pagination={false} scroll={{ x: 600 }} columns={[
    { title: '名称', dataIndex: 'name', ellipsis: true },
    { title: '成员', render: (_, row) => row.members?.length ?? 0 },
    { title: '操作', render: (_, row) => <Space wrap>
      <Button size="small" type="link" onClick={() => setEditSet(row)}>编辑</Button>
      <Button size="small" type="link" onClick={() => setCopy({ kind: 'set', row })}>复制</Button>
      {owner && <Button size="small" type="link" onClick={() => impact(row, true)}>公共化</Button>}
      <Button size="small" type="link" danger onClick={() => impact(row, false)}>删除</Button>
    </Space> },
  ]} />;
  return <section className="page-grid">
    {owner ? <div className="section-toolbar"><strong>私有规则集</strong><Button onClick={() => setEditSet('new')}>新建私有规则集</Button></div>
      : <PageHeader title="规则资源" actions={<Button type="primary" onClick={() => tab === 'nodes' ? setEditNode('new') : setEditSet('new')}>{tab === 'nodes' ? '新建规则集节点' : '新建规则集'}</Button>} />}
    {!owner && <Input.Search className="search-box" aria-label="搜索规则" placeholder="搜索规则" value={search} onChange={(e) => setSearch(e.target.value)} />}
    {action.notice}
    <DataState error={library.error} loading={library.isPending}>
      {owner ? setTable : <Tabs activeKey={tab} onChange={setTab} animated={false} items={[
        { key: 'nodes', label: '规则集节点', children: <Table size="small" rowKey="id" dataSource={nodes} pagination={false} scroll={{ x: 620 }} columns={[
          { title: '名称', dataIndex: 'name', ellipsis: true },
          { title: '来源', render: (_, row) => kinds[row.sourceKind] ?? row.sourceKind },
          { title: '格式', render: (_, row) => row.format ?? '内联规则' },
          { title: '操作', render: (_, row) => <Space wrap>
            <Button size="small" type="link" onClick={() => setEditNode(row)}>编辑</Button>
            <Button size="small" type="link" onClick={() => setCopy({ kind: 'node', row })}>复制</Button>
            <Button size="small" type="link" danger onClick={() => impact(row, false)}>删除</Button>
          </Space> },
        ]} /> },
        { key: 'sets', label: '公共规则集', children: setTable },
      ]} />}
    </DataState>
    {editNode && <RuleNodeEditor existing={editNode === 'new' ? undefined : editNode} close={() => setEditNode(undefined)} />}
    {editSet && <RuleSetEditor existing={editSet === 'new' ? undefined : editSet} owner={owner} close={() => setEditSet(undefined)} />}
    {copy && <DetailModal title={copy.kind === 'node' ? '复制规则集节点' : '复制规则集'} initial={copy.row.name + ' 副本'} close={() => setCopy(undefined)}
      save={async (name) => {
        const input = { id: copy.row.id, expectedRevision: copy.row.revision, name, owner };
        if (copy.kind === 'node') await read(ResourcesService.CopyRuleNode(input));
        else await read(ResourcesService.CopyRuleSet(input));
        await query.invalidateQueries();
      }}>{(name, update) => <Field label="名称"><Input value={name} onChange={(e) => update(e.target.value)} /></Field>}</DetailModal>}
  </section>;
}

function RuleNodeEditor({ existing, close }: { existing?: RuleNodeSummary; close: () => void }) {
  const client = useQueryClient();
  const action = useAction();
  const detail = useQuery({ queryKey: ['rules', 'node', existing?.id], enabled: Boolean(existing),
    queryFn: () => read(ResourcesService.GetRuleNode({ id: existing!.id, expectedRevision: existing!.revision })) });
  if (existing && !detail.data) return <DetailModal key="loading" title="读取规则集节点" initial={null} close={close} save={async () => {}}>
    {() => <DataState loading={detail.isPending} error={detail.error}><span>正在读取</span></DataState>}
  </DetailModal>;
  const summary = detail.data?.summary;
  const initial = {
    name: summary?.name ?? '', sourceKind: summary?.sourceKind ?? 'manual',
    text: (detail.data?.atoms ?? []).map((item) => (item.kind === 'cidr' && item.value.includes(':') ? 'IP-CIDR6' : atomKinds[item.kind]) + ',' + item.value).join('\n'),
    url: '', format: summary?.format ?? 'mihomo_yaml', matchKind: summary?.matchKind ?? 'domain', handle: '',
  };
  return <DetailModal key="editing" title={existing ? '编辑规则集节点' : '新建规则集节点'} initial={initial} close={close} save={async (value) => {
    const draft: RuleNodeDraft = { id: existing?.id, expectedRevision: summary?.revision, name: value.name, sourceKind: value.sourceKind };
    if (value.sourceKind === 'preset') throw new ServiceError({ code: 'PRESET_LICENSE_REQUIRED', message: '暂无已完成许可审查的预置规则。', fieldIssues: [], diagnosticIds: [], retryable: false });
    if (value.sourceKind === 'remote' && (value.url || !existing || summary?.sourceKind !== 'remote' || summary.format !== value.format || summary.matchKind !== value.matchKind)) {
      draft.remote = { url: value.url, format: value.format, matchKind: value.matchKind };
    }
    if (value.sourceKind === 'file' && value.handle) draft.inputHandle = value.handle;
    if (value.sourceKind === 'manual' || (value.sourceKind === 'file' && !value.handle)) draft.atoms = parseAtoms(value.text);
    await read(ResourcesService.SaveRuleNode(draft));
    await client.invalidateQueries();
  }}>{(value, set) => <>
    <Field label="名称"><Input value={value.name} onChange={(e) => set({ ...value, name: e.target.value })} /></Field>
    <Field label="来源"><Select value={value.sourceKind} onChange={(sourceKind) => set({ ...value, sourceKind })}
      options={Object.entries(kinds).map(([kind, label]) => ({ value: kind, label }))} /></Field>
    {value.sourceKind === 'manual' && <Field label="规则内容"><Input.TextArea rows={8} value={value.text}
      placeholder={'DOMAIN,example.com\nDOMAIN-SUFFIX,example.org\nIP-CIDR,192.0.2.0/24'} onChange={(e) => set({ ...value, text: e.target.value })} /></Field>}
    {value.sourceKind === 'file' && <div>
      {action.notice}
      <Button loading={action.busy} onClick={() => action.run(async () => {
        const chosen = await read(ResourcesService.PickRuleFile()); if (chosen.handle) set({ ...value, handle: chosen.handle });
      })}>{value.handle ? '已选择文件，可重新选择' : '选择规则文件'}</Button>
      {!value.handle && value.text && <p className="muted">{value.text.split('\n').length} 条已保存规则</p>}
    </div>}
    {value.sourceKind === 'remote' && <>
      <Field label="规则地址"><Input value={value.url} placeholder={summary?.sourceKind === 'remote' ? '留空保留已保存地址' : 'https://…'} onChange={(e) => set({ ...value, url: e.target.value })} /></Field>
      <div className="field-columns">
        <Field label="格式"><Select options={remoteFormats} value={value.format} onChange={(format) => set({ ...value, format })} /></Field>
        <Field label="匹配范围"><Select options={matchKinds} value={value.matchKind} onChange={(matchKind) => set({ ...value, matchKind })} /></Field>
      </div>
    </>}
    {value.sourceKind === 'preset' && <Alert showIcon type="info" title="预置规则在许可审查后提供。" />}
  </>}</DetailModal>;
}

function RuleSetEditor({ existing, owner, close }: { existing?: RuleSet; owner?: string; close: () => void }) {
  const library = useRuleLibrary();
  const client = useQueryClient();
  const wb = useWorkbench();
  const options: PickOption<Ref>[] = [
    ...(library.data?.nodes ?? []).map((node) => ({ label: node.name, value: { kind: 'rule_node', id: node.id }, description: kinds[node.sourceKind] })),
    ...(library.data?.sets ?? []).filter((set) => set.id !== existing?.id && (!set.owner || set.owner === owner))
      .map((set) => ({ label: set.name, value: { kind: 'rule_set', id: set.id }, description: set.owner ? '本策略私有规则集' : '公共规则集' })),
  ].map((item) => ({ ...item, key: refKey(item.value) }));
  return <DetailModal title={existing ? '编辑规则集' : '新建规则集'} initial={{ name: existing?.name ?? '', members: existing?.members ?? [] }}
    close={close} save={async (value) => {
      await read(ResourcesService.SaveRuleSet({ ...value, id: existing?.id, owner: owner ?? existing?.owner, expectedRevision: existing?.revision }));
      await client.invalidateQueries();
    }}>{(value, update) => <>
    <Field label="名称"><Input value={value.name} onChange={(e) => update({ ...value, name: e.target.value })} /></Field>
    {value.members.map((ref, index) => {
      const item = options.find((option) => option.key === refKey(ref));
      return <div className="editor-row" key={refKey(ref)}>
        <span><Tag color={item ? undefined : 'warning'}>{item?.description ?? '引用缺失'}</Tag>{item?.label ?? ref.id}</span>
        <Reorder index={index} count={value.members.length} move={(to) => update({ ...value, members: moved(value.members, index, to) })}
          remove={() => update({ ...value, members: value.members.filter((_, i) => i !== index) })} />
      </div>;
    })}
    <div><Button onClick={() => wb.drawer('添加规则成员', <ResourcePicker options={options} selected={value.members.map(refKey)}
      onPick={(ref) => update({ ...value, members: [...value.members, ref] })} onClose={wb.closeDrawer} />)}>添加任一匹配成员</Button></div>
  </>}</DetailModal>;
}
