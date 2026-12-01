import { useState } from 'react';
import { Button, Input, Select } from 'antd';
import { useQueryClient } from '@tanstack/react-query';
import { PoliciesService } from '../../bindings/relayloom/internal/desktop';
import type { Classification, RoutingPolicy } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { Pill } from '../../shared/CardList';
import { parseRoutingJson, reorderItems, serializeRoutingJson } from '../../shared/editorJson';
import type { RoutingJson } from '../../shared/editorJson';
import { SplitEditorModal, SortableCardList } from '../../shared/SplitEditor';
import { useResourceNames } from '../../shared/catalog';
import { draftChanged } from '../../shared/presentation';
import { Field } from '../../shared/workbench';
import { usePolicyRules, withMissing } from './policyRules';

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

export function RoutingEditor({ item, close }: { item?: RoutingPolicy; close: () => void }) {
  const { ruleSets, ruleOptions: options } = usePolicyRules(item?.id);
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
