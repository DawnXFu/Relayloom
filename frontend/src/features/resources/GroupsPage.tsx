import { useState } from 'react';
import { Alert, Button, Input, Select, Space, Table, Tag } from 'antd';
import { useQueryClient } from '@tanstack/react-query';
import { ResourcesService } from '../../bindings/relayloom/internal/desktop';
import type { GroupDraft } from '../../bindings/relayloom/internal/desktop/models';
import type { Group, Ref } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { refKey, refKind, useGroups, useProxyChoices, useResourceNames } from '../../shared/catalog';
import { PageHeader } from '../../shared/PageHeader';
import { subjectStatus } from '../../shared/presentation';
import { DataState, DetailModal, Field, Reorder, ResourcePicker, ScopeTags, moved, useAction, useWorkbench } from '../../shared/workbench';
import { useDiagnostics } from '../diagnostics/Diagnostics';

const modes = [{ value: 'fixed', label: '固定出口' }, { value: 'select', label: '手动选择' }, { value: 'urltest', label: '自动测速' }];
export const modeLabel = (mode: string) => modes.find((item) => item.value === mode)?.label ?? mode;

export function GroupsPage({ owner }: { owner?: string }) {
  const groups = useGroups();
  const diagnostics = useDiagnostics();
  const names = useResourceNames();
  const query = useQueryClient();
  const wb = useWorkbench();
  const action = useAction();
  const [edit, setEdit] = useState<Group | 'new'>();
  const [copy, setCopy] = useState<Group>();
  const [search, setSearch] = useState('');
  const rows = (groups.data ?? []).filter((group) => (group.owner ?? '') === (owner ?? '') && group.name.toLocaleLowerCase().includes(search.toLocaleLowerCase()));
  function impact(group: Group, operation: 'delete' | 'publicize') {
    action.run(async () => {
      const draft = { id: group.id, owner: group.owner, expectedRevision: group.revision };
      const review = await read(operation === 'delete' ? ResourcesService.PreviewDeleteGroup(draft) : ResourcesService.PreviewPublicizeGroup(draft));
      wb.drawer(operation === 'delete' ? '删除代理组' : '公共化代理组', <div className="editor-grid">
        <strong>{group.name}</strong><p>受影响的直接引用</p><ScopeTags items={(review.dependents ?? []).map((id) => names.get(id) ?? id)} />
        <Button danger={operation === 'delete'} type="primary" onClick={() => action.run(async () => {
          if (operation === 'delete') await read(ResourcesService.DeleteGroup({ token: review.token }));
          else await read(ResourcesService.PublicizeGroup({ token: review.token }));
          wb.closeDrawer();
        })}>{operation === 'delete' ? '确认删除' : '确认公共化'}</Button>
      </div>);
    });
  }
  return <section className="page-grid">
    {owner ? <div className="section-toolbar"><strong>私有代理组</strong><Button onClick={() => setEdit('new')}>新建私有组</Button></div> :
      <PageHeader title="代理组" actions={<Button type="primary" onClick={() => setEdit('new')}>新建代理组</Button>} />}
    {!owner && <Input.Search className="search-box" placeholder="搜索代理组" aria-label="搜索代理组" value={search} onChange={(e) => setSearch(e.target.value)} />}
    {action.notice}
    <DataState error={groups.error} loading={groups.isPending}>
      <Table size="small" rowKey="id" dataSource={rows} pagination={false} columns={[
        { title: '名称', dataIndex: 'name', ellipsis: true },
        { title: '选择方式', dataIndex: 'mode', width: 120, render: (mode: string) => modeLabel(mode) },
        { title: '成员', width: 90, render: (_, group) => (group.members ?? []).length ? (group.members ?? []).length : <Tag color="warning">空组</Tag> },
        { title: '状态', width: 110, render: (_, group) => {
          const status = subjectStatus(group.id, diagnostics.data);
          return <Tag color={status.color}>{status.text}</Tag>;
        } },
        { title: '操作', width: 230, render: (_, group) => <Space size={4} className="table-actions">
          <Button type="link" size="small" onClick={() => setEdit(group)}>编辑</Button>
          <Button type="link" size="small" onClick={() => setCopy(group)}>复制</Button>
          {owner && <Button type="link" size="small" onClick={() => impact(group, 'publicize')}>公共化</Button>}
          <Button type="link" danger size="small" onClick={() => impact(group, 'delete')}>删除</Button>
        </Space> },
      ]} />
    </DataState>
    {edit && <GroupEditor existing={edit === 'new' ? undefined : edit} owner={owner} close={() => setEdit(undefined)} />}
    {copy && <DetailModal title="复制代理组" initial={copy.name + ' 副本'} close={() => setCopy(undefined)} save={async (name) => {
      await read(ResourcesService.CopyGroup({ id: copy.id, name, owner, expectedRevision: copy.revision }));
      await query.invalidateQueries();
    }}>{(name, update) => <Field label="名称"><Input value={name} onChange={(e) => update(e.target.value)} /></Field>}</DetailModal>}
  </section>;
}

function GroupEditor({ existing, owner, close }: { existing?: Group; owner?: string; close: () => void }) {
  const options = useProxyChoices(owner);
  const client = useQueryClient();
  const initial: GroupDraft = {
    id: existing?.id, expectedRevision: existing?.revision, owner: owner ?? existing?.owner, name: existing?.name ?? '',
    mode: existing?.mode ?? 'select', members: existing?.members ?? [], selected: existing?.selected ?? null,
  };
  return <DetailModal title={existing ? '编辑代理组' : '新建代理组'} initial={initial} close={close} save={async (draft) => {
    await read(existing ? ResourcesService.UpdateGroup(draft) : ResourcesService.CreateGroup(draft));
    await client.invalidateQueries();
  }}>
    {(draft, update) => <>
      <Field label="名称"><Input maxLength={160} value={draft.name} onChange={(e) => update({ ...draft, name: e.target.value })} /></Field>
      <Field label="选择方式"><Select value={draft.mode} options={modes} onChange={(mode) => update({ ...draft, mode, selected: mode === 'fixed' ? draft.selected : null })} /></Field>
      <ProxyMembers members={draft.members ?? []} options={options.data?.filter((option) => option.value.id !== existing?.id) ?? []} label="添加成员"
        onChange={(members) => update({ ...draft, members, selected: members.some((ref) => draft.selected && refKey(ref) === refKey(draft.selected)) ? draft.selected : null })} />
      {draft.mode === 'fixed' && <Field label="固定出口">
        <Select placeholder="选择一个成员" aria-label="固定出口" value={draft.selected ? refKey(draft.selected) : undefined}
          options={(draft.members ?? []).map((member) => ({ value: refKey(member), label: options.data?.find((row) => row.key === refKey(member))?.label ?? member.id }))}
          onChange={(key) => update({ ...draft, selected: (draft.members ?? []).find((ref) => refKey(ref) === key) ?? null })} />
      </Field>}
      {options.error && <Alert type="error" title="暂时无法读取成员候选。" />}
    </>}
  </DetailModal>;
}

export function ProxyMembers({ members, options, label, onChange }: {
  members: Ref[]; options: { key: string; value: Ref; label: string; description?: string }[]; label: string; onChange: (members: Ref[]) => void;
}) {
  const wb = useWorkbench();
  return <div className="editor-grid">
    {members.map((ref, index) => {
      const option = options.find((item) => item.key === refKey(ref));
      return <div className="editor-row" key={refKey(ref)}>
        <span className="truncate"><Tag color={option ? undefined : 'warning'}>{option ? refKind[ref.kind] : '引用缺失'}</Tag>{option?.label ?? ref.id}</span>
        <Reorder index={index} count={members.length} move={(to) => onChange(moved(members, index, to))}
          remove={() => onChange(members.filter((_, i) => i !== index))} />
      </div>;
    })}
    <div><Button onClick={() => wb.drawer(label, <ResourcePicker options={options} selected={members.map(refKey)}
      onPick={(value) => onChange([...members, value])} onClose={wb.closeDrawer} />)}>{label}</Button></div>
  </div>;
}
