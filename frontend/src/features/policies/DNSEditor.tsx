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
import { t } from '../../shared/i18nCore';
import { draftChanged } from '../../shared/presentation';
import { Field } from '../../shared/workbench';
import { usePolicyRules } from './policyRules';

export function DNSEditor({ item, close }: { item?: DNSPolicy; close: () => void }) {
  const client = useQueryClient();
  const names = useResourceNames();
  const { ruleSets, ruleOptions, tombstones, missingLabel, withMissing } = usePolicyRules(true);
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
  const applicable = ruleOptions.some((option) => option.value === matchRuleSet);
  const resolverOptions = resolvers.map((row) => ({ value: row.id, label: row.name || row.address || t('pol.value.unnamedResolver') }));
  const resolverName = (id: string) => resolvers.find((row) => row.id === id)?.name || resolvers.find((row) => row.id === id)?.address || t('pol.value.missing');
  const requirementName = (id: string) => requirements.find((row) => row.id === id)?.name || t('pol.value.unnamedRequirement');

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
    if (!applicable || !matchResolver) return;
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
    title={item ? t('pol.dns.editTitle') : t('pol.dns.newTitle')}
    dirty={draftChanged(initial, draft)}
    onClose={close}
    headerBar={<>
      <Field label={t('pol.field.policyName')}><Input value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} /></Field>
      <Field label={t('pol.dns.defaultResolver')}>
        <Select allowClear placeholder={t('pol.dns.pickDefaultResolver')} value={draft.defaultResolverId || undefined} options={resolverOptions}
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
      <Segmented value={tab} options={[{ value: 'matches', label: t('pol.dns.tabMatches') }, { value: 'resolvers', label: t('pol.dns.tabResolvers') }]}
        onChange={(value) => setTab(value as 'matches' | 'resolvers')} />
      {tab === 'matches' ? <>
        <div className="section-toolbar">
          <strong>{editingMatch != null ? t('pol.dns.editingMatch', { index: editingMatch + 1 }) : t('pol.dns.addMatch')}</strong>
          {editingMatch != null && <Button size="small" onClick={() => setEditingMatch(null)}>{t('pol.action.add')}</Button>}
        </div>
        <Field label={t('pol.field.ruleSet')}><Select showSearch optionFilterProp="label" value={matchRuleSet || undefined}
          options={withMissing(matchRuleSet ? [matchRuleSet] : [])} onChange={(id) => changeMatch('ruleSetId', id)} /></Field>
        {matchRuleSet && !applicable && <div className="editor-row">
          <span className="muted">{names.has(matchRuleSet) ? t('diag.DNS_RULE_INAPPLICABLE.label') : missingLabel(matchRuleSet)}</span>
          {(() => {
            const same = ruleSets.find((set) => set.name === tombstones?.get(matchRuleSet)?.name);
            return same ? <Button size="small" onClick={() => changeMatch('ruleSetId', same.id)}>{t('pol.common.replaceSameName', { name: same.name })}</Button> : null;
          })()}
        </div>}
        <Field label={t('pol.dns.targetResolver')}><Select value={matchResolver || undefined} options={resolverOptions} onChange={(id) => changeMatch('resolverId', id)} /></Field>
        <Button type="primary" className="full-btn" disabled={!applicable || !matchResolver} onClick={() => addMatch('prepend')}>{t('pol.dns.addMatchPrepend')}</Button>
        <Button type="primary" className="full-btn" disabled={!applicable || !matchResolver} onClick={() => addMatch('append')}>{t('pol.dns.addMatchAppend')}</Button>
        <p className="muted">{t('pol.dns.matchesHint')}</p>
      </> : <>
        <div className="section-toolbar"><strong>{t('pol.dns.requirements')}</strong><Button size="small" onClick={addRequirement}>{t('pol.dns.addRequirement')}</Button></div>
        {!requirements.length && <p className="muted">{t('pol.dns.addRequirementFirst')}</p>}
        {requirements.map((row) => <div className="editor-row" key={row.id}>
          <Input aria-label={t('pol.dns.requirementName')} value={row.name} placeholder={t('pol.example.domesticDirect')} onChange={(e) => updateRequirement(row.id, e.target.value)} />
          <Button disabled={resolvers.some((resolver) => resolver.requirementId === row.id)} onClick={() => removeRequirement(row.id)}>{t('pol.action.delete')}</Button>
        </div>)}
        <div className="section-toolbar"><strong>{editingResolverRow ? t('pol.dns.editResolver') : t('pol.dns.resolvers')}</strong>
          <Button size="small" disabled={!requirements.length} onClick={addResolver}>{t('pol.dns.addResolver')}</Button></div>
        {editingResolverRow && editingResolver != null
          ? <div className="form-card">
            <div className="field-columns">
              <Field label={t('pol.field.name')}><Input value={editingResolverRow.name} onChange={(e) => patchResolver(editingResolver, { name: e.target.value })} /></Field>
              <Field label={t('pol.field.protocol')}><Select value={editingResolverRow.protocol} options={['udp', 'tcp', 'tls', 'https'].map((protocol) => ({ value: protocol, label: protocol.toUpperCase() }))}
                onChange={(protocol) => patchResolver(editingResolver, { protocol })} /></Field>
            </div>
            <Field label={t('pol.field.address')}><Input value={editingResolverRow.address} placeholder={editingResolverRow.protocol === 'https' ? 'dns.example/dns-query' : '127.0.0.1:53'}
              onChange={(e) => patchResolver(editingResolver, { address: e.target.value })} /></Field>
            <div className="field-columns">
              <Field label={t('pol.field.requirement')}><Select value={editingResolverRow.requirementId} options={requirements.map((entry) => ({ value: entry.id, label: entry.name || t('pol.value.unnamedRequirement') }))}
                onChange={(requirementId) => patchResolver(editingResolver, { requirementId })} /></Field>
              <Field label={t('pol.dns.bootstrap')}><Select allowClear placeholder={t('pol.dns.bootstrapPlaceholder')} value={editingResolverRow.bootstrapId}
                options={resolverOptions.filter((entry) => entry.value !== editingResolverRow.id)}
                onChange={(bootstrapId) => patchResolver(editingResolver, { bootstrapId })} /></Field>
            </div>
            <Button size="small" danger disabled={matches.some((match) => match.resolverId === editingResolverRow.id) || resolvers.some((other) => other.bootstrapId === editingResolverRow.id)}
              onClick={() => removeResolver(editingResolver)}>{t('pol.dns.deleteResolver')}</Button>
          </div>
          : <p className="muted">{t('pol.dns.resolversHint')}</p>}
      </>}
    </div>}
    right={tab === 'matches'
      ? <>
        <div className="section-toolbar"><strong>{t('pol.dns.orderedMatches')}</strong><span className="muted">{t('pol.dns.matchCount', { count: matches.length })}</span></div>
        <SortableCardList items={matches} keyOf={(_, index) => index}
          filterText={(row) => `${names.get(row.ruleSetId) ?? missingLabel(row.ruleSetId)} ${resolverName(row.resolverId)}`}
          searchPlaceholder={t('pol.dns.filterMatches')} emptyText={t('pol.dns.emptyMatches')}
          highlightKey={editingMatch}
          onReorder={(from, to) => { setDraft({ ...draft, matches: reorderItems(matches, from, to) }); setEditingMatch(null); }}
          onSelect={(row, index) => { setEditingMatch(index); setMatchRuleSet(row.ruleSetId); setMatchResolver(row.resolverId); }}
          onDelete={(_, index) => removeMatch(index)}
          renderCard={(row) => <>
            <div className="sortable-card-line"><span className="sortable-card-title">{names.get(row.ruleSetId) ?? missingLabel(row.ruleSetId)}</span></div>
            <div className="sortable-card-pills">
              {!names.has(row.ruleSetId) && <Pill tone="danger">{t('pol.common.missingReference')}</Pill>}
              <Pill tone="accent">→ {resolverName(row.resolverId)}</Pill>
            </div>
          </>} />
      </>
      : <>
        <div className="section-toolbar"><strong>{t('pol.dns.resolvers')}</strong><span className="muted">{t('pol.dns.resolverCount', { count: resolvers.length })}</span></div>
        <SortableCardList items={resolvers} keyOf={(row) => row.id}
          filterText={(row) => `${row.name} ${row.address} ${row.protocol}`}
          searchPlaceholder={t('pol.dns.filterResolvers')} emptyText={t('pol.dns.emptyResolvers')}
          highlightKey={editingResolver != null ? resolvers[editingResolver]?.id : null}
          onSelect={(_, index) => setEditingResolver(index)}
          extraActions={(row, index) => (matches.some((match) => match.resolverId === row.id) || resolvers.some((other) => other.bootstrapId === row.id))
            ? null
            : <IconAction title={t('pol.dns.deleteResolver')} danger icon={<DeleteOutlined />} onClick={() => removeResolver(index)} />}
          renderCard={(row) => <>
            <div className="sortable-card-line"><span className="sortable-card-title">{row.name || row.address || t('pol.value.unnamedResolver')}</span></div>
            <div className="sortable-card-line"><span className="muted">{row.address || t('pol.value.noAddress')}</span></div>
            <div className="sortable-card-pills">
              <Pill tone="accent">{row.protocol.toUpperCase()}</Pill>
              <Pill>{requirementName(row.requirementId)}</Pill>
              {row.bootstrapId && <Pill tone="muted">{t('pol.dns.bootstrapRef', { name: resolverName(row.bootstrapId) })}</Pill>}
              {draft.defaultResolverId === row.id && <Pill tone="success">{t('pol.dns.default')}</Pill>}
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
      hint: t('pol.dns.jsonHint'),
    }}
  />;
}
