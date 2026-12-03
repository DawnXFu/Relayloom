import { useEffect, useState } from 'react';
import { Button, Input, Modal, Select, Space } from 'antd';
import { CopyOutlined, DeleteOutlined, EditOutlined, PlusOutlined, ReloadOutlined, SwapOutlined } from '@ant-design/icons';
import { ConfigService } from '../../bindings/relayloom/internal/desktop';
import type { Configuration, Group, Ref } from '../../bindings/relayloom/internal/domain/resources/models';
import type { ConfigurationTree, ConfigurationTreeSource } from '../../bindings/relayloom/internal/desktop/models';
import { read } from '../../shared/api';
import { refKey, refKind as refKindLabel } from '../../shared/catalog';
import { EntityCard, IconAction, MiniItemCard, MiniNodeGrid, Pill } from '../../shared/CardList';
import { parseGroupJson, reorderItems, serializeGroupJson } from '../../shared/editorJson';
import type { GroupJson } from '../../shared/editorJson';
import { t } from '../../shared/i18nCore';
import { draftChanged } from '../../shared/presentation';
import { CandidatePane, SplitEditorModal, SortableCardList, proxyCategories } from '../../shared/SplitEditor';
import type { PaneOption } from '../../shared/SplitEditor';
import { DataState, Field, ResourcePicker, ScopeTags, useAction } from '../../shared/workbench';
import type { PickOption } from '../../shared/workbench';
import { createGroupFromSource, DIRECT_REF, REJECT_REF, refToKey } from './configHelpers';
import { canRestore, ManagementPills } from './ConfigSourcesTab';
import type { ResourceAction } from './ConfigSourcesTab';

type NamedNode = { id: string; name: string; missing?: boolean };

function modes() {
  return [
    { value: 'fixed', label: t('res.group.mode.fixed') },
    { value: 'select', label: t('res.group.mode.select') },
    { value: 'urltest', label: t('res.group.mode.urltest') },
  ];
}

function modeLabel(mode: string) {
  return modes().find((item) => item.value === mode)?.label ?? mode;
}

export function ConfigGroupsTab({
  config,
  saved,
  tree,
  allNodes,
  dirty,
  onChange,
  onSaved,
  onResourceAction,
}: {
  config: Configuration;
  saved: Configuration;
  tree: ConfigurationTree;
  allNodes: NamedNode[];
  dirty: boolean;
  onChange: (next: Configuration) => void;
  onSaved: () => Promise<void>;
  onResourceAction: ResourceAction;
}) {
  const [openedGroup, setOpenedGroup] = useState<string>();
  const [editingGroup, setEditingGroup] = useState<Group | 'new'>();
  const [pickingScope, setPickingScope] = useState(false);
  const [quickSourceOpen, setQuickSourceOpen] = useState(false);
  const action = useAction();

  const scope = config.scope ?? [];
  const groups = config.groups ?? [];
  const sources = tree.sources ?? [];
  const availableSources = sources.filter((source) => !source.missing);
  const availableNodes = allNodes.filter((node) => !node.missing);
  const blocked = dirty || action.busy;

  const scopePickerOptions: PickOption<Ref>[] = [
    ...availableSources.map((s) => ({
      key: refKey({ kind: 'source', id: s.id }),
      value: { kind: 'source', id: s.id },
      label: s.name,
      kind: 'source',
      description: t('catalog.refDescription.source'),
    })),
    ...availableNodes.map((n) => ({
      key: refKey({ kind: 'node', id: n.id }),
      value: { kind: 'node', id: n.id },
      label: n.name,
      kind: 'node',
      description: t('catalog.refDescription.node'),
    })),
  ];

  function labelForRef(ref: Ref): string {
    if (ref.kind === 'builtin') return ref.id;
    if (ref.kind === 'source') return sources.find((s) => s.id === ref.id)?.name ?? t('cfg.owned.missing');
    if (ref.kind === 'node') return allNodes.find((n) => n.id === ref.id)?.name ?? t('cfg.owned.missing');
    if (ref.kind === 'group') return groups.find((g) => g.id === ref.id)?.name ?? t('cfg.owned.missing');
    return refKindLabel(ref.kind);
  }

  async function saveGroup(saved: Group) {
    if (groups.some((g) => g.id === saved.id) && !dirty) {
      await updateGroup(saved);
    } else {
      const nextGroups = groups.some((g) => g.id === saved.id)
        ? groups.map((g) => g.id === saved.id ? saved : g) : [...groups, saved];
      onChange({ ...config, groups: nextGroups });
    }
    setEditingGroup(undefined);
  }

  async function updateGroup(group: Group, reselect?: Ref[]) {
    await read(ConfigService.ApplyConfigurationChange({ configId: config.id, expectedRevision: config.revision,
      kind: 'set-members', resource: { kind: 'group', id: group.id }, members: group.members ?? [],
      groupName: group.name, groupMode: group.mode, fixed: group.selected, reselect }));
    await onSaved();
  }

  function copyGroup(group: Group) {
    const copy: Group = {
      ...group,
      id: `grp-${crypto.randomUUID()}`,
      name: t('cfg.config.copy.defaultName', { name: group.name }),
    };
    onChange({ ...config, groups: [...groups, copy] });
  }

  return <div className="editor-grid">
    {action.notice}
    <div className="form-card">
      <div className="section-toolbar">
        <div>
          <strong>{t('cfg.scope.title')}</strong>
          <span className="muted" style={{ marginInlineStart: 8 }}>{t('cfg.scope.hint')}</span>
        </div>
        <Space wrap>
          <Button size="small" onClick={() => setPickingScope(true)}>{t('cfg.config.scope.add')}</Button>
          {availableSources.length > 0 && (
            <Button size="small" icon={<PlusOutlined />} onClick={() => setQuickSourceOpen(true)}>
              {t('cfg.groups.quickFromSource')}
            </Button>
          )}
        </Space>
      </div>
      {!scope.length
        ? <span className="muted">{t('cfg.scope.empty')}</span>
        : <Space wrap>
          {scope.map((ref) => (
            <Pill key={refToKey(ref)} tone="accent">
              {refKindLabel(ref.kind)}: {labelForRef(ref)}{' '}
              <button type="button" className="pill-close" aria-label={t('common.remove')}
                onClick={() => onChange({ ...config, scope: scope.filter((item) => refToKey(item) !== refToKey(ref)) })}>×</button>
            </Pill>
          ))}
        </Space>}
    </div>

    <div className="section-toolbar">
      <strong>{t('cfg.groups.title')}</strong>
      <Button type="primary" size="small" icon={<PlusOutlined />} onClick={() => setEditingGroup('new')}>{t('res.group.new')}</Button>
    </div>

    <DataState empty={!groups.length} text={t('cfg.groups.empty')} subtext={t('res.group.emptyHint')}
      action={<Button type="primary" onClick={() => setEditingGroup('new')}>{t('res.group.new')}</Button>}>
      <div className="card-list">
        {groups.map((group) => {
          const members = group.members ?? [];
          const expanded = openedGroup === group.id;
          const resource = { kind: 'group', id: group.id };
          const managed = (tree.managedGroups ?? []).includes(group.id);
          const committed = (saved.groups ?? []).some((item) => item.id === group.id);
          return <EntityCard key={group.id} count={members.length} title={group.name}
            status={<>
              <Pill tone="accent">{modeLabel(group.mode)}</Pill>
              <ManagementPills managed={managed} />
              {members.length === 0 && <Pill tone="warn">{t('res.group.emptyPill')}</Pill>}
            </>}
            meta={<>
              <span>{t(members.length === 1 ? 'res.member.count.one' : 'res.member.count.many', { count: members.length })}</span>
              {group.mode === 'fixed' && group.selected && <><span>·</span><span>{t('res.group.fixedOutbound', { name: labelForRef(group.selected) })}</span></>}
            </>}
            actions={<>
              {managed ? <IconAction title={t('cfg.owned.takeOver')} icon={<SwapOutlined />} disabled={blocked}
                onClick={() => onResourceAction('take-over', resource, group.name)} />
                : <IconAction title={t('common.edit')} icon={<EditOutlined />} onClick={() => setEditingGroup(group)} />}
              {canRestore(tree, resource) && <IconAction title={t('cfg.owned.restore')} icon={<ReloadOutlined />} disabled={blocked}
                onClick={() => onResourceAction('restore-management', resource, group.name)} />}
              <IconAction title={t('res.copy')} icon={<CopyOutlined />} onClick={() => copyGroup(group)} />
              <IconAction title={t('common.delete')} danger icon={<DeleteOutlined />} disabled={blocked && committed}
                onClick={() => !committed ? onChange({ ...config, groups: groups.filter((item) => item.id !== group.id) })
                  : onResourceAction('delete-resource', resource, group.name)} />
            </>}
            expanded={expanded}
            onToggle={() => setOpenedGroup((id) => (id === group.id ? undefined : group.id))}>
            <DataState empty={!members.length} text={t('res.group.membersEmpty')} subtext={t('res.group.membersEmptyHint')}>
              <div className="editor-grid">
                {members.map((ref) => {
                  const selected = group.mode === 'fixed' && Boolean(group.selected) && refToKey(group.selected) === refToKey(ref);
                  const edge = (tree.members ?? []).find((item) => item.groupId === group.id && refToKey(item.target) === refToKey(ref));
                  const available = ref.kind === 'node' ? availableNodes.some((node) => node.id === ref.id)
                    : ref.kind === 'source' ? availableSources.some((source) => source.id === ref.id)
                    : ref.kind === 'group' ? groups.some((item) => item.id === ref.id) : true;
                  return <GroupMemberBranch key={edge?.id ?? refToKey(ref)} target={ref} ancestors={[group.id]} groups={groups} tree={tree}
                    labelForRef={labelForRef} selected={selected} stale={Boolean(edge?.invalidatedAt) || !available}
                    onReselect={edge?.invalidatedAt && available && !blocked && !managed
                      ? () => action.run(() => updateGroup(group, [ref])) : undefined} />;
                })}
              </div>
            </DataState>
          </EntityCard>;
        })}
      </div>
    </DataState>

    <Modal open={pickingScope} centered width={560} title={t('cfg.config.scope.add')} footer={null}
      onCancel={() => setPickingScope(false)} destroyOnHidden>
      <ResourcePicker options={scopePickerOptions} selected={scope.map(refToKey)}
        onPick={(ref) => onChange({ ...config, scope: [...scope, ref] })}
        onClose={() => setPickingScope(false)} />
    </Modal>

    <QuickGroupFromSourceModal open={quickSourceOpen} sources={availableSources}
      onPick={(source, mode) => {
        onChange(createGroupFromSource(config, source, mode));
        setQuickSourceOpen(false);
      }}
      onClose={() => setQuickSourceOpen(false)} />

    {editingGroup && <ConfigGroupEditor
      existing={editingGroup === 'new' ? undefined : editingGroup}
      config={config}
      sources={availableSources}
      allNodes={availableNodes}
      onSave={saveGroup}
      close={() => setEditingGroup(undefined)} />}
  </div>;
}

function GroupMemberBranch({ target, ancestors, groups, tree, labelForRef, selected, stale, onReselect }: {
  target: Ref;
  ancestors: string[];
  groups: Group[];
  tree: ConfigurationTree;
  labelForRef: (ref: Ref) => string;
  selected?: boolean;
  stale?: boolean;
  onReselect?: () => void;
}) {
  const [open, setOpen] = useState(false);
  const source = target.kind === 'source' ? tree.sources?.find((item) => item.id === target.id) : undefined;
  const group = target.kind === 'group' && !ancestors.includes(target.id) ? groups.find((item) => item.id === target.id) : undefined;
  const hasChildren = Boolean(source?.nodes?.length || group?.members?.length);
  return <div className="editor-grid">
    <MiniItemCard title={labelForRef(target)} highlight={selected}
      onClick={hasChildren ? () => setOpen((value) => !value) : undefined}
      pills={<><Pill tone="muted">{refKindLabel(target.kind)}</Pill>{stale && <Pill tone="warn">{t('cfg.owned.missing')}</Pill>}</>}
      right={selected ? <Pill tone="accent">{t('res.group.fixedPill')}</Pill> : undefined}
      actions={<>
        {onReselect && <IconAction title={t('cfg.owned.memberRechoose')} icon={<ReloadOutlined />} onClick={onReselect} />}
        {hasChildren && <Button type="text" size="small" aria-expanded={open} onClick={() => setOpen(!open)}>{t(open ? 'common.collapse' : 'common.expand')}</Button>}
      </>} />
    {open && source && <div className="config-member-branch"><MiniNodeGrid>
      {(source.nodes ?? []).map((node) => <MiniItemCard key={node.id} title={node.name} pills={<ManagementPills managed={node.managed} missing={node.missing} />} />)}
    </MiniNodeGrid></div>}
    {open && group && <div className="config-member-branch editor-grid">
      {(group.members ?? []).map((member) => {
        const edge = tree.members?.find((item) => item.groupId === group.id && refToKey(item.target) === refToKey(member));
        return <GroupMemberBranch key={edge?.id ?? refToKey(member)} target={member} groups={groups} tree={tree}
          labelForRef={labelForRef} ancestors={[...ancestors, group.id]} stale={Boolean(edge?.invalidatedAt)} />;
      })}
    </div>}
  </div>;
}

function QuickGroupFromSourceModal({ open, sources, onPick, onClose }: {
  open: boolean;
  sources: ConfigurationTreeSource[];
  onPick: (source: ConfigurationTreeSource, mode: 'select' | 'urltest') => void;
  onClose: () => void;
}) {
  const [sourceId, setSourceId] = useState<string>(sources[0]?.id ?? '');
  const [mode, setMode] = useState<'select' | 'urltest'>('select');
  useEffect(() => {
    if (!open) return;
    setSourceId((current) => (sources.some((s) => s.id === current) ? current : (sources[0]?.id ?? '')));
  }, [open, sources]);
  return <Modal open={open} centered width={440} title={t('cfg.groups.quickFromSource')} destroyOnHidden
    onCancel={onClose}
    okButtonProps={{ disabled: !sources.some((s) => s.id === sourceId) }}
    onOk={() => {
      const source = sources.find((s) => s.id === sourceId);
      if (source) onPick(source, mode);
    }}>
    <div className="modal-stack">
      <Field label={t('catalog.ref.source')}>
        <Select value={sourceId || undefined} onChange={setSourceId}
          options={sources.map((s) => ({ value: s.id, label: s.name }))} />
      </Field>
      <Field label={t('res.group.modeField')}>
        <Select value={mode} onChange={(v) => setMode(v)}
          options={[{ value: 'select', label: t('res.group.mode.select') }, { value: 'urltest', label: t('res.group.mode.urltest') }]} />
      </Field>
    </div>
  </Modal>;
}

function ConfigGroupEditor({ existing, config, sources, allNodes, onSave, close }: {
  existing?: Group;
  config: Configuration;
  sources: ConfigurationTreeSource[];
  allNodes: NamedNode[];
  onSave: (group: Group) => Promise<void>;
  close: () => void;
}) {
  const [initial] = useState<Group>(() => existing ?? { id: '', name: '', mode: 'select', members: [] });
  const [draft, setDraft] = useState<Group>(initial);
  const [highlight, setHighlight] = useState<string[]>([]);

  const candidateList: { key: string; ref: Ref; label: string; kind: string; description: string }[] = [
    ...sources.map((s) => ({ key: refToKey({ kind: 'source', id: s.id }), ref: { kind: 'source', id: s.id }, label: s.name, kind: 'source', description: t('catalog.refDescription.source') })),
    ...allNodes.map((n) => ({ key: refToKey({ kind: 'node', id: n.id }), ref: { kind: 'node', id: n.id }, label: n.name, kind: 'node', description: t('catalog.refDescription.node') })),
    ...(config.groups ?? []).filter((g) => g.id !== existing?.id).map((g) => ({ key: refToKey({ kind: 'group', id: g.id }), ref: { kind: 'group', id: g.id }, label: g.name, kind: 'group', description: t('catalog.refDescription.group') })),
    { key: refToKey(DIRECT_REF), ref: DIRECT_REF, label: t('cfg.outbound.direct'), kind: 'builtin', description: t('catalog.refDescription.builtin') },
    { key: refToKey(REJECT_REF), ref: REJECT_REF, label: t('cfg.outbound.reject'), kind: 'builtin', description: t('catalog.refDescription.builtin') },
  ];

  const paneOptions: PaneOption[] = candidateList.map((c) => ({
    key: c.key, label: c.label, kind: c.kind, description: c.description,
  }));

  const members = draft.members ?? [];
  const selectedKeys = new Set(members.map(refToKey));

  function addMember(key: string, position: 'top' | 'bottom') {
    const found = candidateList.find((c) => c.key === key);
    if (!found || selectedKeys.has(key)) return;
    const next = position === 'top' ? [found.ref, ...members] : [...members, found.ref];
    setDraft({ ...draft, members: next });
    setHighlight([key]);
  }

  return <SplitEditorModal<GroupJson>
    title={existing ? t('res.group.editTitle') : t('res.group.new')}
    dirty={draftChanged(initial, draft)}
    onClose={close}
    headerBar={<>
      <Field label={t('res.field.name')}><Input value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} /></Field>
      <Field label={t('res.group.modeField')}><Select value={draft.mode} options={modes()}
        onChange={(mode) => setDraft({ ...draft, mode, selected: mode === 'fixed' ? (draft.selected ?? members[0]) : undefined })} /></Field>
    </>}
    onSave={async (override) => {
      const target = override
        ? { ...draft, name: override.name, mode: override.mode, members: override.members, selected: override.selected ?? undefined }
        : draft;
      if (!target.name.trim()) throw new Error(t('res.rule.error.nameRequired'));
      await onSave({ ...target, id: existing?.id || `grp-${crypto.randomUUID()}`, name: target.name.trim() });
    }}
    left={<CandidatePane
      options={paneOptions}
      categories={proxyCategories()}
      selectedKeys={Array.from(selectedKeys)}
      searchPlaceholder={t('workbench.searchResource')}
      onAdd={(option, position) => addMember(option.key, position === 'prepend' ? 'top' : 'bottom')}
    />}
    right={<>
      <div className="section-toolbar">
        <strong>{t('res.group.addedMembers')}</strong>
        <span className="muted">{t(members.length === 1 ? 'res.member.count.one' : 'res.member.count.many', { count: members.length })}</span>
      </div>
      {draft.mode === 'fixed' && <Field label={t('editor.label.fixed')}>
        <Select allowClear value={draft.selected ? refToKey(draft.selected) : undefined}
          options={members.map((m) => ({ value: refToKey(m), label: candidateList.find((c) => c.key === refToKey(m))?.label ?? m.id }))}
          onChange={(key) => setDraft({ ...draft, selected: key ? candidateList.find((c) => c.key === key)?.ref : undefined })} />
      </Field>}
      <SortableCardList items={members} keyOf={refToKey}
        filterText={(m) => candidateList.find((c) => c.key === refToKey(m))?.label ?? m.id}
        searchPlaceholder={t('common.filterPlaceholder')} emptyText={t('res.group.membersEmpty')}
        highlightKeys={highlight}
        onReorder={(from, to) => { setDraft({ ...draft, members: reorderItems(members, from, to) }); setHighlight([]); }}
        onDelete={(_, idx) => {
          const removed = members[idx];
          const nextMembers = members.filter((__, i) => i !== idx);
          const nextSelected = draft.selected && refToKey(draft.selected) === refToKey(removed) ? undefined : draft.selected;
          setDraft({ ...draft, members: nextMembers, selected: nextSelected });
        }}
        renderCard={(m) => {
          const opt = candidateList.find((c) => c.key === refToKey(m));
          return <>
            <div className="sortable-card-line"><span className="sortable-card-title">{opt?.label ?? m.id}</span></div>
            <div className="sortable-card-pills"><Pill tone="accent">{refKindLabel(m.kind)}</Pill></div>
          </>;
        }} />
    </>}
    json={{
      serialize: () => serializeGroupJson({ name: draft.name, mode: draft.mode, selected: draft.selected, members }, candidateList.map((c) => ({ kind: c.ref.kind, id: c.ref.id, label: c.label }))),
      parse: (text) => parseGroupJson(text, candidateList.map((c) => ({ kind: c.ref.kind, id: c.ref.id, label: c.label }))),
      apply: (val) => setDraft({ ...draft, name: val.name, mode: val.mode, selected: val.selected ?? undefined, members: val.members }),
    }}
  />;
}
