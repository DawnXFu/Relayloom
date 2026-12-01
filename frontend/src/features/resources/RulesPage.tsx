import { useState } from 'react';
import { Alert, Button, Input, Modal, Select, Space, Tabs } from 'antd';
import { CopyOutlined, DeleteOutlined, EditOutlined, ExclamationCircleFilled, ShareAltOutlined } from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ResourcesService } from '../../bindings/relayloom/internal/desktop';
import type { RuleNodeDraft, RuleNodeSummary } from '../../bindings/relayloom/internal/desktop/models';
import type { Ref, RuleAtom, RuleSet } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { EntityCard, IconAction, Pill } from '../../shared/CardList';
import {
  atomToRuleLine, parseRuleNodeJson, parseRuleSetJson, reorderItems, ruleAtomLabel,
  serializeRuleNodeJson, serializeRuleSetJson,
} from '../../shared/editorJson';
import { CandidatePane, SplitEditorModal, SortableCardList } from '../../shared/SplitEditor';
import type { PaneOption } from '../../shared/SplitEditor';
import { refKey, useResourceNames, useRuleLibrary } from '../../shared/catalog';
import { PageHeader } from '../../shared/PageHeader';
import { draftChanged, subjectStatus } from '../../shared/presentation';
import { formatRuleAtoms, presetRulePacks, restorePresetRuleSets } from '../../shared/presets';
import { ConfirmCardModal, DataState, DetailModal, Field, ScopeTags, useAction, useWorkbench } from '../../shared/workbench';
import type { ConfirmCard, PickOption } from '../../shared/workbench';
import { SubjectStatusPill, useDiagnostics } from '../diagnostics/Diagnostics';

const kinds: Record<string, string> = { manual: '手工', file: '本地文件', remote: '远程', preset: '预置' };
const remoteFormats = [
  { value: 'mihomo_yaml', label: 'Mihomo YAML' }, { value: 'mihomo_text', label: 'Mihomo 文本' },
  { value: 'singbox_source', label: 'sing-box JSON' }, { value: 'singbox_binary', label: 'sing-box SRS' },
];
const matchKinds = [{ value: 'domain', label: '域名' }, { value: 'ip', label: 'IP' }, { value: 'mixed', label: '混合' }];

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
  const [restoring, setRestoring] = useState(false);
  const [confirm, setConfirm] = useState<ConfirmCard>();
  const contains = (name: string) => name.toLocaleLowerCase().includes(search.toLocaleLowerCase());
  const nodes = (library.data?.nodes ?? []).filter((row) => contains(row.name));
  const sets = (library.data?.sets ?? []).filter((row) => (row.owner ?? '') === (owner ?? '') && contains(row.name));
  function runRestore(mode: 'missing' | 'reset') {
    action.run(async () => {
      const result = await restorePresetRuleSets(library.data, mode);
      setNotice([result.createdNodes && `新增 ${result.createdNodes} 个预置节点`,
        result.updatedNodes && `恢复 ${result.updatedNodes} 个内置规则`,
        result.createdSets && `新增 ${result.createdSets} 个公共规则集`].filter(Boolean).join('，') || '内置规则已是最新状态。');
      setRestoring(false);
    });
  }
  function impact(row: RuleNodeSummary | RuleSet, publish: boolean) {
    action.run(async () => {
      const request = { id: row.id, expectedRevision: row.revision };
      const value = await read(publish ? ResourcesService.PreviewPublicizeRuleSet(request) : ResourcesService.PreviewDeleteRule(request));
      setConfirm({
        title: publish ? '公共化规则集' : '删除规则资源',
        subject: row.name,
        description: publish
          ? '规则集将变为公共资源，可供所有配置引用。'
          : '删除后引用它的策略与配置需要重新选择规则。',
        detail: (value.dependents ?? []).length > 0
          ? <><strong>受影响的直接引用</strong><ScopeTags items={(value.dependents ?? []).map((id) => names.get(id) ?? id)} /></>
          : <span className="muted">没有策略或配置直接引用该规则资源。</span>,
        confirmText: publish ? '确认公共化' : '确认删除',
        tone: publish ? 'warning' : 'danger',
        onConfirm: async () => {
          if (publish) await read(ResourcesService.PublicizeRuleSet({ token: value.token }));
          else await read(ResourcesService.DeleteRule({ token: value.token }));
          await query.invalidateQueries();
        },
      });
    });
  }
  const nodeList = <DataState empty={!nodes.length} text={search ? '没有匹配的规则集节点' : '暂无规则集节点'}
    subtext="规则集节点承载一组可复用的匹配规则。"
    action={!search ? <Button type="primary" onClick={() => setEditNode('new')}>新建规则集节点</Button> : undefined}>
    <div className="card-list">
      {nodes.map((row) => <EntityCard key={row.id} title={row.name}
        status={<>
          <Pill tone="accent">{kinds[row.sourceKind] ?? row.sourceKind}</Pill>
          <Pill>{row.format ?? '内联规则'}</Pill>
        </>}
        actions={<>
          <IconAction title="编辑" icon={<EditOutlined />} onClick={() => setEditNode(row)} />
          <IconAction title="复制" icon={<CopyOutlined />} onClick={() => setCopy({ kind: 'node', row })} />
          <IconAction title="删除" danger icon={<DeleteOutlined />} onClick={() => impact(row, false)} />
        </>} />)}
    </div>
  </DataState>;
  const setList = <DataState empty={!sets.length} text={search ? '没有匹配的规则集' : owner ? '暂无私有规则集' : '暂无公共规则集'}
    subtext="规则集把多个规则集节点组合成一个匹配范围。"
    action={!search ? <Button type="primary" onClick={() => setEditSet('new')}>{owner ? '新建私有规则集' : '新建规则集'}</Button> : undefined}>
    <div className="card-list">
      {sets.map((row) => {
        const status = subjectStatus(row.id, diagnostics.data);
        return <EntityCard key={row.id} title={row.name} count={row.members?.length ?? 0}
          status={<SubjectStatusPill text={status.text} color={status.color} subjectId={row.id} name={row.name} />}
          meta={<span>{row.members?.length ?? 0} 个成员</span>}
          actions={<>
            <IconAction title="编辑" icon={<EditOutlined />} onClick={() => setEditSet(row)} />
            <IconAction title="复制" icon={<CopyOutlined />} onClick={() => setCopy({ kind: 'set', row })} />
            {owner && <IconAction title="公共化" icon={<ShareAltOutlined />} onClick={() => impact(row, true)} />}
            <IconAction title="删除" danger icon={<DeleteOutlined />} onClick={() => impact(row, false)} />
          </>} />;
      })}
    </div>
  </DataState>;
  return <section className="page-grid">
    {owner ? <div className="section-toolbar"><strong>私有规则集</strong><Button onClick={() => setEditSet('new')}>新建私有规则集</Button></div>
      : <PageHeader title="规则资源" actions={<Space wrap>
        <Button onClick={() => setRestoring(true)}>恢复默认规则集</Button>
        <Button type="primary" onClick={() => tab === 'nodes' ? setEditNode('new') : setEditSet('new')}>{tab === 'nodes' ? '新建规则集节点' : '新建规则集'}</Button>
      </Space>} />}
    {!owner && <Input.Search className="search-box" aria-label="搜索规则" placeholder="搜索规则" value={search} onChange={(e) => setSearch(e.target.value)} />}
    {action.notice}
    {notice && <Alert showIcon type="success" title={notice} closable onClose={() => setNotice('')} />}
    <DataState error={library.error} loading={library.isPending}>
      {owner ? setList : <Tabs activeKey={tab} onChange={setTab} animated={false} items={[
        { key: 'nodes', label: '规则集节点', children: nodeList },
        { key: 'sets', label: '公共规则集', children: setList },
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
    <ConfirmCardModal card={confirm} close={() => setConfirm(undefined)} />
    <Modal open={restoring} centered width={460} destroyOnHidden mask={{ closable: false }} keyboard={!action.busy}
      onCancel={() => { if (!action.busy) setRestoring(false); }}
      title={<span className="confirm-title"><ExclamationCircleFilled className="confirm-icon warning" />恢复默认规则集</span>}
      footer={<Space wrap>
        <Button disabled={action.busy} onClick={() => setRestoring(false)}>取消</Button>
        <Button loading={action.busy} onClick={() => runRestore('missing')}>仅补齐缺失</Button>
        <Button danger type="primary" loading={action.busy} onClick={() => runRestore('reset')}>全量重置</Button>
      </Space>}>
      <div className="confirm-card">
        <div className="confirm-desc">
          默认规则集包含局域网、国内直连、AI 服务、海外开发与广告追踪五组已审查规则，已修改的内置规则会保留原 ID 与引用关系。
        </div>
        <div className="confirm-detail">
          <div><strong>仅补齐缺失</strong></div>
          <div className="muted">只为被删除的内置节点与规则集补回默认内容，不改动你编辑过的规则。</div>
          <div><strong>全量重置</strong></div>
          <div className="muted">把五个内置规则节点恢复为默认内容，并补回缺失的规则集；自定义规则不受影响。</div>
        </div>
      </div>
    </Modal>
  </section>;
}

const visualKinds = [
  { value: 'domain', label: 'DOMAIN' }, { value: 'suffix', label: 'DOMAIN-SUFFIX' },
  { value: 'keyword', label: 'DOMAIN-KEYWORD' }, { value: 'cidr', label: 'IP-CIDR' },
  { value: 'cidr6', label: 'IP-CIDR6' },
];

type NodeDraftState = {
  name: string;
  sourceKind: string;
  atoms: RuleAtom[];
  url: string;
  format: string;
  matchKind: string;
  handle: string;
  presetId: string;
};

function RuleNodeEditor({ existing, close }: { existing?: RuleNodeSummary; close: () => void }) {
  const detail = useQuery({ queryKey: ['rules', 'node', existing?.id], enabled: Boolean(existing),
    queryFn: () => read(ResourcesService.GetRuleNode({ id: existing!.id, expectedRevision: existing!.revision })) });
  if (existing && !detail.data) return <DetailModal key="loading" title="读取规则集节点" initial={null} close={close} save={async () => {}}>
    {() => <DataState loading={detail.isPending} error={detail.error}><span>正在读取</span></DataState>}
  </DetailModal>;
  const summary = detail.data?.summary;
  return <RuleNodeEditorBody existing={existing} summary={summary} atoms={detail.data?.atoms ?? []} close={close} />;
}

function RuleNodeEditorBody({ existing, summary, atoms, close }: {
  existing?: RuleNodeSummary; summary?: RuleNodeSummary; atoms: RuleAtom[]; close: () => void;
}) {
  const client = useQueryClient();
  const action = useAction();
  const matchedPack = presetRulePacks.find((pack) => pack.name === summary?.name);
  const resetPack = matchedPack ?? (summary?.sourceKind === 'preset' ? presetRulePacks[0] : undefined);
  const initial: NodeDraftState = {
    name: summary?.name ?? '', sourceKind: summary?.sourceKind ?? 'manual', atoms,
    url: '', format: summary?.format ?? 'mihomo_yaml', matchKind: summary?.matchKind ?? 'domain',
    handle: '', presetId: matchedPack?.id ?? presetRulePacks[0].id,
  };
  const [draft, setDraft] = useState<NodeDraftState>(initial);
  const [kind, setKind] = useState('domain');
  const [valueText, setValueText] = useState('');
  const [highlight, setHighlight] = useState<number[]>([]);
  const editingAtoms = draft.sourceKind === 'manual' || (draft.sourceKind === 'file' && !draft.handle) ||
    (draft.sourceKind === 'preset' && Boolean(existing));

  function add(position: 'before' | 'after') {
    const values = valueText.split(/\r?\n/).map((line) => line.trim()).filter(Boolean);
    if (!values.length) return;
    const atomKind = kind === 'cidr6' ? 'cidr' : kind;
    const created: RuleAtom[] = values.map((value) => ({ kind: atomKind, value }));
    const index = draft.atoms.length;
    setDraft({ ...draft, atoms: position === 'before' ? [...created, ...draft.atoms] : [...draft.atoms, ...created] });
    setHighlight(created.map((_, offset) => position === 'before' ? offset : index + offset));
    setValueText('');
  }
  function changeSource(sourceKind: string) {
    if (sourceKind === 'preset') {
      const pack = presetRulePacks.find((item) => item.id === draft.presetId) ?? presetRulePacks[0];
      setDraft({ ...draft, sourceKind, presetId: pack.id, name: draft.name || pack.name, atoms: pack.atoms });
    } else {
      setDraft({ ...draft, sourceKind });
    }
  }
  const nameField = <Field label="名称"><Input value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} /></Field>;
  const sourceField = <Field label="来源"><Select value={draft.sourceKind}
    onChange={changeSource} options={Object.entries(kinds).map(([value, label]) => ({ value, label }))} /></Field>;

  return <SplitEditorModal<{ name: string; atoms: RuleAtom[] }>
    title={existing ? '编辑规则集节点' : '新建规则集节点'}
    dirty={draftChanged(initial, draft)}
    onClose={close}
    headerBar={<>{nameField}{sourceField}</>}
    onSave={async (override) => {
      const current = override
        ? { ...draft, name: override.name || draft.name, atoms: override.atoms }
        : draft;
      const nextAtoms = current.atoms;
      const nodeDraft: RuleNodeDraft = { id: existing?.id, expectedRevision: summary?.revision, name: current.name, sourceKind: current.sourceKind };
      if (current.sourceKind === 'remote') {
        if (current.url || !existing || summary?.sourceKind !== 'remote' || current.format !== summary?.format || current.matchKind !== summary?.matchKind) {
          nodeDraft.remote = { url: current.url, format: current.format, matchKind: current.matchKind };
        }
      } else if (current.sourceKind === 'file' && current.handle) {
        nodeDraft.inputHandle = current.handle;
      } else if (current.sourceKind === 'preset' && !existing) {
        const pack = presetRulePacks.find((item) => item.id === current.presetId);
        nodeDraft.atoms = pack ? pack.atoms : nextAtoms;
      } else {
        nodeDraft.atoms = nextAtoms;
      }
      await read(ResourcesService.SaveRuleNode(nodeDraft));
      await client.invalidateQueries();
    }}
    left={draft.sourceKind === 'remote'
      ? <div className="rule-form">
        <Field label="规则地址"><Input value={draft.url} placeholder={summary?.sourceKind === 'remote' ? '留空保留已保存地址' : 'https://…'}
          onChange={(e) => setDraft({ ...draft, url: e.target.value })} /></Field>
        <div className="field-columns">
          <Field label="格式"><Select options={remoteFormats} value={draft.format} onChange={(format) => setDraft({ ...draft, format })} /></Field>
          <Field label="匹配范围"><Select options={matchKinds} value={draft.matchKind} onChange={(matchKind) => setDraft({ ...draft, matchKind })} /></Field>
        </div>
        <p className="muted">远程规则在刷新时下载并解析，保存后可直接在规则集中引用。</p>
      </div>
      : draft.sourceKind === 'preset' && !existing
        ? <div className="rule-form">
          <Alert showIcon type="info" title="内置已审查规则（RFC / Relayloom 自维护）。新建时只能保存完整的预置规则包。" />
          <Field label="预置规则包"><Select value={draft.presetId} options={presetRulePacks.map((pack) => ({ value: pack.id, label: pack.name }))}
            onChange={(presetId) => {
              const pack = presetRulePacks.find((item) => item.id === presetId);
              setDraft({ ...draft, presetId, name: pack?.name ?? draft.name, atoms: pack?.atoms ?? draft.atoms });
            }} /></Field>
          <Field label="规则预览"><Input.TextArea rows={12} readOnly value={formatRuleAtoms(draft.atoms)} /></Field>
        </div>
        : draft.sourceKind === 'file' && draft.handle
          ? <div className="rule-form">
            {action.notice}
            <p>已选择新的规则文件，保存后将重新解析。</p>
            <Button onClick={() => action.run(async () => {
              const chosen = await read(ResourcesService.PickRuleFile()); if (chosen.handle) setDraft({ ...draft, handle: chosen.handle });
            })}>重新选择文件</Button>
          </div>
          : <div className="rule-form">
            <p className="muted">这里的规则只负责匹配范围；出口动作在分流策略与配置工作台中绑定。</p>
            <Field label="规则类型"><Select value={kind} options={visualKinds} onChange={setKind} /></Field>
            <Field label="规则内容"><Input.TextArea rows={3} value={valueText} placeholder={'example.com，支持粘贴多行'}
              onChange={(e) => setValueText(e.target.value)} /></Field>
            <Button type="primary" className="full-btn" onClick={() => add('before')}>↑ 添加前置规则</Button>
            <Button type="primary" className="full-btn" onClick={() => add('after')}>↓ 添加后置规则</Button>
            {draft.sourceKind === 'file' && <div>
              {action.notice}
              <Button loading={action.busy} onClick={() => action.run(async () => {
                const chosen = await read(ResourcesService.PickRuleFile()); if (chosen.handle) setDraft({ ...draft, handle: chosen.handle });
              })}>选择规则文件</Button>
              {draft.atoms.length > 0 && <p className="muted">当前有 {draft.atoms.length} 条已保存规则，可在右侧继续编辑。</p>}
            </div>}
            {resetPack && existing && <Button onClick={() => {
              setDraft({ ...draft, sourceKind: 'preset', atoms: resetPack.atoms });
              setHighlight([]);
            }}>重置为此预置默认值（{resetPack.name}）</Button>}
            {draft.sourceKind === 'preset' && existing && <p className="muted">修改内置规则后会自动转为普通手工规则，并保留原 ID、规则集与策略引用。</p>}
          </div>}
    right={<>
      <div className="section-toolbar"><strong>{draft.sourceKind === 'remote' ? '远程规则' : draft.sourceKind === 'preset' && !existing ? '预置规则预览' : '规则列表'}</strong>
        <span className="muted">{draft.atoms.length} 条</span></div>
      {editingAtoms
        ? <SortableCardList items={draft.atoms} keyOf={(_, index) => index}
          filterText={(atom) => atom.value} searchPlaceholder="过滤条件" emptyText="暂无规则条目，从左侧添加。"
          highlightKeys={highlight}
          onReorder={(from, to) => { setDraft({ ...draft, atoms: reorderItems(draft.atoms, from, to) }); setHighlight([]); }}
          onDelete={(_, index) => setDraft({ ...draft, atoms: draft.atoms.filter((__, i) => i !== index) })}
          renderCard={(atom) => <>
            <div className="sortable-card-line"><span className="sortable-card-title">{atom.value}</span></div>
            <div className="sortable-card-pills"><Pill tone="accent">{ruleAtomLabel(atom)}</Pill></div>
          </>} />
        : <div className="form-card">
          <p>{draft.sourceKind === 'remote' ? '远程规则由订阅刷新时下载。' : '预置规则包为完整只读规则。'}</p>
          <pre className="muted" style={{ margin: 0, whiteSpace: 'pre-wrap' }}>{draft.atoms.slice(0, 40).map(atomToRuleLine).join('\n') || '暂无预览'}</pre>
        </div>}
    </>}
    json={editingAtoms ? {
      serialize: () => serializeRuleNodeJson({ name: draft.name, atoms: draft.atoms }),
      parse: parseRuleNodeJson,
      apply: (value) => { setDraft({ ...draft, name: value.name || draft.name, atoms: value.atoms }); setHighlight([]); },
      hint: '结构：{ name, rules: ["DOMAIN-SUFFIX,example.com"] }；也接受纯 JSON 数组或直接粘贴规则行。',
    } : undefined}
  />;
}

function RuleSetEditor({ existing, owner, close }: { existing?: RuleSet; owner?: string; close: () => void }) {
  const library = useRuleLibrary();
  const client = useQueryClient();
  const options: PickOption<Ref>[] = [
    ...(library.data?.nodes ?? []).map((node) => ({ label: node.name, value: { kind: 'rule_node', id: node.id }, description: kinds[node.sourceKind] })),
    ...(library.data?.sets ?? []).filter((set) => set.id !== existing?.id && (!set.owner || set.owner === owner))
      .map((set) => ({ label: set.name, value: { kind: 'rule_set', id: set.id }, description: set.owner ? '本策略私有规则集' : '公共规则集' })),
  ].map((item) => ({ ...item, key: refKey(item.value) }));
  const initial = { name: existing?.name ?? '', members: existing?.members ?? [] };
  const [draft, setDraft] = useState(initial);
  const byKey = new Map(options.map((option) => [option.key, option]));
  const memberByKey = new Map(draft.members.map((ref) => [refKey(ref), ref]));
  const hint = options.map((option) => ({ kind: option.value.kind, id: option.value.id, label: option.label }));
  const selectedOptions: PaneOption[] = draft.members.map((ref) => {
    const option = byKey.get(refKey(ref));
    return option
      ? { key: option.key, label: option.label, description: option.description, kind: option.value.kind }
      : { key: refKey(ref), label: ref.id, kind: ref.kind, description: '引用缺失' };
  });
  const candidateOptions: PaneOption[] = options.map((option) => ({
    key: option.key, label: option.label, description: option.description, kind: option.value.kind,
  }));
  function add(option: PaneOption, position: 'prepend' | 'append') {
    const ref = memberByKey.get(option.key) ?? byKey.get(option.key)?.value;
    if (!ref) return;
    setDraft({ ...draft, members: position === 'prepend' ? [ref, ...draft.members] : [...draft.members, ref] });
  }
  return <SplitEditorModal<{ name: string; members: Ref[] }>
    title={existing ? '编辑规则集' : '新建规则集'}
    dirty={draftChanged(initial, draft)}
    error={library.error}
    onClose={close}
    onSave={async (override) => {
      const next = override ? { ...draft, name: override.name, members: override.members } : draft;
      await read(ResourcesService.SaveRuleSet({ ...next, id: existing?.id, owner: owner ?? existing?.owner, expectedRevision: existing?.revision }));
      await client.invalidateQueries();
    }}
    headerBar={<Field label="名称"><Input value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} /></Field>}
    left={<>
      <div className="section-toolbar"><strong>已有规则成员</strong><span className="muted">点击加入右侧</span></div>
      <CandidatePane options={candidateOptions} selectedKeys={draft.members.map(refKey)} onAdd={add}
        categories={[{ value: 'rule_node', label: '规则集节点' }, { value: 'rule_set', label: '子规则集' }]}
        searchPlaceholder="搜索规则集节点或子规则集" />
    </>}
    right={<>
      <div className="section-toolbar"><strong>已添加成员</strong><span className="muted">顺序决定匹配顺序</span></div>
      <SortableCardList items={selectedOptions} keyOf={(item) => item.key}
        filterText={(item) => item.label + ' ' + (item.description ?? '')}
        searchPlaceholder="过滤成员" emptyText="还没有成员，从左侧选择。"
        onReorder={(from, to) => setDraft({ ...draft, members: reorderItems(draft.members, from, to) })}
        onDelete={(_, index) => setDraft({ ...draft, members: draft.members.filter((__, i) => i !== index) })}
        renderCard={(item) => <>
          <div className="sortable-card-line"><span className="sortable-card-title">{item.label}</span></div>
          <div className="sortable-card-pills">
            <Pill tone={item.description === '引用缺失' ? 'danger' : 'muted'}>{item.kind === 'rule_set' ? '规则集' : item.kind === 'rule_node' ? '规则集节点' : item.kind}</Pill>
            {item.description && <Pill>{item.description}</Pill>}
          </div>
        </>} />
    </>}
    json={{
      serialize: () => serializeRuleSetJson({ name: draft.name, members: draft.members }, hint),
      parse: (text) => parseRuleSetJson(text, hint),
      apply: (value) => setDraft({ ...draft, name: value.name, members: value.members }),
      hint: '结构：{ name, members }；成员可写 { kind, id } 或 { kind, name }。',
    }}
  />;
}
