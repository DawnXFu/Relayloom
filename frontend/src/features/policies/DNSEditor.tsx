import { useState } from 'react';
import { Button, Input, Segmented, Select } from 'antd';
import { DeleteOutlined } from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import { PoliciesService } from '../../bindings/relayloom/internal/desktop';
import type { DNSPolicy, DNSResolver } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { IconAction, Pill } from '../../shared/CardList';
import { parseDNSJson, reorderItems, serializeDNSJson } from '../../shared/editorJson';
import type { DNSPolicyShape } from '../../shared/editorJson';
import { SplitEditorModal, SortableCardList } from '../../shared/SplitEditor';
import { useResourceNames } from '../../shared/catalog';
import { draftChanged } from '../../shared/presentation';
import { Field } from '../../shared/workbench';
import { usePolicyRules, withMissing } from './policyRules';

export function DNSEditor({ item, close }: { item?: DNSPolicy; close: () => void }) {
  const client = useQueryClient();
  const names = useResourceNames();
  const { ruleSets, ruleOptions } = usePolicyRules(item?.id);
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
