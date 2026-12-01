import { useState } from 'react';
import { Alert, Button, Input, Segmented, Select, Space } from 'antd';
import { ApartmentOutlined, CopyOutlined, DeleteOutlined, EditOutlined } from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import { PoliciesService } from '../../bindings/relayloom/internal/desktop';
import type { Classification, DNSPolicy, DNSResolver, RoutingPolicy } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { EntityCard, IconAction, Pill } from '../../shared/CardList';
import {
  parseDNSJson, parseRoutingJson, reorderItems, serializeDNSJson, serializeRoutingJson,
} from '../../shared/editorJson';
import type { DNSPolicyShape, RoutingJson } from '../../shared/editorJson';
import { SplitEditorModal, SortableCardList } from '../../shared/SplitEditor';
import { useDNSPolicies, useResourceNames, useRoutingPolicies, useRuleLibrary } from '../../shared/catalog';
import { PageHeader } from '../../shared/PageHeader';
import { draftChanged, subjectStatus } from '../../shared/presentation';
import { ensurePresetRuleSets, routingTemplates } from '../../shared/presets';
import { ConfirmCardModal, DataState, DetailModal, Field, ScopeTags, useAction, useWorkbench } from '../../shared/workbench';
import type { ConfirmCard } from '../../shared/workbench';
import { SubjectStatusPill, useDiagnostics } from '../diagnostics/Diagnostics';
import { RulesPage } from '../resources/RulesPage';

export function RoutingPage() { return <PolicyPage kind="routing" />; }
export function DNSPage() { return <PolicyPage kind="dns" />; }

function PolicyPage({ kind }: { kind: 'routing' | 'dns' }) {
  const routes = useRoutingPolicies();
  const dns = useDNSPolicies();
  const diagnostics = useDiagnostics();
  const names = useResourceNames();
  const data = kind === 'routing' ? routes : dns;
  const title = kind === 'routing' ? '分流策略' : 'DNS 策略';
  const [edit, setEdit] = useState<RoutingPolicy | DNSPolicy | 'new'>();
  const [template, setTemplate] = useState(false);
  const [copy, setCopy] = useState<RoutingPolicy | DNSPolicy>();
  const [confirm, setConfirm] = useState<ConfirmCard>();
  const [search, setSearch] = useState('');
  const rows = (data.data ?? []).filter((item) => item.name.toLocaleLowerCase().includes(search.toLocaleLowerCase()));
  const client = useQueryClient();
  const wb = useWorkbench();
  const action = useAction();
  function remove(row: RoutingPolicy | DNSPolicy) {
    action.run(async () => {
      const request = { id: row.id, expectedRevision: row.revision };
      const impact = await read(kind === 'routing' ? PoliciesService.PreviewDeleteRouting(request) : PoliciesService.PreviewDeleteDNS(request));
      setConfirm({
        title: '删除' + title,
        subject: row.name,
        description: '删除后引用该策略的配置需要重新选择。',
        detail: (impact.dependents ?? []).length > 0
          ? <><strong>受影响的引用</strong><ScopeTags items={(impact.dependents ?? []).map((id) => names.get(id) ?? id)} /></>
          : <span className="muted">没有配置直接引用该策略。</span>,
        confirmText: '确认删除',
        onConfirm: async () => {
          if (kind === 'routing') await read(PoliciesService.DeleteRouting({ token: impact.token }));
          else await read(PoliciesService.DeleteDNS({ token: impact.token }));
          await client.invalidateQueries();
        },
      });
    });
  }
  const openPrivateRules = (row: RoutingPolicy | DNSPolicy) =>
    wb.drawer('私有规则集 · ' + row.name, <RulesPage owner={row.id} />);
  return <section className="page-grid">
    <PageHeader title={title} actions={<Space wrap>
      <Button onClick={() => setTemplate(true)}>使用预置模板</Button>
      <Button type="primary" onClick={() => setEdit('new')}>新建{title}</Button>
    </Space>} />
    <Input.Search className="search-box" aria-label={'搜索' + title} placeholder={'搜索' + title} value={search} onChange={(e) => setSearch(e.target.value)} />
    {action.notice}
    <DataState error={data.error} loading={data.isPending} empty={!rows.length}
      text={search ? '没有匹配的' + title : '暂无' + title}
      subtext={search ? '换个关键词试试。' : '创建策略后，在配置工作台中为各分类或解析器绑定出口。'}
      action={<Space wrap>
        <Button onClick={() => setTemplate(true)}>使用预置模板</Button>
        <Button type="primary" onClick={() => setEdit('new')}>新建{title}</Button>
      </Space>}>
      <div className="card-list">
        {rows.map((row) => {
          const status = subjectStatus(row.id, diagnostics.data);
          const actions = <>
            <IconAction title="编辑" icon={<EditOutlined />} onClick={() => setEdit(row)} />
            <IconAction title="私有规则集" icon={<ApartmentOutlined />} onClick={() => openPrivateRules(row)} />
            <IconAction title="复制" icon={<CopyOutlined />} onClick={() => setCopy(row)} />
            <IconAction title="删除" danger icon={<DeleteOutlined />} onClick={() => remove(row)} />
          </>;
          if ('classifications' in row) {
            const categories = (row.classifications ?? []).filter((item) => !item.isFinal && item.name);
            return <EntityCard key={row.id} title={row.name} count={row.classifications?.length ?? 0} countTitle="分类数量"
              status={<SubjectStatusPill text={status.text} color={status.color} subjectId={row.id} name={row.name} />}
              meta={categories.length
                ? <>{categories.slice(0, 4).map((item) => <Pill key={item.id || item.name}>{item.name}</Pill>)}{categories.length > 4 && <span>等 {categories.length} 个分类</span>}</>
                : <span>尚未配置分类</span>}
              actions={actions} />;
          }
          const resolvers = row.resolvers ?? [];
          const matches = row.matches ?? [];
          const requirements = row.requirements ?? [];
          const defaultResolver = resolvers.find((item) => item.id === row.defaultResolverId);
          return <EntityCard key={row.id} title={row.name}
            status={<>
              <SubjectStatusPill text={status.text} color={status.color} subjectId={row.id} name={row.name} />
              <Pill tone="accent">解析器 {resolvers.length}</Pill>
              <Pill>域名匹配 {matches.length}</Pill>
            </>}
            meta={<><span>默认解析器：{defaultResolver?.name || defaultResolver?.address || '未设置'}</span><span>·</span><span>{requirements.length} 个逻辑出口</span></>}
            actions={actions} />;
        })}
      </div>
    </DataState>
    {edit && (kind === 'routing'
      ? <RoutingEditor item={edit !== 'new' && 'classifications' in edit ? edit : undefined} close={() => setEdit(undefined)} />
      : <DNSEditor item={edit !== 'new' && 'resolvers' in edit ? edit : undefined} close={() => setEdit(undefined)} />)}
    {template && (kind === 'routing'
      ? <RoutingTemplateModal close={() => setTemplate(false)} />
      : <DNSTemplateModal close={() => setTemplate(false)} />)}
    {copy && <DetailModal title={'复制' + title} initial={copy.name + ' 副本'} close={() => setCopy(undefined)} save={async (name) => {
      const request = { id: copy.id, name, expectedRevision: copy.revision };
      if (kind === 'routing') await read(PoliciesService.CopyRouting(request));
      else await read(PoliciesService.CopyDNS(request));
      await client.invalidateQueries();
    }}>{(name, set) => <Field label="名称"><Input value={name} onChange={(e) => set(e.target.value)} /></Field>}</DetailModal>}
    <ConfirmCardModal card={confirm} close={() => setConfirm(undefined)} />
  </section>;
}

function useRuleOptions(owner?: string) {
  const library = useRuleLibrary();
  return (library.data?.sets ?? []).filter((set) => !set.owner || owner && set.owner === owner)
    .map((set) => ({ value: set.id, label: set.name + (set.owner ? '（私有）' : '') }));
}

function withMissing(values: string[], options: { value: string; label: string }[]) {
  return [...options, ...values.filter((id) => id && !options.some((item) => item.value === id)).map((id) => ({ value: id, label: '已缺失 · ' + id }))];
}

function ensureFinal(rows: Classification[]): Classification[] {
  const finals = rows.filter((row) => row.isFinal);
  const rest = rows.filter((row) => !row.isFinal);
  return finals.length ? [...rest, finals[0]] : [...rest, { id: '', name: '兜底', isFinal: true, ruleSetIds: [] }];
}

/** A classification plus a client-only stable key so live typing never remounts a card. */
type RoutingEntry = { key: string; row: Classification };

function withKeys(rows: Classification[]): RoutingEntry[] {
  return rows.map((row) => ({ key: row.id || crypto.randomUUID(), row }));
}

function RoutingEditor({ item, close }: { item?: RoutingPolicy; close: () => void }) {
  const options = useRuleOptions(item?.id);
  const library = useRuleLibrary();
  const names = useResourceNames();
  const client = useQueryClient();
  const initial = { name: item?.name ?? '', classifications: ensureFinal(item?.classifications ?? []) };
  const [draft, setDraft] = useState(() => ({ name: initial.name, rows: withKeys(initial.classifications) }));
  const [editing, setEditing] = useState<number | null>(null);
  const [addName, setAddName] = useState('');
  const [addRuleSets, setAddRuleSets] = useState<string[]>([]);
  const [highlight, setHighlight] = useState<string | null>(null);
  const finalIndex = draft.rows.length - 1;
  const finalEntry = draft.rows[finalIndex];
  const nonFinal = draft.rows.slice(0, finalIndex);
  const current = { name: draft.name, classifications: draft.rows.map((entry) => ({ ...entry.row, ruleSetIds: entry.row.ruleSetIds ?? [] })) };
  const ruleSets = (library.data?.sets ?? []).filter((set) => !set.owner || (item?.id && set.owner === item.id))
    .map((set) => ({ id: set.id, name: set.name }));

  function patchRow(index: number, patch: Partial<Classification>) {
    setDraft({ ...draft, rows: draft.rows.map((entry, i) => i === index ? { key: entry.key, row: { ...entry.row, ...patch } } : entry) });
  }
  function addClassification(position: 'prepend' | 'append') {
    if (!addName.trim()) return;
    const entry: RoutingEntry = { key: crypto.randomUUID(), row: { id: '', name: addName.trim(), isFinal: false, ruleSetIds: addRuleSets } };
    const next = position === 'prepend' ? [entry, ...nonFinal] : [...nonFinal, entry];
    setDraft({ ...draft, rows: [...next, finalEntry] });
    setHighlight(entry.key);
    setAddName('');
    setAddRuleSets([]);
    setEditing(null);
  }
  function reorder(from: number, to: number) {
    setDraft({ ...draft, rows: [...reorderItems(nonFinal, from, to), finalEntry] });
    setEditing(null);
  }
  function remove(index: number) {
    setDraft({ ...draft, rows: draft.rows.filter((_, i) => i !== index) });
    if (editing === index) setEditing(null);
    else if (editing != null && editing > index) setEditing(editing - 1);
  }
  const editingRow = editing != null ? draft.rows[editing]?.row : undefined;
  const bindRuleSets = (value: string[]) => {
    if (editing != null) patchRow(editing, { ruleSetIds: value });
    else setAddRuleSets(value);
  };

  return <SplitEditorModal<RoutingJson>
    title={item ? '编辑分流策略' : '新建分流策略'}
    dirty={draftChanged(initial, current)}
    onClose={close}
    headerBar={<Field label="策略名称"><Input value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} /></Field>}
    onSave={async (override) => {
      const value = override ?? current;
      const request = { id: item?.id, name: value.name, classifications: value.classifications, expectedRevision: item?.revision };
      await read(item ? PoliciesService.UpdateRouting(request) : PoliciesService.CreateRouting(request));
      await client.invalidateQueries();
    }}
    left={<div className="rule-form">
      <div className="section-toolbar">
        <strong>{editingRow ? `正在编辑：${editingRow.name || '未命名分类'}` : '新增分类'}</strong>
        {editingRow && <Button size="small" onClick={() => setEditing(null)}>新增分类</Button>}
      </div>
      {editingRow
        ? <>
          <Field label="分类名称"><Input value={editingRow.name} onChange={(e) => patchRow(editing!, { name: e.target.value })} /></Field>
          {!editingRow.isFinal
            ? <Field label="匹配任一规则集">
              <Select mode="multiple" showSearch optionFilterProp="label" value={editingRow.ruleSetIds ?? []}
                options={withMissing(editingRow.ruleSetIds ?? [], options)} onChange={(value) => patchRow(editing!, { ruleSetIds: value })} />
            </Field>
            : <p className="muted">末尾兜底分类无法删除或拖动，只能修改名称。</p>}
        </>
        : <>
          <Field label="分类名称"><Input value={addName} placeholder="例如：国内直连" onChange={(e) => setAddName(e.target.value)} /></Field>
          <Field label="匹配任一规则集">
            <Select mode="multiple" showSearch optionFilterProp="label" value={addRuleSets} options={options} onChange={bindRuleSets} />
          </Field>
          <Button type="primary" className="full-btn" disabled={!addName.trim()} onClick={() => addClassification('prepend')}>↑ 添加前置分类</Button>
          <Button type="primary" className="full-btn" disabled={!addName.trim()} onClick={() => addClassification('append')}>↓ 添加后置分类</Button>
          <p className="muted">新分类总是插入到末尾兜底之前。</p>
        </>}
    </div>}
    right={<>
      <div className="section-toolbar"><strong>有序分类</strong><span className="muted">{nonFinal.length} 个</span></div>
      <SortableCardList items={nonFinal} keyOf={(entry) => entry.key}
        filterText={(entry) => entry.row.name + ' ' + (entry.row.ruleSetIds ?? []).join(' ')}
        searchPlaceholder="过滤分类" emptyText="还没有分类，从左侧添加。"
        highlightKey={highlight}
        onReorder={reorder}
        onSelect={(_, index) => { setEditing(index); }}
        onDelete={(_, index) => remove(index)}
        renderCard={(entry, index) => {
          const row = entry.row;
          return <>
            <div className="sortable-card-line">
              <Pill tone="muted">{index + 1}</Pill>
              <span className="sortable-card-title">{row.name || '未命名分类'}</span>
            </div>
            <div className="sortable-card-pills">
              {(row.ruleSetIds ?? []).length
                ? (row.ruleSetIds ?? []).slice(0, 4).map((id) => <Pill key={id}>{names.get(id) ?? '已缺失 · ' + id}</Pill>)
                : <span className="muted">未选择规则集</span>}
            </div>
          </>;
        }} />
      <div className="sortable-footer">
        <div className={'sortable-card clickable' + (editing === finalIndex ? ' highlight' : '')} role="button" tabIndex={0}
          onClick={() => setEditing(finalIndex)}
          onKeyDown={(event) => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); setEditing(finalIndex); } }}>
          <div className="sortable-card-main">
            <div className="sortable-card-line"><Pill tone="accent">末尾兜底</Pill><span className="sortable-card-title">{finalEntry.row.name}</span></div>
            <span className="muted">所有未匹配流量走此分类，已锁定。</span>
          </div>
        </div>
      </div>
    </>}
    json={{
      serialize: () => serializeRoutingJson(current),
      parse: (text) => parseRoutingJson(text, {
        ruleSets, existing: (item?.classifications ?? []).map((row) => ({ ...row, ruleSetIds: row.ruleSetIds ?? [] })),
      }),
      apply: (value) => { setDraft({ name: value.name, rows: withKeys(value.classifications) }); setEditing(null); setHighlight(null); },
      hint: '结构：{ name, classifications: [{ id?, name, isFinal, ruleSetIds / ruleSets }] }；必须且只能有一个 isFinal: true。',
    }}
  />;
}

function DNSEditor({ item, close }: { item?: DNSPolicy; close: () => void }) {
  const client = useQueryClient();
  const library = useRuleLibrary();
  const names = useResourceNames();
  const ruleOptions = useRuleOptions(item?.id);
  const initial: DNSPolicy = item ?? { id: '', revision: '', name: '', resolvers: [], requirements: [], matches: [], defaultResolverId: '' };
  const [draft, setDraft] = useState<DNSPolicy>(() => ({
    ...initial,
    requirements: [...(initial.requirements ?? [])],
    resolvers: [...(initial.resolvers ?? [])],
    matches: [...(initial.matches ?? [])],
  }));
  const [tab, setTab] = useState<'matches' | 'resolvers'>('matches');
  const [editingMatch, setEditingMatch] = useState<number | null>(null);
  const [matchRuleSet, setMatchRuleSet] = useState('');
  const [matchResolver, setMatchResolver] = useState('');
  const [editingResolver, setEditingResolver] = useState<number | null>(null);
  const resolvers = draft.resolvers ?? [];
  const requirements = draft.requirements ?? [];
  const matches = draft.matches ?? [];
  const resolverOptions = resolvers.map((row) => ({ value: row.id, label: row.name || row.address || '未命名解析器' }));
  const ruleSets = (library.data?.sets ?? []).filter((set) => !set.owner || (item?.id && set.owner === item.id))
    .map((set) => ({ id: set.id, name: set.name }));
  const resolverName = (id: string) => resolvers.find((row) => row.id === id)?.name || resolvers.find((row) => row.id === id)?.address || '已缺失';
  const requirementName = (id: string) => requirements.find((row) => row.id === id)?.name || '未命名出口';

  function addRequirement() {
    setDraft({ ...draft, requirements: [...requirements, { id: 'draft-' + crypto.randomUUID(), name: '' }] });
  }
  function updateRequirement(id: string, name: string) {
    setDraft({ ...draft, requirements: requirements.map((row) => row.id === id ? { ...row, name } : row) });
  }
  function removeRequirement(id: string) {
    if (resolvers.some((row) => row.requirementId === id)) return;
    setDraft({ ...draft, requirements: requirements.filter((row) => row.id !== id) });
  }
  function addResolver() {
    if (!requirements.length) return;
    const row: DNSResolver = { id: 'draft-' + crypto.randomUUID(), name: '', protocol: 'udp', address: '', requirementId: requirements[0].id };
    const next = [...resolvers, row];
    setDraft({ ...draft, resolvers: next, defaultResolverId: draft.defaultResolverId || row.id });
    setEditingResolver(next.length - 1);
  }
  function patchResolver(index: number, patch: Partial<DNSResolver>) {
    setDraft({ ...draft, resolvers: resolvers.map((row, i) => i === index ? { ...row, ...patch } : row) });
  }
  function removeResolver(index: number) {
    const row = resolvers[index];
    if (!row) return;
    if (matches.some((match) => match.resolverId === row.id) || resolvers.some((other) => other.bootstrapId === row.id)) return;
    setDraft({
      ...draft, resolvers: resolvers.filter((_, i) => i !== index),
      defaultResolverId: draft.defaultResolverId === row.id ? '' : draft.defaultResolverId,
    });
    if (editingResolver === index) setEditingResolver(null);
    else if (editingResolver != null && editingResolver > index) setEditingResolver(editingResolver - 1);
  }
  function changeMatch(field: 'ruleSetId' | 'resolverId', value: string) {
    if (editingMatch != null) {
      setDraft({ ...draft, matches: matches.map((row, i) => i === editingMatch ? { ...row, [field]: value } : row) });
    }
    if (field === 'ruleSetId') setMatchRuleSet(value);
    else setMatchResolver(value);
  }
  function addMatch(position: 'prepend' | 'append') {
    if (!matchRuleSet || !matchResolver) return;
    const row = { ruleSetId: matchRuleSet, resolverId: matchResolver };
    setDraft({ ...draft, matches: position === 'prepend' ? [row, ...matches] : [...matches, row] });
  }
  function removeMatch(index: number) {
    setDraft({ ...draft, matches: matches.filter((_, i) => i !== index) });
    if (editingMatch === index) setEditingMatch(null);
    else if (editingMatch != null && editingMatch > index) setEditingMatch(editingMatch - 1);
  }
  const editingResolverRow = editingResolver != null ? resolvers[editingResolver] : undefined;

  return <SplitEditorModal<DNSPolicyShape>
    title={item ? '编辑 DNS 策略' : '新建 DNS 策略'}
    dirty={draftChanged(initial, draft)}
    onClose={close}
    headerBar={<>
      <Field label="策略名称"><Input value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} /></Field>
      <Field label="默认解析器">
        <Select allowClear placeholder="选择默认解析器" value={draft.defaultResolverId || undefined} options={resolverOptions}
          onChange={(id) => setDraft({ ...draft, defaultResolverId: id ?? '' })} />
      </Field>
    </>}
    onSave={async (override) => {
      const base = override ? { ...draft, ...override } : draft;
      const policy: DNSPolicy = { ...base, id: draft.id, revision: draft.revision };
      await read(item ? PoliciesService.UpdateDNS({ policy, expectedRevision: item.revision }) : PoliciesService.CreateDNS({ policy }));
      await client.invalidateQueries();
    }}
    left={<div className="rule-form">
      <Segmented value={tab} options={[{ value: 'matches', label: '域名匹配' }, { value: 'resolvers', label: '解析器与逻辑出口' }]}
        onChange={(value) => setTab(value as 'matches' | 'resolvers')} />
      {tab === 'matches' ? <>
        <div className="section-toolbar">
          <strong>{editingMatch != null ? `编辑匹配 ${editingMatch + 1}` : '添加域名匹配'}</strong>
          {editingMatch != null && <Button size="small" onClick={() => setEditingMatch(null)}>新增</Button>}
        </div>
        <Field label="规则集"><Select showSearch optionFilterProp="label" value={matchRuleSet || undefined}
          options={withMissing(matchRuleSet ? [matchRuleSet] : [], ruleOptions)} onChange={(id) => changeMatch('ruleSetId', id)} /></Field>
        <Field label="目标解析器"><Select value={matchResolver || undefined} options={resolverOptions} onChange={(id) => changeMatch('resolverId', id)} /></Field>
        <Button type="primary" className="full-btn" disabled={!matchRuleSet || !matchResolver} onClick={() => addMatch('prepend')}>↑ 添加前置匹配</Button>
        <Button type="primary" className="full-btn" disabled={!matchRuleSet || !matchResolver} onClick={() => addMatch('append')}>↓ 添加后置匹配</Button>
        <p className="muted">按顺序匹配；点右侧匹配卡片可在此实时编辑。</p>
      </> : <>
        <div className="section-toolbar"><strong>逻辑出口</strong><Button size="small" onClick={addRequirement}>添加逻辑出口</Button></div>
        {!requirements.length && <p className="muted">先添加逻辑出口，再配置解析器。</p>}
        {requirements.map((row) => <div className="editor-row" key={row.id}>
          <Input aria-label="逻辑出口名称" value={row.name} placeholder="例如：国内直连" onChange={(e) => updateRequirement(row.id, e.target.value)} />
          <Button disabled={resolvers.some((resolver) => resolver.requirementId === row.id)} onClick={() => removeRequirement(row.id)}>删除</Button>
        </div>)}
        <div className="section-toolbar"><strong>{editingResolverRow ? '编辑解析器' : '解析器'}</strong>
          <Button size="small" disabled={!requirements.length} onClick={addResolver}>添加解析器</Button></div>
        {editingResolverRow && editingResolver != null
          ? <div className="form-card">
            <div className="field-columns">
              <Field label="名称"><Input value={editingResolverRow.name} onChange={(e) => patchResolver(editingResolver, { name: e.target.value })} /></Field>
              <Field label="协议"><Select value={editingResolverRow.protocol} options={['udp', 'tcp', 'tls', 'https'].map((protocol) => ({ value: protocol, label: protocol.toUpperCase() }))}
                onChange={(protocol) => patchResolver(editingResolver, { protocol })} /></Field>
            </div>
            <Field label="地址"><Input value={editingResolverRow.address} placeholder={editingResolverRow.protocol === 'https' ? 'dns.example/dns-query' : '127.0.0.1:53'}
              onChange={(e) => patchResolver(editingResolver, { address: e.target.value })} /></Field>
            <div className="field-columns">
              <Field label="逻辑出口"><Select value={editingResolverRow.requirementId} options={requirements.map((entry) => ({ value: entry.id, label: entry.name || '未命名出口' }))}
                onChange={(requirementId) => patchResolver(editingResolver, { requirementId })} /></Field>
              <Field label="引导解析器"><Select allowClear placeholder="IP 地址可留空" value={editingResolverRow.bootstrapId}
                options={resolverOptions.filter((entry) => entry.value !== editingResolverRow.id)}
                onChange={(bootstrapId) => patchResolver(editingResolver, { bootstrapId })} /></Field>
            </div>
            <Button size="small" danger disabled={matches.some((match) => match.resolverId === editingResolverRow.id) || resolvers.some((other) => other.bootstrapId === editingResolverRow.id)}
              onClick={() => removeResolver(editingResolver)}>删除解析器</Button>
          </div>
          : <p className="muted">点击右侧解析器卡片可编辑；被匹配或引导引用的解析器不能删除。</p>}
      </>}
    </div>}
    right={tab === 'matches'
      ? <>
        <div className="section-toolbar"><strong>有序域名匹配</strong><span className="muted">{matches.length} 条</span></div>
        <SortableCardList items={matches} keyOf={(_, index) => index}
          filterText={(row) => `${names.get(row.ruleSetId) ?? row.ruleSetId} ${resolverName(row.resolverId)}`}
          searchPlaceholder="过滤匹配" emptyText="还没有域名匹配。"
          highlightKey={editingMatch}
          onReorder={(from, to) => { setDraft({ ...draft, matches: reorderItems(matches, from, to) }); setEditingMatch(null); }}
          onSelect={(row, index) => { setEditingMatch(index); setMatchRuleSet(row.ruleSetId); setMatchResolver(row.resolverId); }}
          onDelete={(_, index) => removeMatch(index)}
          renderCard={(row) => <>
            <div className="sortable-card-line"><span className="sortable-card-title">{names.get(row.ruleSetId) ?? '已缺失 · ' + row.ruleSetId}</span></div>
            <div className="sortable-card-pills"><Pill tone="accent">→ {resolverName(row.resolverId)}</Pill></div>
          </>} />
      </>
      : <>
        <div className="section-toolbar"><strong>解析器</strong><span className="muted">{resolvers.length} 个</span></div>
        <SortableCardList items={resolvers} keyOf={(row) => row.id}
          filterText={(row) => `${row.name} ${row.address} ${row.protocol}`}
          searchPlaceholder="过滤解析器" emptyText="还没有解析器。"
          highlightKey={editingResolver != null ? resolvers[editingResolver]?.id : null}
          onSelect={(_, index) => setEditingResolver(index)}
          extraActions={(row, index) => (matches.some((match) => match.resolverId === row.id) || resolvers.some((other) => other.bootstrapId === row.id))
            ? null
            : <IconAction title="删除解析器" danger icon={<DeleteOutlined />} onClick={() => removeResolver(index)} />}
          renderCard={(row) => <>
            <div className="sortable-card-line"><span className="sortable-card-title">{row.name || row.address || '未命名解析器'}</span></div>
            <div className="sortable-card-line"><span className="muted">{row.address || '未填写地址'}</span></div>
            <div className="sortable-card-pills">
              <Pill tone="accent">{row.protocol.toUpperCase()}</Pill>
              <Pill>{requirementName(row.requirementId)}</Pill>
              {row.bootstrapId && <Pill tone="muted">引导 {resolverName(row.bootstrapId)}</Pill>}
              {draft.defaultResolverId === row.id && <Pill tone="success">默认</Pill>}
            </div>
          </>} />
      </>}
    json={{
      serialize: () => serializeDNSJson({
        name: draft.name, defaultResolverId: draft.defaultResolverId,
        requirements, resolvers, matches,
      }),
      parse: (text) => parseDNSJson(text, { ruleSets }),
      apply: (value) => {
        setDraft({ ...draft, ...value });
        setEditingMatch(null);
        setEditingResolver(null);
      },
      hint: '结构：{ name, defaultResolverId, requirements, resolvers, matches }；协议限 udp / tcp / tls / https。',
    }}
  />;
}

function RoutingTemplateModal({ close }: { close: () => void }) {
  const client = useQueryClient();
  const library = useRuleLibrary();
  const initial = { templateId: routingTemplates[0].id, name: routingTemplates[0].name };
  return <DetailModal title="从预置模板创建分流策略" okText="创建策略" initial={initial} close={close} save={async (value) => {
    const template = routingTemplates.find((item) => item.id === value.templateId) ?? routingTemplates[0];
    const { setIds } = await ensurePresetRuleSets(library.data);
    const classifications: Classification[] = template.classifications.map((row) => ({
      id: '',
      name: row.name,
      isFinal: row.isFinal,
      ruleSetIds: row.packIds.map((id) => setIds.get(id)!).filter(Boolean),
    }));
    await read(PoliciesService.CreateRouting({ name: value.name, classifications }));
    await client.invalidateQueries();
  }}>{(value, set) => {
    const selected = routingTemplates.find((item) => item.id === value.templateId) ?? routingTemplates[0];
    return <>
      <Alert showIcon type="info" title="自动导入缺失的内置规则集，并生成独立的分流策略；创建后可在配置工作台为各分类绑定出口。" />
      <Field label="预置模板"><Select value={value.templateId} options={routingTemplates.map((item) => ({ value: item.id, label: item.name }))}
        onChange={(templateId) => {
          const next = routingTemplates.find((item) => item.id === templateId);
          set({ templateId, name: next?.name ?? value.name });
        }} /></Field>
      <p className="muted">{selected.description}</p>
      <Field label="策略名称"><Input value={value.name} onChange={(e) => set({ ...value, name: e.target.value })} /></Field>
    </>;
  }}</DetailModal>;
}

function DNSTemplateModal({ close }: { close: () => void }) {
  const client = useQueryClient();
  const library = useRuleLibrary();
  return <DetailModal title="从预置模板创建 DNS 策略" okText="创建策略" initial="标准国内外分流 DNS" close={close} save={async (name) => {
    const { setIds } = await ensurePresetRuleSets(library.data);
    const overseasSet = setIds.get('overseas_dev');
    const aiSet = setIds.get('ai_services');
    const matches = [overseasSet, aiSet].filter((id): id is string => Boolean(id)).map((ruleSetId) => ({ ruleSetId, resolverId: 'res-overseas' }));
    await read(PoliciesService.CreateDNS({
      policy: {
        id: '',
        revision: '',
        name,
        requirements: [
          { id: 'req-direct', name: '国内直连' },
          { id: 'req-proxy', name: '代理出口' },
        ],
        resolvers: [
          { id: 'res-cn', name: '阿里 DNS (UDP)', protocol: 'udp', address: '223.5.5.5:53', requirementId: 'req-direct' },
          { id: 'res-overseas', name: 'Cloudflare DoH', protocol: 'https', address: '1.1.1.1/dns-query', requirementId: 'req-proxy' },
        ],
        defaultResolverId: 'res-cn',
        matches,
      },
    }));
    await client.invalidateQueries();
  }}>{(name, set) => <>
    <Alert showIcon type="info" title="海外与 AI 服务域名使用 Cloudflare DoH（1.1.1.1/dns-query，建议绑定代理出口），其余默认与节点引导使用阿里 DNS（223.5.5.5:53，建议绑定 DIRECT），兼容 sing-box 与 Mihomo 且无引导循环。" />
    <Field label="策略名称"><Input value={name} onChange={(e) => set(e.target.value)} /></Field>
  </>}</DetailModal>;
}
