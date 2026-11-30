import { useState } from 'react';
import type { ReactNode } from 'react';
import { Alert, Button, Input, Segmented, Select, Space, Table, Tabs, Tag } from 'antd';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ResourcesService } from '../../bindings/relayloom/internal/desktop';
import type { RuleNodeDraft, RuleNodeSummary } from '../../bindings/relayloom/internal/desktop/models';
import type { Ref, RuleAtom, RuleSet } from '../../bindings/relayloom/internal/domain/resources/models';
import { read, ServiceError } from '../../shared/api';
import { refKey, useResourceNames, useRuleLibrary } from '../../shared/catalog';
import { PageHeader } from '../../shared/PageHeader';
import { subjectStatus } from '../../shared/presentation';
import { formatRuleAtoms, presetRulePacks, restorePresetRuleSets } from '../../shared/presets';
import { DataState, DetailModal, Field, Reorder, ResourcePicker, ScopeTags, moved, useAction, useWorkbench } from '../../shared/workbench';
import type { PickOption } from '../../shared/workbench';
import { useDiagnostics } from '../diagnostics/Diagnostics';

const kinds: Record<string, string> = { manual: '手工', file: '本地文件', remote: '远程', preset: '预置' };
const remoteFormats = [
  { value: 'mihomo_yaml', label: 'Mihomo YAML' }, { value: 'mihomo_text', label: 'Mihomo 文本' },
  { value: 'singbox_source', label: 'sing-box JSON' }, { value: 'singbox_binary', label: 'sing-box SRS' },
];
const matchKinds = [{ value: 'domain', label: '域名' }, { value: 'ip', label: 'IP' }, { value: 'mixed', label: '混合' }];
const atomKinds: Record<string, string> = { domain: 'DOMAIN', suffix: 'DOMAIN-SUFFIX', keyword: 'DOMAIN-KEYWORD', cidr: 'IP-CIDR' };

function parseAtoms(text: string): RuleAtom[] {
  const byLabel = Object.fromEntries(Object.entries(atomKinds).map(([kind, label]) => [label, kind]));
  return text.split(/\r?\n/).map((line, index) => ({ line: line.trim(), index })).filter(({ line }) => line && !line.startsWith('#')).map(({ line, index }) => {
    const [prefix, value, ...extra] = line.split(',').map((part) => part.trim());
    const kind = prefix === 'IP-CIDR6' ? 'cidr' : byLabel[prefix];
    if (!kind || !value || extra.length) throw new ServiceError({
      code: 'INVALID_RULE_ATOM', message: `第 ${index + 1} 行：请使用「类型,值」，每行一条。`,
      fieldIssues: [], diagnosticIds: [], retryable: true,
    });
    return { kind, value };
  });
}

export function RulesPage({ owner }: { owner?: string }) {
  const [tab, setTab] = useState(owner ? 'sets' : 'nodes');
  const [search, setSearch] = useState('');
  const [notice, setNotice] = useState('');
  const library = useRuleLibrary();
  const diagnostics = useDiagnostics();
  const names = useResourceNames();
  const query = useQueryClient();
  const wb = useWorkbench();
  const action = useAction();
  const [editNode, setEditNode] = useState<RuleNodeSummary | 'new'>();
  const [editSet, setEditSet] = useState<RuleSet | 'new'>();
  const [copy, setCopy] = useState<{ kind: 'node' | 'set'; row: RuleNodeSummary | RuleSet }>();
  const contains = (name: string) => name.toLocaleLowerCase().includes(search.toLocaleLowerCase());
  const nodes = (library.data?.nodes ?? []).filter((row) => contains(row.name));
  const sets = (library.data?.sets ?? []).filter((row) => (row.owner ?? '') === (owner ?? '') && contains(row.name));
  function restore() {
    const run = (mode: 'missing' | 'reset') => action.run(async () => {
      const result = await restorePresetRuleSets(library.data, mode);
      setNotice([result.createdNodes && `新增 ${result.createdNodes} 个预置节点`,
        result.updatedNodes && `恢复 ${result.updatedNodes} 个内置规则`,
        result.createdSets && `新增 ${result.createdSets} 个公共规则集`].filter(Boolean).join('，') || '内置规则已是最新状态。');
      wb.closeDrawer();
    });
    wb.drawer('恢复默认规则集', <div className="editor-grid">
      <p>默认规则集包含局域网、国内直连、AI 服务、海外开发与广告追踪五组已审查规则。已修改的内置规则会保留原 ID 与引用关系。</p>
      <strong>仅补齐缺失</strong>
      <p className="muted">只为被删除的内置节点与规则集补回默认内容，不改动你编辑过的规则。</p>
      <Button loading={action.busy} onClick={() => run('missing')}>仅补齐缺失</Button>
      <strong>全量重置</strong>
      <p className="muted">把五个内置规则节点恢复为默认内容，并补回缺失的规则集。自定义规则不受影响。</p>
      <Button danger loading={action.busy} onClick={() => run('reset')}>全量重置内置规则</Button>
    </div>);
  }
  function impact(row: RuleNodeSummary | RuleSet, publish: boolean) {
    action.run(async () => {
      const request = { id: row.id, expectedRevision: row.revision };
      const value = await read(publish ? ResourcesService.PreviewPublicizeRuleSet(request) : ResourcesService.PreviewDeleteRule(request));
      wb.drawer(publish ? '公共化规则集' : '删除规则资源', <div className="editor-grid">
        <strong>{row.name}</strong><p>受影响的直接引用</p><ScopeTags items={(value.dependents ?? []).map((id) => names.get(id) ?? id)} />
        <Button type="primary" danger={!publish} onClick={() => action.run(async () => {
          if (publish) await read(ResourcesService.PublicizeRuleSet({ token: value.token }));
          else await read(ResourcesService.DeleteRule({ token: value.token }));
          wb.closeDrawer();
        })}>{publish ? '确认公共化' : '确认删除'}</Button>
      </div>);
    });
  }
  const setTable = <Table size="small" rowKey="id" dataSource={sets} pagination={false} columns={[
    { title: '名称', dataIndex: 'name', ellipsis: true },
    { title: '成员', width: 80, render: (_, row) => row.members?.length ?? 0 },
    { title: '状态', width: 110, render: (_, row) => {
      const status = subjectStatus(row.id, diagnostics.data);
      return <Tag color={status.color}>{status.text}</Tag>;
    } },
    { title: '操作', width: 230, render: (_, row) => <Space size={4} className="table-actions">
      <Button size="small" type="link" onClick={() => setEditSet(row)}>编辑</Button>
      <Button size="small" type="link" onClick={() => setCopy({ kind: 'set', row })}>复制</Button>
      {owner && <Button size="small" type="link" onClick={() => impact(row, true)}>公共化</Button>}
      <Button size="small" type="link" danger onClick={() => impact(row, false)}>删除</Button>
    </Space> },
  ]} />;
  return <section className="page-grid">
    {owner ? <div className="section-toolbar"><strong>私有规则集</strong><Button onClick={() => setEditSet('new')}>新建私有规则集</Button></div>
      : <PageHeader title="规则资源" actions={<Space wrap>
        <Button onClick={restore}>恢复默认规则集</Button>
        <Button type="primary" onClick={() => tab === 'nodes' ? setEditNode('new') : setEditSet('new')}>{tab === 'nodes' ? '新建规则集节点' : '新建规则集'}</Button>
      </Space>} />}
    {!owner && <Input.Search className="search-box" aria-label="搜索规则" placeholder="搜索规则" value={search} onChange={(e) => setSearch(e.target.value)} />}
    {action.notice}
    {notice && <Alert showIcon type="success" title={notice} closable onClose={() => setNotice('')} />}
    <DataState error={library.error} loading={library.isPending}>
      {owner ? setTable : <Tabs activeKey={tab} onChange={setTab} animated={false} items={[
        { key: 'nodes', label: '规则集节点', children: <Table size="small" rowKey="id" dataSource={nodes} pagination={false} columns={[
          { title: '名称', dataIndex: 'name', ellipsis: true },
          { title: '来源', width: 100, render: (_, row) => kinds[row.sourceKind] ?? row.sourceKind },
          { title: '格式', width: 120, render: (_, row) => row.format ?? '内联规则' },
          { title: '操作', width: 190, render: (_, row) => <Space size={4} className="table-actions">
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

const visualKinds = [
  { value: 'domain', label: 'DOMAIN' }, { value: 'suffix', label: 'DOMAIN-SUFFIX' },
  { value: 'keyword', label: 'DOMAIN-KEYWORD' }, { value: 'cidr', label: 'IP-CIDR' },
  { value: 'cidr6', label: 'IP-CIDR6' },
];

function atomLabel(atom: RuleAtom) {
  return atom.kind === 'cidr' && atom.value.includes(':') ? 'IP-CIDR6' : atomKinds[atom.kind] ?? atom.kind;
}

function VisualRuleEditor({ atoms, onChange, extra }: {
  atoms: RuleAtom[]; onChange: (atoms: RuleAtom[]) => void; extra?: ReactNode;
}) {
  const [kind, setKind] = useState('domain');
  const [value, setValue] = useState('');
  const [search, setSearch] = useState('');
  function add(to: 'before' | 'after') {
    const trimmed = value.trim();
    if (!trimmed) return;
    const atom: RuleAtom = { kind: kind === 'cidr6' ? 'cidr' : kind as RuleAtom['kind'], value: trimmed };
    onChange(to === 'before' ? [atom, ...atoms] : [...atoms, atom]);
    setValue('');
  }
  function move(index: number, to: number) {
    if (to < 0 || to >= atoms.length) return;
    onChange(moved(atoms, index, to));
  }
  const shown = atoms.map((atom, index) => ({ atom, index }))
    .filter(({ atom }) => !search || atom.value.toLocaleLowerCase().includes(search.toLocaleLowerCase()));
  return <div className="rule-visual-editor">
    <p className="muted">这里的规则只负责匹配范围；出口动作在分流策略与配置工作台中绑定。</p>
    <div className="rule-add-row">
      <Select value={kind} options={visualKinds} onChange={setKind} className="rule-kind" />
      <Input value={value} placeholder="输入域名、后缀、关键字或 CIDR" onChange={(e) => setValue(e.target.value)}
        onPressEnter={() => add('after')} />
      <Button onClick={() => add('before')}>添加前置规则</Button>
      <Button type="primary" onClick={() => add('after')}>添加后置规则</Button>
    </div>
    {extra}
    <div className="rule-list-head">
      <Input.Search aria-label="搜索规则条目" placeholder="搜索规则值" value={search} onChange={(e) => setSearch(e.target.value)} />
      <span className="muted">共 {atoms.length} 条{search && `，匹配 ${shown.length} 条`}</span>
    </div>
    <div className="rule-card-list">
      {!shown.length && <p className="muted">暂无规则条目。</p>}
      {shown.map(({ atom, index }) => <div className="rule-card" key={index}>
        <div><strong>{atom.value}</strong><Tag>{atomLabel(atom)}</Tag></div>
        <Space size={4} className="table-actions">
          <Button size="small" aria-label="上移" disabled={index === 0} onClick={() => move(index, index - 1)}>↑</Button>
          <Button size="small" aria-label="下移" disabled={index === atoms.length - 1} onClick={() => move(index, index + 1)}>↓</Button>
          <Button size="small" danger onClick={() => onChange(atoms.filter((_, i) => i !== index))}>删除</Button>
        </Space>
      </div>)}
    </div>
  </div>;
}

function RuleNodeEditor({ existing, close }: { existing?: RuleNodeSummary; close: () => void }) {
  const client = useQueryClient();
  const action = useAction();
  const [parseError, setParseError] = useState<string>();
  const detail = useQuery({ queryKey: ['rules', 'node', existing?.id], enabled: Boolean(existing),
    queryFn: () => read(ResourcesService.GetRuleNode({ id: existing!.id, expectedRevision: existing!.revision })) });
  if (existing && !detail.data) return <DetailModal key="loading" title="读取规则集节点" initial={null} close={close} save={async () => {}}>
    {() => <DataState loading={detail.isPending} error={detail.error}><span>正在读取</span></DataState>}
  </DetailModal>;
  const summary = detail.data?.summary;
  const atoms = detail.data?.atoms ?? [];
  const matchedPack = presetRulePacks.find((pack) => pack.name === summary?.name);
  const resetPack = matchedPack ?? (summary?.sourceKind === 'preset' ? presetRulePacks[0] : undefined);
  const initial = {
    name: summary?.name ?? '', sourceKind: summary?.sourceKind ?? 'manual',
    atoms,
    text: formatRuleAtoms(atoms),
    url: '', format: summary?.format ?? 'mihomo_yaml', matchKind: summary?.matchKind ?? 'domain', handle: '',
    presetId: matchedPack?.id ?? presetRulePacks[0].id,
    mode: 'visual' as 'visual' | 'text',
  };
  return <DetailModal key="editing" title={existing ? '编辑规则集节点' : '新建规则集节点'} initial={initial} close={close} save={async (value) => {
    const atoms = value.mode === 'text' ? parseAtoms(value.text) : value.atoms;
    const draft: RuleNodeDraft = { id: existing?.id, expectedRevision: summary?.revision, name: value.name, sourceKind: value.sourceKind };
    if (value.sourceKind === 'remote') {
      if (value.url || !existing || summary?.sourceKind !== 'remote' || summary.format !== value.format || summary.matchKind !== value.matchKind) {
        draft.remote = { url: value.url, format: value.format, matchKind: value.matchKind };
      }
    } else if (value.sourceKind === 'file' && value.handle) {
      draft.inputHandle = value.handle;
    } else if (value.sourceKind === 'preset' && !existing) {
      const pack = presetRulePacks.find((item) => item.id === value.presetId);
      draft.atoms = pack ? pack.atoms : atoms;
    } else {
      draft.atoms = atoms;
    }
    await read(ResourcesService.SaveRuleNode(draft));
    await client.invalidateQueries();
  }}>{(value, set) => <>
    <Field label="名称"><Input value={value.name} onChange={(e) => set({ ...value, name: e.target.value })} /></Field>
    <Field label="来源"><Select value={value.sourceKind} onChange={(sourceKind) => {
      if (sourceKind === 'preset') {
        const pack = presetRulePacks.find((item) => item.id === value.presetId) ?? presetRulePacks[0];
        set({ ...value, sourceKind, presetId: pack.id, name: value.name || pack.name, atoms: pack.atoms, text: formatRuleAtoms(pack.atoms) });
      } else {
        set({ ...value, sourceKind });
      }
    }} options={Object.entries(kinds).map(([kind, label]) => ({ value: kind, label }))} /></Field>
    {parseError && <Alert showIcon type="error" title={parseError} closable onClose={() => setParseError(undefined)} />}
    {value.sourceKind === 'file' && <div>
      {action.notice}
      <Button loading={action.busy} onClick={() => action.run(async () => {
        const chosen = await read(ResourcesService.PickRuleFile()); if (chosen.handle) set({ ...value, handle: chosen.handle });
      })}>{value.handle ? '已选择文件，可重新选择' : '选择规则文件'}</Button>
      {!value.handle && value.atoms.length > 0 && <p className="muted">当前有 {value.atoms.length} 条已保存规则，可在下方继续编辑。</p>}
    </div>}
    {value.sourceKind === 'remote' && <>
      <Field label="规则地址"><Input value={value.url} placeholder={summary?.sourceKind === 'remote' ? '留空保留已保存地址' : 'https://…'} onChange={(e) => set({ ...value, url: e.target.value })} /></Field>
      <div className="field-columns">
        <Field label="格式"><Select options={remoteFormats} value={value.format} onChange={(format) => set({ ...value, format })} /></Field>
        <Field label="匹配范围"><Select options={matchKinds} value={value.matchKind} onChange={(matchKind) => set({ ...value, matchKind })} /></Field>
      </div>
    </>}
    {value.sourceKind === 'preset' && !existing && <>
      <Alert showIcon type="info" title="内置已审查规则（RFC / Relayloom 自维护）。新建时只能保存完整的预置规则包。" />
      <Field label="预置规则包"><Select value={value.presetId} options={presetRulePacks.map((pack) => ({ value: pack.id, label: pack.name }))}
        onChange={(presetId) => {
          const pack = presetRulePacks.find((item) => item.id === presetId);
          set({ ...value, presetId, name: pack?.name ?? value.name, atoms: pack?.atoms ?? value.atoms, text: pack ? formatRuleAtoms(pack.atoms) : value.text });
        }} /></Field>
      <Field label="规则预览"><Input.TextArea rows={8} readOnly value={formatRuleAtoms(value.atoms)} /></Field>
    </>}
    {(value.sourceKind === 'manual' || (value.sourceKind === 'file' && !value.handle) || (value.sourceKind === 'preset' && Boolean(existing))) && <>
      <Segmented value={value.mode} options={[{ value: 'visual', label: '可视化编辑' }, { value: 'text', label: '高级' }]}
        onChange={(next) => {
          const mode = next as 'visual' | 'text';
          if (mode === 'visual' && value.mode === 'text') {
            try {
              const parsed = parseAtoms(value.text);
              setParseError(undefined);
              set({ ...value, mode, atoms: parsed, text: formatRuleAtoms(parsed) });
            } catch (error) {
              setParseError(error instanceof ServiceError ? error.problem?.message ?? error.message : String(error));
            }
            return;
          }
          set({ ...value, mode, text: value.mode === 'visual' ? formatRuleAtoms(value.atoms) : value.text });
        }} />
      {value.mode === 'visual' ? <VisualRuleEditor atoms={value.atoms} onChange={(next) => set({ ...value, atoms: next, text: formatRuleAtoms(next) })}
        extra={resetPack && existing && <Button onClick={() => set({ ...value, sourceKind: 'preset', atoms: resetPack.atoms, text: formatRuleAtoms(resetPack.atoms) })}>
          重置为此预置默认值（{resetPack.name}）</Button>} />
        : <Field label="规则内容"><Input.TextArea rows={12} value={value.text} spellCheck={false}
          placeholder={'DOMAIN,example.com\nDOMAIN-SUFFIX,example.org\nIP-CIDR,192.0.2.0/24'}
          onChange={(e) => set({ ...value, text: e.target.value })} /></Field>}
      {value.sourceKind === 'preset' && existing && <p className="muted">修改内置规则后会自动转为普通手工规则，并保留原 ID、规则集与策略引用。</p>}
    </>}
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
