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
import { CandidatePane, SplitEditorModal, SortableCardList, proxyCategories } from '../../shared/SplitEditor';
import type { PaneOption } from '../../shared/SplitEditor';
import { refKey, refKind, useGroups, useProxyChoices, useResourceNames } from '../../shared/catalog';
import { PageHeader } from '../../shared/PageHeader';
import { draftChanged, subjectStatus } from '../../shared/presentation';
import { ConfirmCardModal, DataState, DetailModal, Field, ScopeTags, useAction, useWorkbench } from '../../shared/workbench';
import type { ConfirmCard } from '../../shared/workbench';
import { SubjectStatusPill, useDiagnostics } from '../diagnostics/Diagnostics';

const modes = [{ value: 'fixed', label: '固定出口' }, { value: 'select', label: '手动选择' }, { value: 'urltest', label: '自动测速' }];
export const modeLabel = (mode: string) => modes.find((item) => item.value === mode)?.label ?? mode;

export function GroupsPage({ owner }: { owner?: string }) {
  const groups = useGroups();
  const diagnostics = useDiagnostics();
  const names = useResourceNames();
  const options = useProxyChoices(owner);
  const query = useQueryClient();
  const wb = useWorkbench();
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
        title: operation === 'delete' ? '删除代理组' : '公共化代理组',
        subject: group.name,
        description: operation === 'delete'
          ? '代理组将被删除，引用它的配置需要重新选择出口。'
          : '代理组将变为公共资源，可供所有配置引用。',
        detail: (review.dependents ?? []).length > 0
          ? <><strong>受影响的直接引用</strong><ScopeTags items={(review.dependents ?? []).map((id) => names.get(id) ?? id)} /></>
          : <span className="muted">没有配置或其它资源直接引用该代理组。</span>,
        confirmText: operation === 'delete' ? '确认删除' : '确认公共化',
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
    return option?.label ?? names.get(ref.id) ?? ref.id;
  }
  return <section className="page-grid">
    {owner ? <div className="section-toolbar"><strong>私有代理组</strong><Button onClick={() => setEdit('new')}>新建私有组</Button></div> :
      <PageHeader title="代理组" actions={<Button type="primary" onClick={() => setEdit('new')}>新建代理组</Button>} />}
    {!owner && <Input.Search className="search-box" placeholder="搜索代理组" aria-label="搜索代理组" value={search} onChange={(e) => setSearch(e.target.value)} />}
    {action.notice}
    <DataState error={groups.error} loading={groups.isPending} empty={!rows.length}
      text={owner ? '暂无私有代理组' : '暂无代理组'}
      subtext="代理组把节点、订阅或其它组组合成一个可复用出口。"
      action={<Button type="primary" onClick={() => setEdit('new')}>{owner ? '新建私有组' : '新建代理组'}</Button>}>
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
              {members.length === 0 && <Pill tone="warn">空组</Pill>}
            </>}
            meta={<><span>{members.length} 个成员</span>{group.mode === 'fixed' && group.selected && <><span>·</span><span>固定出口 {memberLabel(group.selected)}</span></>}</>}
            actions={<>
              <IconAction title="编辑" icon={<EditOutlined />} onClick={() => setEdit(group)} />
              <IconAction title="复制" icon={<CopyOutlined />} onClick={() => setCopy(group)} />
              {owner && <IconAction title="公共化" icon={<ShareAltOutlined />} onClick={() => impact(group, 'publicize')} />}
              <IconAction title="删除" danger icon={<DeleteOutlined />} onClick={() => impact(group, 'delete')} />
            </>}
            expanded={expanded}
            onToggle={() => setOpened((id) => id === group.id ? undefined : group.id)}>
            <DataState empty={!members.length} text="该代理组暂无成员" subtext="编辑代理组以添加节点、订阅或其它代理组。">
              <MiniNodeGrid>
                {members.map((ref) => {
                  const option = options.data?.find((item) => item.key === refKey(ref));
                  const selected = group.mode === 'fixed' && Boolean(group.selected) && refKey(group.selected!) === refKey(ref);
                  return <MiniItemCard key={refKey(ref)} title={option?.label ?? names.get(ref.id) ?? ref.id}
                    highlight={selected}
                    pills={<Pill tone={option ? 'muted' : 'danger'}>{option ? refKind[ref.kind] ?? ref.kind : '引用缺失'}</Pill>}
                    right={selected ? <Pill tone="accent">固定</Pill> : undefined} />;
                })}
              </MiniNodeGrid>
            </DataState>
          </EntityCard>;
        })}
      </div>
    </DataState>
    {edit && <GroupEditor existing={edit === 'new' ? undefined : edit} owner={owner} close={() => setEdit(undefined)} />}
    {copy && <DetailModal title="复制代理组" initial={copy.name + ' 副本'} close={() => setCopy(undefined)} save={async (name) => {
      await read(ResourcesService.CopyGroup({ id: copy.id, name, owner, expectedRevision: copy.revision }));
      await query.invalidateQueries();
    }}>{(name, update) => <Field label="名称"><Input value={name} onChange={(e) => update(e.target.value)} /></Field>}</DetailModal>}
    <ConfirmCardModal card={confirm} close={() => setConfirm(undefined)} />
  </section>;
}

function GroupEditor({ existing, owner, close }: { existing?: Group; owner?: string; close: () => void }) {
  const options = useProxyChoices(owner);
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
  const selectedOptions: PaneOption[] = members.map((ref) => {
    const option = byKey.get(refKey(ref));
    return option
      ? { key: option.key, label: option.label, description: option.description, kind: option.value.kind }
      : { key: refKey(ref), label: ref.id, kind: ref.kind, description: '引用缺失' };
  });
  const candidateOptions: PaneOption[] = choices.map((option) => ({
    key: option.key, label: option.label, description: option.description, kind: option.value.kind,
  }));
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
    title={existing ? '编辑代理组' : '新建代理组'}
    dirty={draftChanged(initial, draft)}
    error={options.error}
    onClose={close}
    onSave={async (override) => {
      const next: GroupDraft = override ? { ...draft, ...override } : draft;
      await read(existing ? ResourcesService.UpdateGroup(next) : ResourcesService.CreateGroup(next));
      await client.invalidateQueries();
    }}
    headerBar={<>
      <Field label="名称"><Input maxLength={160} value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} /></Field>
      <Field label="选择方式"><Select value={draft.mode} options={modes}
        onChange={(mode) => setDraft({ ...draft, mode, selected: mode === 'fixed' ? draft.selected : null })} /></Field>
      {draft.mode === 'fixed' && <Field label="固定出口">
        <Select placeholder="选择一个成员" aria-label="固定出口" value={draft.selected ? refKey(draft.selected) : undefined}
          options={members.map((member) => ({ value: refKey(member), label: byKey.get(refKey(member))?.label ?? member.id }))}
          onChange={(key) => setDraft({ ...draft, selected: members.find((ref) => refKey(ref) === key) ?? null })} />
      </Field>}
    </>}
    left={<>
      <div className="section-toolbar"><strong>已有候选资源</strong><span className="muted">点击加入右侧</span></div>
      <CandidatePane options={candidateOptions} selectedKeys={members.map(refKey)} onAdd={add}
        categories={proxyCategories} searchPlaceholder="搜索节点、订阅或代理组" />
      {options.isError && <Alert type="error" title="暂时无法读取成员候选。" />}
    </>}
    right={<>
      <div className="section-toolbar"><strong>已添加成员</strong><span className="muted">顺序决定规则</span></div>
      <SortableCardList items={selectedOptions} keyOf={(item) => item.key}
        filterText={(item) => item.label + ' ' + (item.description ?? '')}
        searchPlaceholder="过滤成员" emptyText="还没有成员，从左侧选择。"
        onReorder={(from, to) => reorder(from, to)}
        onDelete={(_, index) => setMembers(members.filter((__, i) => i !== index))}
        renderCard={(item) => <>
          <div className="sortable-card-line"><span className="sortable-card-title">{item.label}</span></div>
          <div className="sortable-card-pills">
            <Pill tone={item.description === '引用缺失' ? 'danger' : 'muted'}>{refKind[item.kind ?? ''] ?? item.kind}</Pill>
          </div>
        </>} />
    </>}
    json={{
      serialize: () => serializeGroupJson(json, hint),
      parse: (text) => parseGroupJson(text, hint),
      apply: (value) => setDraft({ ...draft, name: value.name, mode: value.mode, selected: value.selected, members: value.members }),
      hint: '结构：{ name, mode, selected, members }；成员可写 { kind, id }（可附 name 注释）或 { kind, name }。',
    }}
  />;
}

export function ProxyMembers({ members, options, label, onChange }: {
  members: Ref[]; options: { key: string; value: Ref; label: string; description?: string }[]; label: string; onChange: (members: Ref[]) => void;
}) {
  const byKey = new Map(options.map((option) => [option.key, option]));
  const memberByKey = new Map(members.map((ref) => [refKey(ref), ref]));
  const selectedOptions: PaneOption[] = members.map((ref) => {
    const option = byKey.get(refKey(ref));
    return option
      ? { key: option.key, label: option.label, description: option.description, kind: option.value.kind }
      : { key: refKey(ref), label: ref.id, kind: ref.kind, description: '引用缺失' };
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
        categories={proxyCategories} searchPlaceholder="搜索范围资源" />
    </div>
    <div className="field-stack">
      <strong>已选范围</strong>
      <SortableCardList items={selectedOptions} keyOf={(item) => item.key}
        filterText={(item) => item.label + ' ' + (item.description ?? '')}
        searchPlaceholder="过滤已选范围" emptyText="尚未选择任何资源。"
        onReorder={(from, to) => onChange(reorderItems(members, from, to))}
        onDelete={(_, index) => onChange(members.filter((__, i) => i !== index))}
        renderCard={(item) => <>
          <div className="sortable-card-line"><span className="sortable-card-title">{item.label}</span></div>
          <div className="sortable-card-pills">
            <Pill tone={item.description === '引用缺失' ? 'danger' : 'muted'}>{refKind[item.kind ?? ''] ?? item.kind}</Pill>
          </div>
        </>} />
    </div>
  </div>;
}
