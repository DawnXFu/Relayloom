import { useState } from 'react';
import { Input } from 'antd';
import { useQueryClient } from '@tanstack/react-query';
import { ResourcesService } from '../../bindings/relayloom/internal/desktop';
import type { Ref, RuleSet } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { Pill } from '../../shared/CardList';
import { parseRuleSetJson, reorderItems, serializeRuleSetJson } from '../../shared/editorJson';
import { CandidatePane, SplitEditorModal, SortableCardList } from '../../shared/SplitEditor';
import type { PaneOption } from '../../shared/SplitEditor';
import { refKey, useRuleLibrary } from '../../shared/catalog';
import { draftChanged } from '../../shared/presentation';
import { Field } from '../../shared/workbench';
import type { PickOption } from '../../shared/workbench';
import { ruleSourceKinds } from './ruleLabels';

export function RuleSetEditor({ existing, owner, close }: { existing?: RuleSet; owner?: string; close: () => void }) {
  const library = useRuleLibrary();
  const client = useQueryClient();
  const options: PickOption<Ref>[] = [
    ...(library.data?.nodes ?? []).map((node) => ({ label: node.name, value: { kind: 'rule_node', id: node.id }, description: ruleSourceKinds[node.sourceKind] })),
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
