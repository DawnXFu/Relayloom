import { useState } from 'react';
import type { ReactNode } from 'react';
import { Button, Input, Select } from 'antd';
import { DownOutlined, ReloadOutlined, UpOutlined } from '@ant-design/icons';
import type { Configuration, Group, Ref } from '../../bindings/relayloom/internal/domain/resources/models';
import type { ConfigurationTree, ConfigurationTreeSource } from '../../bindings/relayloom/internal/desktop/models';
import { refKind as refKindLabel } from '../../shared/catalog';
import { CompactObjectCard, DetailModal, ObjectGrid } from '../../ui/patterns';
import { Field, IconButton, Pill } from '../../ui/primitives';
import { parseGroupJson, reorderItems, serializeGroupJson } from '../../shared/editorJson';
import type { GroupJson } from '../../shared/editorJson';
import { t } from '../../shared/i18nCore';
import { draftChanged, requireName } from '../../shared/presentation';
import { ManagementPills } from '../../shared/ownedResource';
import { CandidatePane, SplitEditorModal, SortableCardList, proxyCategories } from '../../shared/SplitEditor';
import type { PaneOption } from '../../shared/SplitEditor';
import { DIRECT_REF, REJECT_REF, refToKey } from '../../shared/refs';

type NamedNode = { id: string; name: string; missing?: boolean };

export function modes() {
  return [
    { value: 'fixed', label: t('res.group.mode.fixed') },
    { value: 'select', label: t('res.group.mode.select') },
    { value: 'urltest', label: t('res.group.mode.urltest') },
  ];
}

export function modeLabel(mode: string) {
  return modes().find((item) => item.value === mode)?.label ?? mode;
}

export function GroupMemberBranch({ target, ancestors, groups, tree, labelForRef, selected, stale, onReselect, renderRepair }: {
  target: Ref;
  ancestors: string[];
  groups: Group[];
  tree: ConfigurationTree;
  labelForRef: (ref: Ref) => string;
  selected?: boolean;
  stale?: boolean;
  onReselect?: () => void;
  renderRepair?: (group: Group, member: Ref) => ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const source = target.kind === 'source' ? tree.sources?.find((item) => item.id === target.id) : undefined;
  const group = target.kind === 'group' && !ancestors.includes(target.id) ? groups.find((item) => item.id === target.id) : undefined;
  const owner = groups.find((item) => item.id === ancestors.at(-1));
  const hasChildren = Boolean(source?.nodes?.length || group?.members?.length);
  return <div className="editor-grid">
    <CompactObjectCard title={labelForRef(target)} highlight={selected}
      onClick={hasChildren ? () => setOpen((value) => !value) : undefined}
      pills={<><Pill tone="muted">{refKindLabel(target.kind)}</Pill>{stale && <Pill tone="warn">{t('cfg.owned.missing')}</Pill>}</>}
      right={selected ? <Pill tone="accent">{t('res.group.fixedPill')}</Pill> : undefined}
      actions={<>
        {onReselect && <IconButton title={t('cfg.owned.memberRechoose')} icon={<ReloadOutlined />} onClick={onReselect} />}
        {stale && owner && renderRepair?.(owner, target)}
        {hasChildren && (
          <Button
            type="link"
            size="small"
            icon={open ? <UpOutlined /> : <DownOutlined />}
            iconPlacement="end"
            aria-expanded={open}
            onClick={() => setOpen(!open)}
          >
            {t(open ? 'common.collapse' : 'common.expand')}
          </Button>
        )}
      </>} />
    {open && source && <div className="config-member-branch"><ObjectGrid>
      {(source.nodes ?? []).map((node) => <CompactObjectCard key={node.id} title={node.name} pills={<ManagementPills managed={node.managed} missing={node.missing} />} />)}
    </ObjectGrid></div>}
    {open && group && <div className="config-member-branch editor-grid">
      {(group.members ?? []).map((member) => {
        const edge = tree.members?.find((item) => item.groupId === group.id && refToKey(item.target) === refToKey(member));
        return <GroupMemberBranch key={edge?.id ?? refToKey(member)} target={member} groups={groups} tree={tree}
          labelForRef={labelForRef} ancestors={[...ancestors, group.id]}
          stale={Boolean(edge?.invalidatedAt)} renderRepair={renderRepair} />;
      })}
    </div>}
  </div>;
}

export function QuickGroupFromSourceModal({ open, sources, onPick, onClose }: {
  open: boolean;
  sources: ConfigurationTreeSource[];
  onPick: (source: ConfigurationTreeSource, mode: 'select' | 'urltest') => void;
  onClose: () => void;
}) {
  if (!open) return null;
  return <DetailModal
    title={t('cfg.groups.quickFromSource')}
    width={440}
    initial={{ sourceId: sources[0]?.id ?? '', mode: 'select' as 'select' | 'urltest' }}
    close={onClose}
    save={async (value) => {
      const source = sources.find((item) => item.id === value.sourceId);
      if (source) onPick(source, value.mode);
    }}>
    {(value, update) => <>
      <Field label={t('catalog.ref.source')}>
        <Select value={value.sourceId || undefined} onChange={(sourceId) => update({ ...value, sourceId })}
          options={sources.map((item) => ({ value: item.id, label: item.name }))} />
      </Field>
      <Field label={t('res.group.modeField')}>
        <Select value={value.mode} onChange={(mode) => update({ ...value, mode })}
          options={[{ value: 'select', label: t('res.group.mode.select') }, { value: 'urltest', label: t('res.group.mode.urltest') }]} />
      </Field>
    </>}
  </DetailModal>;
}

export function ConfigGroupEditor({ existing, config, sources, allNodes, onSave, close }: {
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
      const name = requireName(target.name);
      await onSave({ ...target, id: existing?.id || `grp-${crypto.randomUUID()}`, name });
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
