import { useState } from 'react';
import { Alert, Button, Input, Select } from 'antd';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ResourcesService } from '../../bindings/relayloom/internal/desktop';
import type { RuleNodeDraft, RuleNodeSummary } from '../../bindings/relayloom/internal/desktop/models';
import type { RuleAtom } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { Pill } from '../../shared/CardList';
import { atomToRuleLine, parseRuleNodeJson, reorderItems, ruleAtomLabel, serializeRuleNodeJson } from '../../shared/editorJson';
import { SplitEditorModal, SortableCardList } from '../../shared/SplitEditor';
import { draftChanged } from '../../shared/presentation';
import { formatRuleAtoms, presetRulePacks } from '../../shared/presets';
import { DataState, DetailModal, Field, useAction } from '../../shared/workbench';
import { ruleSourceKinds } from './ruleLabels';

const remoteFormats = [
  { value: 'mihomo_yaml', label: 'Mihomo YAML' }, { value: 'mihomo_text', label: 'Mihomo 文本' },
  { value: 'singbox_source', label: 'sing-box JSON' }, { value: 'singbox_binary', label: 'sing-box SRS' },
];
const matchKinds = [{ value: 'domain', label: '域名' }, { value: 'ip', label: 'IP' }, { value: 'mixed', label: '混合' }];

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

export function RuleNodeEditor({ existing, close }: { existing?: RuleNodeSummary; close: () => void }) {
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
    onChange={changeSource} options={Object.entries(ruleSourceKinds).map(([value, label]) => ({ value, label }))} /></Field>;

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
