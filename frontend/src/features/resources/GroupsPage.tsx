import { useState } from 'react';
import { Alert, Button, Input, Select, Space } from 'antd';
import { CopyOutlined, DeleteOutlined, EditOutlined, ShareAltOutlined } from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import { ResourcesService } from '../../bindings/relayloom/internal/desktop';
import type { GroupDraft } from '../../bindings/relayloom/internal/desktop/models';
import type { Group, Ref } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { EntityCard, IconAction, MiniItemCard, MiniNodeGrid, Pill } from '../../shared/CardList';
import { parseGroupJson, reorderItems, serializeGroupJson } from '../../shared/editorJson';
import type { GroupJson } from '../../shared/editorJson';
import { t } from '../../shared/i18nCore';
import { CandidatePane, SplitEditorModal, SortableCardList, proxyCategories } from '../../shared/SplitEditor';
import type { PaneOption } from '../../shared/SplitEditor';
import { refKey, refKind as refKindLabel, useGroups, useMissingLabels, useProxyChoices, useResourceNames } from '../../shared/catalog';
import { PageHeader } from '../../shared/PageHeader';
import { draftChanged, missingReferenceLabel, sameNameReplacement, subjectStatus } from '../../shared/presentation';
import { ConfirmCardModal, DataState, DetailModal, Field, ScopeTags, useAction } from '../../shared/workbench';
import type { ConfirmCard } from '../../shared/workbench';
import { SubjectStatusPill, useDiagnostics } from '../diagnostics/Diagnostics';

/** Option lists are built per render so their labels follow the locale. */
function modes() {
  return [
    { value: 'fixed', label: t('res.group.mode.fixed') },
    { value: 'select', label: t('res.group.mode.select') },
    { value: 'urltest', label: t('res.group.mode.urltest') },
  ];
}
export function modeLabel(mode: string) {
  return modes().find((item) => item.value === mode)?.label ?? mode;
}

function memberCount(count: number): string {
  return t(count === 1 ? 'res.member.count.one' : 'res.member.count.many', { count });
}

export function GroupsPage({ owner }: { owner?: string }) {
  const groups = useGroups();
  const diagnostics = useDiagnostics();
  const names = useResourceNames();
  const tombstones = useMissingLabels().data;
  const options = useProxyChoices(owner);
  const query = useQueryClient();
  const action = useAction();
  const [edit, setEdit] = useState<Group | 'new'>();
  const [copy, setCopy] = useState<Group>();
  const [opened, setOpened] = useState<string>();
  const [confirm, setConfirm] = useState<ConfirmCard>();
  const [search, setSearch] = useState('');
  const rows = (groups.data ?? []).filter((group) => (group.owner ?? '') === (owner ?? '') && group.name.toLocaleLowerCase().includes(search.toLocaleLowerCase()));
  function impact(group: Group, operation: 'delete' | 'publicize') {
    action.run(async () => {
      const draft = { id: group.id, owner: group.owner, expectedRevision: group.revision };
      const review = await read(operation === 'delete' ? ResourcesService.PreviewDeleteGroup(draft) : ResourcesService.PreviewPublicizeGroup(draft));
      setConfirm({
        title: operation === 'delete' ? t('res.group.confirm.deleteTitle') : t('res.group.confirm.publicizeTitle'),
        subject: group.name,
        description: operation === 'delete'
          ? t('res.group.confirm.deleteDescription')
          : t('res.group.confirm.publicizeDescription'),
        detail: (review.dependents ?? []).length > 0
          ? <><strong>{t('res.confirm.affected')}</strong><ScopeTags items={(review.dependents ?? []).map((id) => names.get(id) ?? missingReferenceLabel(undefined, tombstones?.get(id)))} /></>
          : <span className="muted">{t('res.group.confirm.noRefs')}</span>,
        confirmText: operation === 'delete' ? t('common.confirmDelete') : t('res.group.confirm.publicizeOk'),
        tone: operation === 'delete' ? 'danger' : 'warning',
        onConfirm: async () => {
          if (operation === 'delete') await read(ResourcesService.DeleteGroup({ token: review.token }));
          else await read(ResourcesService.PublicizeGroup({ token: review.token }));
          await query.invalidateQueries();
        },
      });
    });
  }
  function memberLabel(ref: Ref) {
    const option = options.data?.find((item) => item.key === refKey(ref));
    return option?.label ?? names.get(ref.id) ?? missingReferenceLabel(ref.kind, tombstones?.get(ref.id));
  }
  return <section className="page-grid">
    {owner ? <div className="section-toolbar"><strong>{t('res.group.privateTitle')}</strong><Button onClick={() => setEdit('new')}>{t('res.group.newPrivate')}</Button></div> :
      <PageHeader title={t('res.group.title')} actions={<Button type="primary" onClick={() => setEdit('new')}>{t('res.group.new')}</Button>} />}
    {!owner && <Input.Search className="search-box" placeholder={t('res.group.search')} aria-label={t('res.group.search')} value={search} onChange={(e) => setSearch(e.target.value)} />}
    {action.notice}
    <DataState error={groups.error} loading={groups.isPending} empty={!rows.length}
      text={owner ? t('res.group.empty.private') : t('res.group.empty.all')}
      subtext={t('res.group.emptyHint')}
      action={<Button type="primary" onClick={() => setEdit('new')}>{owner ? t('res.group.newPrivate') : t('res.group.new')}</Button>}>
      <div className="card-list">
        {rows.map((group) => {
          const status = subjectStatus(group.id, diagnostics.data);
          const members = group.members ?? [];
          const expanded = opened === group.id;
          return <EntityCard key={group.id} count={members.length}
            title={group.name}
            status={<>
              <Pill tone="accent">{modeLabel(group.mode)}</Pill>
              <SubjectStatusPill text={status.text} color={status.color} subjectId={group.id} name={group.name} />
              {members.length === 0 && <Pill tone="warn">{t('res.group.emptyPill')}</Pill>}
            </>}
            meta={<><span>{memberCount(members.length)}</span>{group.mode === 'fixed' && group.selected && <><span>·</span><span>{t('res.group.fixedOutbound', { name: memberLabel(group.selected) })}</span></>}</>}
            actions={<>
              <IconAction title={t('common.edit')} icon={<EditOutlined />} onClick={() => setEdit(group)} />
              <IconAction title={t('res.copy')} icon={<CopyOutlined />} onClick={() => setCopy(group)} />
              {owner && <IconAction title={t('res.group.publicize')} icon={<ShareAltOutlined />} onClick={() => impact(group, 'publicize')} />}
              <IconAction title={t('common.delete')} danger icon={<DeleteOutlined />} onClick={() => impact(group, 'delete')} />
            </>}
            expanded={expanded}
            onToggle={() => setOpened((id) => id === group.id ? undefined : group.id)}>
            <DataState empty={!members.length} text={t('res.group.membersEmpty')} subtext={t('res.group.membersEmptyHint')}>
              <MiniNodeGrid>
                {members.map((ref) => {
                  const option = options.data?.find((item) => item.key === refKey(ref));
                  const selected = group.mode === 'fixed' && Boolean(group.selected) && refKey(group.selected!) === refKey(ref);
                  return <MiniItemCard key={refKey(ref)} title={option?.label ?? names.get(ref.id) ?? missingReferenceLabel(ref.kind, tombstones?.get(ref.id))}
                    highlight={selected}
                    pills={<Pill tone={option ? 'muted' : 'danger'}>{option ? refKindLabel(ref.kind) : t('res.ref.missing')}</Pill>}
                    right={selected ? <Pill tone="accent">{t('res.group.fixedPill')}</Pill> : undefined} />;
                })}
              </MiniNodeGrid>
            </DataState>
          </EntityCard>;
        })}
      </div>
    </DataState>
    {edit && <GroupEditor existing={edit === 'new' ? undefined : edit} owner={owner} close={() => setEdit(undefined)} />}
    {copy && <DetailModal title={t('res.copy.groupTitle')} initial={t('res.copy.defaultName', { name: copy.name })} close={() => setCopy(undefined)} save={async (name) => {
      await read(ResourcesService.CopyGroup({ id: copy.id, name, owner, expectedRevision: copy.revision }));
      await query.invalidateQueries();
    }}>{(name, update) => <Field label={t('res.field.name')}><Input value={name} onChange={(e) => update(e.target.value)} /></Field>}</DetailModal>}
    <ConfirmCardModal card={confirm} close={() => setConfirm(undefined)} />
  </section>;
}

function GroupEditor({ existing, owner, close }: { existing?: Group; owner?: string; close: () => void }) {
  const options = useProxyChoices(owner);
  const tombstones = useMissingLabels().data;
  const client = useQueryClient();
  const initial: GroupDraft = {
    id: existing?.id, expectedRevision: existing?.revision, owner: owner ?? existing?.owner, name: existing?.name ?? '',
    mode: existing?.mode ?? 'select', members: existing?.members ?? [], selected: existing?.selected ?? null,
  };
  const [draft, setDraft] = useState<GroupDraft>(initial);
  const choices = (options.data ?? []).filter((option) => option.value.id !== existing?.id);
  const byKey = new Map(choices.map((option) => [option.key, option]));
  const hint = choices.map((option) => ({ kind: option.value.kind, id: option.value.id, label: option.label }));
  const members = draft.members ?? [];
  const memberByKey = new Map(members.map((ref) => [refKey(ref), ref]));
  const missingDescription = t('res.ref.missing');
  const selectedOptions: PaneOption[] = members.map((ref) => {
    const option = byKey.get(refKey(ref));
    return option
      ? { key: option.key, label: option.label, description: option.description, kind: option.value.kind }
      : { key: refKey(ref), label: missingReferenceLabel(ref.kind, tombstones?.get(ref.id)), kind: ref.kind, description: missingDescription };
  });
  const candidateOptions: PaneOption[] = choices.map((option) => ({
    key: option.key, label: option.label, description: option.description, kind: option.value.kind,
  }));
  function replaceMember(index: number, value: Ref) {
    const previous = members[index];
    const next = members.map((ref, i) => i === index ? value : ref);
    const selected = draft.selected && previous && refKey(draft.selected) === refKey(previous) ? value : draft.selected;
    setDraft({ ...draft, members: next, selected: draft.mode === 'fixed' ? selected : null });
  }
  function missingActions(item: PaneOption, index: number) {
    if (byKey.has(item.key)) return null;
    const ref = members[index];
    if (!ref) return null;
    const tombstone = tombstones?.get(ref.id);
    const replacements = choices.filter((option) => option.value.kind === ref.kind &&
      !members.some((member) => refKey(member) === refKey(option.value)));
    const same = sameNameReplacement(
      { kind: ref.kind, name: tombstone?.name },
      replacements.map((option) => ({ kind: option.value.kind, label: option.label, value: option.value })),
    );
    return <Space size={4} wrap>
      {same && <Button size="small" type="link" onClick={() => replaceMember(index, same.value)}>{t('res.replace.same', { name: same.label })}</Button>}
      <Select size="small" placeholder={t('res.replace.placeholder')} style={{ minWidth: 160 }} value={undefined}
        options={replacements.map((option) => ({ value: option.key, label: option.label }))}
        onChange={(key) => {
          const next = replacements.find((option) => option.key === key);
          if (next) replaceMember(index, next.value);
        }} />
    </Space>;
  }
  function setMembers(next: Ref[]) {
    const selected = draft.selected && next.some((ref) => refKey(ref) === refKey(draft.selected!)) ? draft.selected : null;
    setDraft({ ...draft, members: next, selected: draft.mode === 'fixed' ? selected : null });
  }
  function add(option: PaneOption, position: 'prepend' | 'append') {
    const ref = memberByKey.get(option.key) ?? byKey.get(option.key)?.value;
    if (!ref) return;
    setMembers(position === 'prepend' ? [ref, ...members] : [...members, ref]);
  }
  function reorder(from: number, to: number) {
    const next = reorderItems(members, from, to);
    setDraft({ ...draft, members: next });
  }
  const json: GroupJson = {
    name: draft.name, mode: draft.mode, selected: draft.selected ?? null, members,
  };
  return <SplitEditorModal<GroupJson>
    title={existing ? t('res.group.editTitle') : t('res.group.new')}
    dirty={draftChanged(initial, draft)}
    error={options.error}
    onClose={close}
    onSave={async (override) => {
      const next: GroupDraft = override ? { ...draft, ...override } : draft;
      await read(existing ? ResourcesService.UpdateGroup(next) : ResourcesService.CreateGroup(next));
      await client.invalidateQueries();
    }}
    headerBar={<>
      <Field label={t('res.field.name')}><Input maxLength={160} value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} /></Field>
      <Field label={t('res.group.modeField')}><Select value={draft.mode} options={modes()}
        onChange={(mode) => setDraft({ ...draft, mode, selected: mode === 'fixed' ? draft.selected : null })} /></Field>
      {draft.mode === 'fixed' && <Field label={t('res.group.mode.fixed')}>
        <Select placeholder={t('res.group.pickMember')} aria-label={t('res.group.mode.fixed')} value={draft.selected ? refKey(draft.selected) : undefined}
          options={members.map((member) => ({ value: refKey(member), label: byKey.get(refKey(member))?.label ?? missingReferenceLabel(member.kind, tombstones?.get(member.id)) }))}
          onChange={(key) => setDraft({ ...draft, selected: members.find((ref) => refKey(ref) === key) ?? null })} />
      </Field>}
    </>}
    left={<>
      <div className="section-toolbar"><strong>{t('res.group.candidates')}</strong><span className="muted">{t('res.clickToAdd')}</span></div>
      <CandidatePane options={candidateOptions} selectedKeys={members.map(refKey)} onAdd={add}
        categories={proxyCategories()} searchPlaceholder={t('res.group.candidateSearch')} />
      {options.isError && <Alert type="error" title={t('res.group.candidatesError')} />}
    </>}
    right={<>
      <div className="section-toolbar"><strong>{t('res.group.addedMembers')}</strong><span className="muted">{t('res.group.orderHint')}</span></div>
      <SortableCardList items={selectedOptions} keyOf={(item) => item.key}
        filterText={(item) => item.label + ' ' + (item.description ?? '')}
        searchPlaceholder={t('res.member.filter')} emptyText={t('res.member.empty')}
        extraActions={missingActions}
        onReorder={(from, to) => reorder(from, to)}
        onDelete={(_, index) => setMembers(members.filter((__, i) => i !== index))}
        renderCard={(item) => <>
          <div className="sortable-card-line"><span className="sortable-card-title">{item.label}</span></div>
          <div className="sortable-card-pills">
            <Pill tone={item.description === missingDescription ? 'danger' : 'muted'}>{refKindLabel(item.kind ?? '')}</Pill>
          </div>
        </>} />
    </>}
    json={{
      serialize: () => serializeGroupJson(json, hint),
      parse: (text) => parseGroupJson(text, hint),
      apply: (value) => setDraft({ ...draft, name: value.name, mode: value.mode, selected: value.selected, members: value.members }),
      hint: t('res.group.jsonHint'),
    }}
  />;
}

export function ProxyMembers({ members, options, label, onChange }: {
  members: Ref[]; options: { key: string; value: Ref; label: string; description?: string }[]; label: string; onChange: (members: Ref[]) => void;
}) {
  const tombstones = useMissingLabels().data;
  const byKey = new Map(options.map((option) => [option.key, option]));
  const memberByKey = new Map(members.map((ref) => [refKey(ref), ref]));
  const missingDescription = t('res.ref.missing');
  const selectedOptions: PaneOption[] = members.map((ref) => {
    const option = byKey.get(refKey(ref));
    return option
      ? { key: option.key, label: option.label, description: option.description, kind: option.value.kind }
      : { key: refKey(ref), label: missingReferenceLabel(ref.kind, tombstones?.get(ref.id)), kind: ref.kind, description: missingDescription };
  });
  const candidateOptions: PaneOption[] = options.map((option) => ({
    key: option.key, label: option.label, description: option.description, kind: option.value.kind,
  }));
  return <div className="dual-pane-inline">
    <div className="field-stack">
      <strong>{label}</strong>
      <CandidatePane options={candidateOptions} selectedKeys={members.map(refKey)}
        onAdd={(option, position) => {
          const ref = memberByKey.get(option.key) ?? byKey.get(option.key)?.value;
          if (!ref) return;
          onChange(position === 'prepend' ? [ref, ...members] : [...members, ref]);
        }}
        categories={proxyCategories()} searchPlaceholder={t('res.group.scopeSearch')} />
    </div>
    <div className="field-stack">
      <strong>{t('res.group.selectedScope')}</strong>
      <SortableCardList items={selectedOptions} keyOf={(item) => item.key}
        filterText={(item) => item.label + ' ' + (item.description ?? '')}
        searchPlaceholder={t('res.group.filterScope')} emptyText={t('res.group.noScope')}
        onReorder={(from, to) => onChange(reorderItems(members, from, to))}
        onDelete={(_, index) => onChange(members.filter((__, i) => i !== index))}
        renderCard={(item) => <>
          <div className="sortable-card-line"><span className="sortable-card-title">{item.label}</span></div>
          <div className="sortable-card-pills">
            <Pill tone={item.description === missingDescription ? 'danger' : 'muted'}>{refKindLabel(item.kind ?? '')}</Pill>
          </div>
        </>} />
    </div>
  </div>;
}
