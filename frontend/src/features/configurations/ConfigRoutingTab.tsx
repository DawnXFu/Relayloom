import { useState } from 'react';
import { Alert, Button, Checkbox, Input, Modal, Select, Space, Tag } from 'antd';
import { DeleteOutlined, EditOutlined, ExportOutlined, ImportOutlined, PlusOutlined, ReloadOutlined, SwapOutlined } from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import { ConfigService } from '../../bindings/relayloom/internal/desktop';
import type { ConfigurationTree } from '../../bindings/relayloom/internal/desktop/models';
import type { Configuration, EmbeddedRouting, RoutingRule, RuleSet } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { Pill } from '../../shared/CardList';
import { t } from '../../shared/i18nCore';
import { packRegions, packSetSummary } from '../../shared/rulePack';
import { DataState, DetailModal, Field, Reorder, useAction } from '../../shared/workbench';
import { RulePackImport } from '../resources/RulePackImport';
import { RuleSetEditor } from '../resources/RuleSetEditor';
import { ruleSourceKind } from '../resources/ruleLabels';
import { buildOutboundOptions, ensureFinalRule, keyToRef, refToKey } from './configHelpers';
import { reorderItems } from '../../shared/editorJson';
import { OwnedResourceImportModal } from './ConfigImports';
import { canRestore, ManagementPills } from './ConfigSourcesTab';
import type { ResourceAction } from './ConfigSourcesTab';

export function ConfigRoutingTab({
  config,
  tree,
  dirty,
  scopeNodes,
  onChange,
  onSaved,
  onResourceAction,
}: {
  config: Configuration;
  tree: ConfigurationTree;
  dirty: boolean;
  scopeNodes: { id: string; name: string }[];
  onChange: (next: Configuration) => void;
  onSaved: () => Promise<void>;
  onResourceAction: ResourceAction;
}) {
  const client = useQueryClient();
  const action = useAction();
  const [editingRuleSet, setEditingRuleSet] = useState<RuleSet | 'new'>();
  const [importingPack, setImportingPack] = useState(false);
  const [importingText, setImportingText] = useState(false);
  const [exportingPack, setExportingPack] = useState(false);
  const [notice, setNotice] = useState('');
  const [editingPolicy, setEditingPolicy] = useState<'overlay' | 'replace'>();

  const rules = config.routing?.rules ?? [];
  const ruleSets = config.ruleSets ?? [];
  const outbounds = buildOutboundOptions(config, scopeNodes);
  const activeMode = tree.routingMode || 'follow';
  const modeLabelKey = !tree.hasOrigin || activeMode === 'replace'
    ? 'cfg.owned.policy.replace'
    : activeMode === 'overlay' ? 'cfg.owned.policy.overlay' : 'cfg.owned.policy.follow';
  const localIDs = new Set(activeMode === 'follow' ? [] : (tree.localRouting.rules ?? []).map((rule) => rule.id));
  const blocked = dirty || action.busy;

  async function applyPolicy(mode: 'follow' | 'overlay' | 'replace', routing?: EmbeddedRouting) {
    await read(ConfigService.ApplyConfigurationChange({ configId: config.id, expectedRevision: config.revision,
      kind: `routing-${mode}`, resource: { kind: '', id: '' }, routing }));
    await onSaved();
  }

  function initialPolicy(mode: 'overlay' | 'replace'): EmbeddedRouting {
    if (mode === activeMode) return tree.localRouting;
    if (mode === 'overlay') return { rules: [] };
    const previousRules = rules.map((rule) => ({ ...rule, id: `rule-${crypto.randomUUID()}` }));
    const complete = ensureFinalRule(previousRules);
    if (!previousRules.some((rule) => rule.isFinal)) complete[complete.length - 1].outbound = { kind: '', id: '' };
    return { rules: complete };
  }

  function saveRuleSet(saved: RuleSet) {
    const exists = ruleSets.some((rs) => rs.id === saved.id);
    const nextSets = exists ? ruleSets.map((rs) => (rs.id === saved.id ? saved : rs)) : [...ruleSets, saved];
    onChange({ ...config, ruleSets: nextSets });
    setEditingRuleSet(undefined);
  }

  return <div className="editor-grid">
    {action.notice}
    {notice && <Alert showIcon type="success" title={notice} closable onClose={() => setNotice('')} />}
    <div className="form-card">
      <div className="section-toolbar">
        <div>
          <strong>{t('cfg.owned.routing.effective')}</strong>{' '}
          <Tag color="processing">{t(modeLabelKey)}</Tag>
        </div>
        <Space wrap>
          {tree.hasOrigin && activeMode !== 'follow' && <Button size="small" disabled={blocked}
            onClick={() => action.run(() => applyPolicy('follow'))}>{t('cfg.owned.policy.follow')}</Button>}
          {tree.hasOrigin && <Button size="small" type={activeMode === 'overlay' ? 'primary' : 'default'} disabled={blocked}
            onClick={() => setEditingPolicy('overlay')}>{t('cfg.owned.policy.overlay')}</Button>}
          <Button size="small" type={activeMode === 'replace' ? 'primary' : 'default'} disabled={blocked}
            onClick={() => setEditingPolicy('replace')}>{t('cfg.owned.policy.replace')}</Button>
        </Space>
      </div>
      <DataState empty={!rules.length}>
        <ol className="config-routing-order">
          {rules.map((rule) => {
            const label = outbounds.find((item) => item.key === refToKey(rule.outbound))?.label;
            const names = (rule.ruleSetIds ?? []).map((id) => ruleSets.find((item) => item.id === id)?.name);
            const local = !tree.hasOrigin || activeMode === 'replace' || localIDs.has(rule.id);
            return <li key={rule.id}>
              <Space wrap><strong>{rule.name}</strong>
                <Tag color={local ? 'blue' : undefined}>{t(local ? 'cfg.owned.routing.local' : 'cfg.owned.routing.subscription')}</Tag>
                {rule.isFinal && <Tag>{t('cfg.routing.finalTag')}</Tag>}
                {label ? <span>{label}</span> : <Tag color="warning">{t('cfg.owned.routing.outboundMissing')}</Tag>}
                {names.some((name) => name == null) && <Tag color="warning">{t('cfg.owned.routing.ruleSetMissing')}</Tag>}
              </Space>
              {names.some(Boolean) && <div className="muted">{names.filter(Boolean).join(' · ')}</div>}
            </li>;
          })}
        </ol>
      </DataState>
    </div>

    <div className="form-card">
      <div className="section-toolbar">
        <div>
          <strong>{t('cfg.ruleSets.title')}</strong>
          <span className="muted" style={{ marginInlineStart: 8 }}>{t('cfg.ruleSets.count', { count: ruleSets.length })}</span>
        </div>
        <Space wrap>
          <Button size="small" icon={<ImportOutlined />} disabled={dirty}
            title={dirty ? t('cfg.ruleSets.saveBeforeImport') : undefined}
            onClick={() => setImportingPack(true)}>{t('res.import.action')}</Button>
          <Button size="small" icon={<ImportOutlined />} disabled={blocked} onClick={() => setImportingText(true)}>{t('cfg.owned.importRules')}</Button>
          <Button size="small" icon={<ExportOutlined />} disabled={!ruleSets.length || dirty}
            onClick={() => setExportingPack(true)}>{t('res.export.action')}</Button>
          <Button size="small" type="primary" icon={<PlusOutlined />}
            onClick={() => setEditingRuleSet('new')}>{t('res.sets.new')}</Button>
        </Space>
      </div>
      {dirty && <p className="muted">{t('cfg.ruleSets.saveBeforeImport')}</p>}
      {!ruleSets.length ? <p className="muted">{t('cfg.ruleSets.empty')}</p> : <div className="pack-list">
        {ruleSets.map((rs) => {
          const resource = { kind: 'rule_set', id: rs.id };
          const managed = (tree.managedRuleSets ?? []).includes(rs.id);
          return <div className="pack-row" key={rs.id}>
          <div>
            <strong>{rs.name}</strong>{' '}
            <Pill tone="accent">{ruleSourceKind(rs.sourceKind)}</Pill>
            <ManagementPills managed={managed} />
            <p className="muted">{packSetSummary(rs)}</p>
          </div>
          <Space className="pack-row-actions" wrap={false}>
            {managed ? <Button size="small" icon={<SwapOutlined />} disabled={blocked}
              onClick={() => onResourceAction('take-over', resource, rs.name)}>{t('cfg.owned.takeOver')}</Button>
              : <Button size="small" icon={<EditOutlined />} onClick={() => setEditingRuleSet(rs)}>{t('common.edit')}</Button>}
            {canRestore(tree, resource) && <Button size="small" icon={<ReloadOutlined />} disabled={blocked}
              onClick={() => onResourceAction('restore-management', resource, rs.name)}>{t('cfg.owned.restore')}</Button>}
            <Button size="small" danger icon={<DeleteOutlined />} disabled={blocked}
              onClick={() => onResourceAction('delete-resource', resource, rs.name)}>{t('common.delete')}</Button>
          </Space>
        </div>;
        })}
      </div>}
    </div>

    {editingRuleSet && <RuleSetEditor
      existing={editingRuleSet === 'new' ? undefined : editingRuleSet}
      onSave={saveRuleSet}
      close={() => setEditingRuleSet(undefined)} />}

    {importingPack && <RulePackImport configId={config.id} expectedRevision={config.revision} close={() => setImportingPack(false)}
      onDone={(msg) => {
        setImportingPack(false);
        setNotice(msg);
        void client.invalidateQueries();
      }} />}

    {importingText && <OwnedResourceImportModal config={config} kind="rule_set" close={() => setImportingText(false)} onSaved={onSaved} />}
    {editingPolicy && <DetailModal title={t(editingPolicy === 'overlay' ? 'cfg.owned.policy.overlay' : 'cfg.owned.policy.replace')}
      initial={initialPolicy(editingPolicy)} close={() => setEditingPolicy(undefined)} okText={t('cfg.owned.policy.save')}
      save={(routing) => applyPolicy(editingPolicy, routing)}>
      {(value, set) => <>
        <p className="muted">{t(editingPolicy === 'overlay' ? 'cfg.owned.routing.overlayHint' : 'cfg.owned.routing.replaceHint')}</p>
        <RoutingRules config={config} rules={value.rules ?? []} scopeNodes={scopeNodes} onChange={(next) => set({ rules: next })} />
      </>}
    </DetailModal>}

    {exportingPack && <ExportRulePackModal configId={config.id} ruleSets={ruleSets}
      close={() => setExportingPack(false)}
      onExported={() => { setExportingPack(false); setNotice(t('res.export.saved')); }} />}
  </div>;
}

function RoutingRules({ config, rules, scopeNodes, onChange }: {
  config: Configuration;
  rules: RoutingRule[];
  scopeNodes: { id: string; name: string }[];
  onChange: (next: RoutingRule[]) => void;
}) {
  const ruleSetOptions = (config.ruleSets ?? []).map((rs) => ({ value: rs.id, label: rs.name }));
  const outboundOptions = buildOutboundOptions(config, scopeNodes).map((option) => ({ value: option.key, label: option.label }));
  const nonFinal = rules.filter((rule) => !rule.isFinal);
  const fallback = rules.find((rule) => rule.isFinal);
  function update(index: number, patch: Partial<RoutingRule>) {
    onChange(rules.map((row, i) => i === index ? { ...row, ...patch } : row));
  }
  function addRule() {
    const rule = { id: `rule-${crypto.randomUUID()}`, name: t('cfg.routing.newRuleDefault'), ruleSetIds: [],
      outbound: { kind: '', id: '' }, isFinal: false };
    onChange([...nonFinal, rule, ...(fallback ? [fallback] : [])]);
  }
  return <div className="editor-grid">
    <div className="section-toolbar"><strong>{t('cfg.routing.rulesTitle')}</strong>
      <Button size="small" icon={<PlusOutlined />} onClick={addRule}>{t('cfg.routing.addRule')}</Button></div>
    <div className="config-rule-list">
      {rules.map((rule, index) => <div className={'config-rule-row' + (rule.isFinal ? ' final' : '')} key={rule.id}>
        <div className="config-rule-fields">
          <Field label={t('cfg.routing.ruleName')}><Input value={rule.name} onChange={(event) => update(index, { name: event.target.value })} /></Field>
          <Field label={t('cfg.routing.ruleSets')}>
            {rule.isFinal ? <Tag>{t('cfg.routing.finalMatchAll')}</Tag>
              : <Select mode="multiple" options={ruleSetOptions} value={rule.ruleSetIds ?? []}
                placeholder={t('cfg.routing.pickRuleSets')} onChange={(ruleSetIds) => update(index, { ruleSetIds })} />}
          </Field>
          <Field label={t('cfg.routing.outbound')}>
            <Select showSearch optionFilterProp="label" value={refToKey(rule.outbound) || undefined} options={outboundOptions}
              placeholder={t('cfg.routing.pickOutbound')} onChange={(key) => update(index, { outbound: keyToRef(key) })} />
          </Field>
        </div>
        <div className="config-rule-actions">
          {rule.isFinal ? <Tag>{t('cfg.routing.finalTag')}</Tag> : <Reorder index={index} count={nonFinal.length}
            move={(to) => onChange([...reorderItems(nonFinal, index, to), ...(fallback ? [fallback] : [])])}
            remove={() => onChange(rules.filter((_, i) => i !== index))} />}
        </div>
      </div>)}
    </div>
  </div>;
}

function ExportRulePackModal({ configId, ruleSets, close, onExported }: {
  configId: string;
  ruleSets: RuleSet[];
  close: () => void;
  onExported: () => void;
}) {
  const [selectedIds, setSelectedIds] = useState<string[]>(() => ruleSets.map((r) => r.id));
  const [name, setName] = useState('');
  const [region, setRegion] = useState('custom');
  const [description, setDescription] = useState('');
  const action = useAction();

  return <Modal open centered width={560} title={t('res.export.title')} onCancel={close}
    okText={t('res.export.ok')} confirmLoading={action.busy}
    okButtonProps={{ disabled: !name.trim() || !selectedIds.length }}
    onOk={() => action.run(async () => {
      const res = await read(ConfigService.ExportRulePack({
        configId,
        ruleSetIds: selectedIds,
        packMeta: { id: `pack-${crypto.randomUUID()}`, name: name.trim(), region, description: description.trim() },
      }));
      if (!res.cancelled) onExported();
    })}>
    <div className="modal-stack">
      {action.notice}
      <Field label={t('res.field.name')}><Input value={name} onChange={(e) => setName(e.target.value)} /></Field>
      <Field label={t('res.export.region')}><Select value={region} onChange={setRegion} options={packRegions()} /></Field>
      <Field label={t('res.export.description')}><Input value={description} onChange={(e) => setDescription(e.target.value)} /></Field>
      <Field label={t('res.page.title')}>
        <Checkbox.Group className="check-group" value={selectedIds}
          options={ruleSets.map((r) => ({ value: r.id, label: r.name }))}
          onChange={(vals) => setSelectedIds(vals as string[])} />
      </Field>
    </div>
  </Modal>;
}
