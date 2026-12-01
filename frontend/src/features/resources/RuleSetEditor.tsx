import { useState } from 'react';
import { Alert, AutoComplete, Button, Checkbox, Input, Select } from 'antd';
import { useQueryClient } from '@tanstack/react-query';
import { ResourcesService } from '../../bindings/relayloom/internal/desktop';
import type { RuleSetDraft } from '../../bindings/relayloom/internal/desktop/models';
import type { RuleAtom, RuleSet } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { Pill } from '../../shared/CardList';
import { atomToRuleLine, parseRuleSetJson, reorderItems, ruleAtomLabel, serializeRuleSetJson } from '../../shared/editorJson';
import { geoCodeSuggestions, geoKindOptions, geoRuleLabel, geoURLIssue, validGeoCode } from '../../shared/geo';
import { t } from '../../shared/i18nCore';
import { SplitEditorModal, SortableCardList } from '../../shared/SplitEditor';
import { draftChanged } from '../../shared/presentation';
import { Field, useAction } from '../../shared/workbench';
import { ruleSourceKindOptions } from './ruleLabels';

/** Option lists are built per render so their labels follow the locale. */
function mihomoFormats() {
  return [
    { value: 'mihomo_yaml', label: t('res.rule.format.mihomoYaml') },
    { value: 'mihomo_text', label: t('res.rule.format.mihomoText') },
    { value: 'mihomo_mrs', label: t('res.rule.format.mihomoMrs') },
  ];
}
function singboxFormats() {
  return [
    { value: 'singbox_source', label: t('res.rule.format.singboxSource') },
    { value: 'singbox_binary', label: t('res.rule.format.singboxBinary') },
  ];
}
function matchKinds() {
  return [
    { value: 'domain', label: t('res.rule.matchKind.domain') },
    { value: 'ip', label: t('res.rule.matchKind.ip') },
    { value: 'mixed', label: t('res.rule.matchKind.mixed') },
  ];
}

const visualKinds = [
  { value: 'domain', label: 'DOMAIN' }, { value: 'suffix', label: 'DOMAIN-SUFFIX' },
  { value: 'keyword', label: 'DOMAIN-KEYWORD' }, { value: 'cidr', label: 'IP-CIDR' },
  { value: 'cidr6', label: 'IP-CIDR6' },
];

type RemoteDraft = { url: string; format: string; matchKind: string };
type SetDraftState = {
  name: string;
  sourceKind: string;
  atoms: RuleAtom[];
  remote: RemoteDraft;
  dual: boolean;
  sharedFallback: boolean;
  mihomo: RemoteDraft & { enabled: boolean };
  singbox: RemoteDraft & { enabled: boolean };
  geoKind: string;
  geoCode: string;
  geoSingboxUrl: string;
  handle: string;
};

const defaultRemote: RemoteDraft = { url: '', format: 'mihomo_yaml', matchKind: 'domain' };
const defaultMihomo: RemoteDraft = { url: '', format: 'mihomo_yaml', matchKind: 'domain' };
const defaultSingbox: RemoteDraft = { url: '', format: 'singbox_binary', matchKind: 'domain' };

function matchKindOptions(format: string) {
  return format === 'mihomo_mrs' ? matchKinds().filter((item) => item.value !== 'mixed') : matchKinds();
}

function atomCount(count: number): string {
  return t(count === 1 ? 'res.rule.atomCount.one' : 'res.rule.atomCount.many', { count });
}

export function RuleSetEditor({ existing, close }: { existing?: RuleSet; close: () => void }) {
  const client = useQueryClient();
  const action = useAction();
  const shared = existing?.remote;
  const variants = existing?.remoteVariants;
  const [initial] = useState<SetDraftState>(() => ({
    name: existing?.name ?? '', sourceKind: existing?.sourceKind ?? 'manual', atoms: existing?.atoms ?? [],
    remote: shared ? { url: shared.url, format: shared.format, matchKind: shared.matchKind } : { ...defaultRemote },
    dual: Boolean(variants),
    sharedFallback: Boolean(shared && variants),
    mihomo: variants?.mihomo
      ? { url: variants.mihomo.url, format: variants.mihomo.format, matchKind: variants.mihomo.matchKind, enabled: true }
      : { ...defaultMihomo, enabled: false },
    singbox: variants?.singbox
      ? { url: variants.singbox.url, format: variants.singbox.format, matchKind: variants.singbox.matchKind, enabled: true }
      : { ...defaultSingbox, enabled: false },
    geoKind: existing?.geo?.kind ?? 'geosite',
    geoCode: existing?.geo?.code ?? '',
    geoSingboxUrl: existing?.geo?.singboxUrl ?? '',
    handle: '',
  }));
  const [draft, setDraft] = useState<SetDraftState>(initial);
  const [kind, setKind] = useState('domain');
  const [valueText, setValueText] = useState('');
  const [highlight, setHighlight] = useState<number[]>([]);
  const editingAtoms = draft.sourceKind === 'manual' || (draft.sourceKind === 'file' && !draft.handle);
  const sourceOptions = ruleSourceKindOptions();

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
    if (sourceKind === 'remote' && draft.dual && !draft.mihomo.enabled && !draft.singbox.enabled) {
      const useSingbox = draft.remote.format.startsWith('singbox_');
      setDraft({ ...draft, sourceKind,
        mihomo: { ...draft.mihomo, enabled: !useSingbox },
        singbox: { ...draft.singbox, enabled: useSingbox } });
      return;
    }
    setDraft({ ...draft, sourceKind });
  }
  function toggleDual(dual: boolean) {
    if (dual) {
      // A shared address belongs to the branch that matches its format:
      // singbox_* formats must not be pre-filled into the Mihomo branch.
      if (draft.remote.format.startsWith('singbox_')) {
        setDraft({ ...draft, dual, mihomo: { ...draft.mihomo, enabled: false }, singbox: { ...draft.remote, enabled: true } });
      } else if (draft.remote.url) {
        setDraft({ ...draft, dual, mihomo: { ...draft.remote, enabled: true }, singbox: { ...draft.singbox, enabled: false } });
      } else {
        setDraft({ ...draft, dual, mihomo: { ...draft.mihomo, enabled: true } });
      }
    } else {
      const shared = draft.mihomo.enabled
        ? draft.mihomo
        : draft.singbox.enabled ? draft.singbox : draft.remote;
      setDraft({ ...draft, dual, sharedFallback: false, remote: { url: shared.url, format: shared.format, matchKind: shared.matchKind } });
    }
  }
  const nameField = <Field label={t('res.field.name')}><Input value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} /></Field>;
  const sourceField = <Field label={t('res.field.source')}><Select value={draft.sourceKind}
    onChange={changeSource} options={sourceOptions} /></Field>;
  const remoteFields = (value: RemoteDraft, update: (next: RemoteDraft) => void, formats: { value: string; label: string }[], placeholder: string) => <>
    <Field label={t('res.rule.url')}><Input value={value.url} placeholder={placeholder} onChange={(e) => update({ ...value, url: e.target.value })} /></Field>
    <div className="field-columns">
      <Field label={t('res.rule.format')}><Select options={formats} value={value.format} onChange={(format) => update({
        ...value, format, matchKind: format === 'mihomo_mrs' && value.matchKind === 'mixed' ? 'domain' : value.matchKind,
      })} /></Field>
      <Field label={t('res.rule.matchKind')}><Select options={matchKindOptions(value.format)} value={value.matchKind} onChange={(matchKind) => update({ ...value, matchKind })} /></Field>
    </div>
  </>;

  return <SplitEditorModal<{ name: string; atoms: RuleAtom[] }>
    title={existing ? t('res.sets.editTitle') : t('res.sets.newTitle')}
    dirty={draftChanged(initial, draft)}
    onClose={close}
    headerBar={<>{nameField}{sourceField}</>}
    onSave={async (override) => {
      const current = override
        ? { ...draft, name: override.name || draft.name, atoms: override.atoms }
        : draft;
      if (current.sourceKind === 'remote' && current.dual && !current.sharedFallback && !current.mihomo.enabled && !current.singbox.enabled) {
        throw new Error(t('res.rule.error.noTarget'));
      }
      if (current.sourceKind === 'remote' && current.dual && current.mihomo.enabled && !current.mihomo.url.trim()) {
        throw new Error(t('res.rule.error.mihomoUrl'));
      }
      if (current.sourceKind === 'remote' && current.dual && current.singbox.enabled && !current.singbox.url.trim()) {
        throw new Error(t('res.rule.error.singboxUrl'));
      }
      if (current.sourceKind === 'remote' && (!current.dual || current.sharedFallback) && !current.remote.url.trim()) {
        throw new Error(t('res.rule.error.remoteUrl'));
      }
      if (current.sourceKind === 'geo' && !validGeoCode(current.geoCode)) {
        throw new Error(t('res.rule.error.geoCode'));
      }
      if (current.sourceKind === 'geo' && geoURLIssue(current.geoSingboxUrl)) {
        throw new Error(geoURLIssue(current.geoSingboxUrl));
      }
      const setDraftPayload: RuleSetDraft = { id: existing?.id, expectedRevision: existing?.revision, name: current.name, sourceKind: current.sourceKind };
      if (current.sourceKind === 'remote') {
        if (current.dual) {
          const variants: NonNullable<RuleSetDraft['remoteVariants']> = {};
          if (current.mihomo.enabled) variants.mihomo = { url: current.mihomo.url, format: current.mihomo.format, matchKind: current.mihomo.matchKind };
          if (current.singbox.enabled) variants.singbox = { url: current.singbox.url, format: current.singbox.format, matchKind: current.singbox.matchKind };
          if (variants.mihomo || variants.singbox) setDraftPayload.remoteVariants = variants;
          if (current.sharedFallback) setDraftPayload.remote = current.remote;
        } else {
          setDraftPayload.remote = { url: current.remote.url, format: current.remote.format, matchKind: current.remote.matchKind };
        }
      } else if (current.sourceKind === 'geo') {
        setDraftPayload.geo = { kind: current.geoKind, code: current.geoCode, singboxUrl: current.geoSingboxUrl || undefined };
      } else if (current.sourceKind === 'file' && current.handle) {
        setDraftPayload.inputHandle = current.handle;
      } else {
        setDraftPayload.atoms = current.atoms;
      }
      await read(ResourcesService.SaveRuleSet(setDraftPayload));
      await client.invalidateQueries();
    }}
    left={draft.sourceKind === 'remote'
      ? <div className="rule-form">
        <Checkbox checked={draft.dual} onChange={(e) => toggleDual(e.target.checked)}>{t('res.rule.dual')}</Checkbox>
        {draft.dual ? <>
          {draft.sharedFallback && <div className="form-card">
            <strong>{t('res.rule.shared')}</strong>
            {remoteFields(draft.remote, (next) => setDraft({ ...draft, remote: next }), [...mihomoFormats(), ...singboxFormats()], 'https://…')}
          </div>}
          <div className="form-card">
            <Checkbox checked={draft.mihomo.enabled} onChange={(e) => setDraft({ ...draft, mihomo: { ...draft.mihomo, enabled: e.target.checked } })}>{t('res.rule.mihomoRemote')}</Checkbox>
            {draft.mihomo.enabled && remoteFields(draft.mihomo, (next) => setDraft({ ...draft, mihomo: { ...next, enabled: true } }), mihomoFormats(), 'https://…/rules.mrs')}
          </div>
          <div className="form-card">
            <Checkbox checked={draft.singbox.enabled} onChange={(e) => setDraft({ ...draft, singbox: { ...draft.singbox, enabled: e.target.checked } })}>{t('res.rule.singboxRemote')}</Checkbox>
            {draft.singbox.enabled && remoteFields(draft.singbox, (next) => setDraft({ ...draft, singbox: { ...next, enabled: true } }), singboxFormats(), 'https://…/rules.srs')}
          </div>
          <p className="muted">{t('res.rule.dualHint')}</p>
        </> : remoteFields(draft.remote, (next) => setDraft({ ...draft, remote: next }), [...mihomoFormats(), ...singboxFormats()], 'https://…')}
        <p className="muted">{t('res.rule.remoteHint')}</p>
      </div>
      : draft.sourceKind === 'geo'
        ? <div className="rule-form">
          <Alert showIcon type="info" title={t('res.rule.geoInfo')} />
          <Field label={t('res.rule.geoKind')}><Select options={geoKindOptions()} value={draft.geoKind}
            onChange={(geoKind) => setDraft({ ...draft, geoKind })} /></Field>
          <Field label={t('res.rule.geoCode')}><AutoComplete value={draft.geoCode} options={geoCodeSuggestions.map((code) => ({ value: code }))}
            placeholder={t('res.rule.geoCodePlaceholder')}
            onChange={(geoCode) => setDraft({ ...draft, geoCode: geoCode.trim() })} /></Field>
          <p className="muted">{t('res.rule.geoCodeHint')}</p>
          <Field label={t('res.rule.geoSingboxUrl')}><Input value={draft.geoSingboxUrl} placeholder={t('res.rule.geoSingboxPlaceholder')}
            onChange={(e) => setDraft({ ...draft, geoSingboxUrl: e.target.value })} /></Field>
        </div>
        : draft.sourceKind === 'file' && draft.handle
          ? <div className="rule-form">
            {action.notice}
            <p>{t('res.rule.fileSelected')}</p>
            <Button onClick={() => action.run(async () => {
              const chosen = await read(ResourcesService.PickRuleFile()); if (chosen.handle) setDraft({ ...draft, handle: chosen.handle });
            })}>{t('res.rule.repickFile')}</Button>
          </div>
          : <div className="rule-form">
            <p className="muted">{t('res.rule.atomsHint')}</p>
            <Field label={t('res.rule.atomKind')}><Select value={kind} options={visualKinds} onChange={setKind} /></Field>
            <Field label={t('res.rule.atomValue')}><Input.TextArea rows={3} value={valueText} placeholder={t('res.rule.atomPlaceholder')}
              onChange={(e) => setValueText(e.target.value)} /></Field>
            <Button type="primary" className="full-btn" onClick={() => add('before')}>{t('res.rule.addBefore')}</Button>
            <Button type="primary" className="full-btn" onClick={() => add('after')}>{t('res.rule.addAfter')}</Button>
            {draft.sourceKind === 'file' && <div>
              {action.notice}
              <Button loading={action.busy} onClick={() => action.run(async () => {
                const chosen = await read(ResourcesService.PickRuleFile()); if (chosen.handle) setDraft({ ...draft, handle: chosen.handle });
              })}>{t('res.rule.pickFile')}</Button>
              {draft.atoms.length > 0 && <p className="muted">{t(draft.atoms.length === 1 ? 'res.rule.savedAtoms.one' : 'res.rule.savedAtoms.many', { count: draft.atoms.length })}</p>}
            </div>}
          </div>}
    right={<>
      <div className="section-toolbar"><strong>{draft.sourceKind === 'remote' ? t('res.rule.remoteTitle') : draft.sourceKind === 'geo' ? t('res.rule.geoTitle') : t('res.rule.listTitle')}</strong>
        <span className="muted">{draft.sourceKind === 'remote' ? [draft.dual ? draft.mihomo.enabled && 'Mihomo' : t('res.rule.shared'), draft.dual && draft.singbox.enabled && 'sing-box'].filter(Boolean).join(' / ') : draft.sourceKind === 'geo' ? geoRuleLabel(draft.geoKind, draft.geoCode) : atomCount(draft.atoms.length)}</span></div>
      {editingAtoms
        ? <SortableCardList items={draft.atoms} keyOf={(_, index) => index}
          filterText={(atom) => atom.value} searchPlaceholder={t('common.filterPlaceholder')} emptyText={t('res.rule.noAtoms')}
          highlightKeys={highlight}
          onReorder={(from, to) => { setDraft({ ...draft, atoms: reorderItems(draft.atoms, from, to) }); setHighlight([]); }}
          onDelete={(_, index) => setDraft({ ...draft, atoms: draft.atoms.filter((__, i) => i !== index) })}
          renderCard={(atom) => <>
            <div className="sortable-card-line"><span className="sortable-card-title">{atom.value}</span></div>
            <div className="sortable-card-pills"><Pill tone="accent">{ruleAtomLabel(atom)}</Pill></div>
          </>} />
        : <div className="form-card">
          <p>{draft.sourceKind === 'remote'
            ? t('res.rule.dualRightHint')
            : draft.sourceKind === 'geo'
              ? t('res.rule.geoRightHint')
              : t('res.rule.fileRightHint')}</p>
          {draft.sourceKind === 'remote' ? <pre className="muted" style={{ margin: 0, whiteSpace: 'pre-wrap' }}>
            {[draft.dual ? (draft.mihomo.enabled ? `Mihomo · ${draft.mihomo.format}\n${draft.mihomo.url}` : '') : t('res.rule.sharedFormat', { format: draft.remote.format }) + `\n${draft.remote.url}`,
              draft.dual && draft.singbox.enabled ? `sing-box · ${draft.singbox.format}\n${draft.singbox.url}` : ''].filter(Boolean).join('\n\n') || t('res.rule.noUrl')}
          </pre> : <pre className="muted" style={{ margin: 0, whiteSpace: 'pre-wrap' }}>{draft.atoms.slice(0, 40).map(atomToRuleLine).join('\n') || t('res.rule.noPreview')}</pre>}
        </div>}
    </>}
    json={editingAtoms ? {
      serialize: () => serializeRuleSetJson({ name: draft.name, atoms: draft.atoms }),
      parse: parseRuleSetJson,
      apply: (value) => { setDraft({ ...draft, name: value.name || draft.name, atoms: value.atoms }); setHighlight([]); },
      hint: t('res.rule.jsonHint', { shape: '{ name, rules: ["DOMAIN-SUFFIX,example.com"] }' }),
    } : undefined}
  />;
}
