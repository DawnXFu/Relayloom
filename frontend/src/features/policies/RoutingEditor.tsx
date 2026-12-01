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
import { t } from '../../shared/i18nCore';
import { draftChanged } from '../../shared/presentation';
import { Field } from '../../shared/workbench';
import { usePolicyRules } from './policyRules';

function ensureFinal(rows: Classification[]): Classification[] {
  const finals = rows.filter((row) => row.isFinal);
  const rest = rows.filter((row) => !row.isFinal);
  return finals.length ? [...rest, finals[0]] : [...rest, { id: '', name: t('pol.routing.defaultFinalName'), isFinal: true, ruleSetIds: [] }];
}

/** A classification plus a client-only stable key so live typing never remounts a card. */
type RoutingEntry = { key: string; row: Classification };

function withKeys(rows: Classification[]): RoutingEntry[] {
  return rows.map((row) => ({ key: row.id || crypto.randomUUID(), row }));
}

export function RoutingEditor({ item, close }: { item?: RoutingPolicy; close: () => void }) {
  const { ruleSets, ruleOptions: options, tombstones, missingLabel, withMissing } = usePolicyRules();
  const names = useResourceNames();
  const client = useQueryClient();
  // Captured once: the default final name follows the locale at mount, so a
  // later language switch must not make an untouched draft look dirty.
  const [initial] = useState(() => ({ name: item?.name ?? '', classifications: ensureFinal(item?.classifications ?? []) }));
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
  const replaceRuleSet = (missing: string, next: string) => {
    if (editing == null) return;
    patchRow(editing, { ruleSetIds: (editingRow?.ruleSetIds ?? []).map((id) => id === missing ? next : id) });
  };
  const missingIds = (editingRow?.ruleSetIds ?? []).filter((id) => !names.has(id));
  const replacements = ruleSets.filter((set) => !(editingRow?.ruleSetIds ?? []).includes(set.id));

  return <SplitEditorModal<RoutingJson>
    title={item ? t('pol.routing.editTitle') : t('pol.routing.newTitle')}
    dirty={draftChanged(initial, current)}
    onClose={close}
    headerBar={<Field label={t('pol.field.policyName')}><Input value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} /></Field>}
    onSave={async (override) => {
      const value = override ?? current;
      const request = { id: item?.id, name: value.name, classifications: value.classifications, expectedRevision: item?.revision };
      await read(item ? PoliciesService.UpdateRouting(request) : PoliciesService.CreateRouting(request));
      await client.invalidateQueries();
    }}
    left={<div className="rule-form">
      <div className="section-toolbar">
        <strong>{editingRow ? t('pol.routing.editingNamed', { name: editingRow.name || t('pol.value.unnamedClassification') }) : t('pol.routing.addClassification')}</strong>
        {editingRow && <Button size="small" onClick={() => setEditing(null)}>{t('pol.routing.addClassification')}</Button>}
      </div>
      {editingRow
        ? <>
          <Field label={t('pol.field.classificationName')}><Input value={editingRow.name} onChange={(e) => patchRow(editing!, { name: e.target.value })} /></Field>
          {!editingRow.isFinal
            ? <>
              <Field label={t('pol.routing.matchAnyRuleSet')}>
                <Select mode="multiple" showSearch optionFilterProp="label" value={editingRow.ruleSetIds ?? []}
                  options={withMissing(editingRow.ruleSetIds ?? [])} onChange={(value) => patchRow(editing!, { ruleSetIds: value })} />
              </Field>
              {missingIds.length > 0 && <div className="form-card">
                <strong>{t('pol.routing.missingRuleSets')}</strong>
                {missingIds.map((id) => {
                  const same = replacements.find((set) => set.name === tombstones?.get(id)?.name);
                  return <div className="editor-row" key={id}>
                    <span className="muted">{missingLabel(id)}</span>
                    {same && <Button size="small" onClick={() => replaceRuleSet(id, same.id)}>{t('pol.common.replaceSameName', { name: same.name })}</Button>}
                    <Select size="small" placeholder={t('pol.routing.replaceWith')} value={undefined} style={{ minWidth: 160 }}
                      options={replacements.map((set) => ({ value: set.id, label: set.name }))}
                      onChange={(next: string) => replaceRuleSet(id, next)} />
                  </div>;
                })}
              </div>}
            </>
            : <p className="muted">{t('pol.routing.finalHint')}</p>}
        </>
        : <>
          <Field label={t('pol.field.classificationName')}><Input value={addName} placeholder={t('pol.example.domesticDirect')} onChange={(e) => setAddName(e.target.value)} /></Field>
          <Field label={t('pol.routing.matchAnyRuleSet')}>
            <Select mode="multiple" showSearch optionFilterProp="label" value={addRuleSets} options={options} onChange={bindRuleSets} />
          </Field>
          <Button type="primary" className="full-btn" disabled={!addName.trim()} onClick={() => addClassification('prepend')}>{t('pol.routing.addPrepend')}</Button>
          <Button type="primary" className="full-btn" disabled={!addName.trim()} onClick={() => addClassification('append')}>{t('pol.routing.addAppend')}</Button>
          <p className="muted">{t('pol.routing.newBeforeFinalHint')}</p>
        </>}
    </div>}
    right={<>
      <div className="section-toolbar"><strong>{t('pol.routing.orderedClassifications')}</strong><span className="muted">{t('pol.routing.classificationCount', { count: nonFinal.length })}</span></div>
      <SortableCardList items={nonFinal} keyOf={(entry) => entry.key}
        filterText={(entry) => entry.row.name + ' ' + (entry.row.ruleSetIds ?? []).map((id) => names.get(id) ?? missingLabel(id)).join(' ')}
        searchPlaceholder={t('pol.routing.filterClassifications')} emptyText={t('pol.routing.emptyClassifications')}
        highlightKey={highlight}
        onReorder={reorder}
        onSelect={(_, index) => { setEditing(index); }}
        onDelete={(_, index) => remove(index)}
        renderCard={(entry, index) => {
          const row = entry.row;
          return <>
            <div className="sortable-card-line">
              <Pill tone="muted">{index + 1}</Pill>
              <span className="sortable-card-title">{row.name || t('pol.value.unnamedClassification')}</span>
            </div>
            <div className="sortable-card-pills">
              {(row.ruleSetIds ?? []).length
                ? (row.ruleSetIds ?? []).slice(0, 4).map((id) => <Pill key={id} tone={names.has(id) ? undefined : 'danger'}>{names.get(id) ?? missingLabel(id)}</Pill>)
                : <span className="muted">{t('pol.routing.noRuleSetsSelected')}</span>}
            </div>
          </>;
        }} />
      <div className="sortable-footer">
        <div className={'sortable-card clickable' + (editing === finalIndex ? ' highlight' : '')} role="button" tabIndex={0}
          onClick={() => setEditing(finalIndex)}
          onKeyDown={(event) => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); setEditing(finalIndex); } }}>
          <div className="sortable-card-main">
            <div className="sortable-card-line"><Pill tone="accent">{t('pol.routing.finalBadge')}</Pill><span className="sortable-card-title">{finalEntry.row.name}</span></div>
            <span className="muted">{t('pol.routing.finalDescription')}</span>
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
      hint: t('pol.routing.jsonHint'),
    }}
  />;
}
