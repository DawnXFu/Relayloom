import { useState } from 'react';
import { Button, Input, Space } from 'antd';
import { ApartmentOutlined, CopyOutlined, DeleteOutlined, EditOutlined } from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import { PoliciesService } from '../../bindings/relayloom/internal/desktop';
import type { DNSPolicy, RoutingPolicy } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { EntityCard, IconAction, Pill } from '../../shared/CardList';
import { useDNSPolicies, useResourceNames, useRoutingPolicies } from '../../shared/catalog';
import { PageHeader } from '../../shared/PageHeader';
import { subjectStatus } from '../../shared/presentation';
import { ConfirmCardModal, DataState, DetailModal, Field, ScopeTags, useAction, useWorkbench } from '../../shared/workbench';
import type { ConfirmCard } from '../../shared/workbench';
import { SubjectStatusPill, useDiagnostics } from '../diagnostics/Diagnostics';
import { RulesPage } from '../resources/RulesPage';
import { RoutingEditor } from './RoutingEditor';
import { DNSEditor } from './DNSEditor';
import { DNSTemplateModal, RoutingTemplateModal } from './PolicyTemplates';

export function RoutingPage() { return <PolicyPage kind="routing" />; }
export function DNSPage() { return <PolicyPage kind="dns" />; }

function PolicyPage({ kind }: { kind: 'routing' | 'dns' }) {
  const routes = useRoutingPolicies();
  const dns = useDNSPolicies();
  const diagnostics = useDiagnostics();
  const names = useResourceNames();
  const data = kind === 'routing' ? routes : dns;
  const title = kind === 'routing' ? '分流策略' : 'DNS 策略';
  const [edit, setEdit] = useState<RoutingPolicy | DNSPolicy | 'new'>();
  const [template, setTemplate] = useState(false);
  const [copy, setCopy] = useState<RoutingPolicy | DNSPolicy>();
  const [confirm, setConfirm] = useState<ConfirmCard>();
  const [search, setSearch] = useState('');
  const rows = (data.data ?? []).filter((item) => item.name.toLocaleLowerCase().includes(search.toLocaleLowerCase()));
  const client = useQueryClient();
  const wb = useWorkbench();
  const action = useAction();
  function remove(row: RoutingPolicy | DNSPolicy) {
    action.run(async () => {
      const request = { id: row.id, expectedRevision: row.revision };
      const impact = await read(kind === 'routing' ? PoliciesService.PreviewDeleteRouting(request) : PoliciesService.PreviewDeleteDNS(request));
      setConfirm({
        title: '删除' + title,
        subject: row.name,
        description: '删除后引用该策略的配置需要重新选择。',
        detail: (impact.dependents ?? []).length > 0
          ? <><strong>受影响的引用</strong><ScopeTags items={(impact.dependents ?? []).map((id) => names.get(id) ?? id)} /></>
          : <span className="muted">没有配置直接引用该策略。</span>,
        confirmText: '确认删除',
        onConfirm: async () => {
          if (kind === 'routing') await read(PoliciesService.DeleteRouting({ token: impact.token }));
          else await read(PoliciesService.DeleteDNS({ token: impact.token }));
          await client.invalidateQueries();
        },
      });
    });
  }
  const openPrivateRules = (row: RoutingPolicy | DNSPolicy) =>
    wb.drawer('私有规则集 · ' + row.name, <RulesPage owner={row.id} />);
  return <section className="page-grid">
    <PageHeader title={title} actions={<Space wrap>
      <Button onClick={() => setTemplate(true)}>使用预置模板</Button>
      <Button type="primary" onClick={() => setEdit('new')}>新建{title}</Button>
    </Space>} />
    <Input.Search className="search-box" aria-label={'搜索' + title} placeholder={'搜索' + title} value={search} onChange={(e) => setSearch(e.target.value)} />
    {action.notice}
    <DataState error={data.error} loading={data.isPending} empty={!rows.length}
      text={search ? '没有匹配的' + title : '暂无' + title}
      subtext={search ? '换个关键词试试。' : '创建策略后，在配置工作台中为各分类或解析器绑定出口。'}
      action={<Space wrap>
        <Button onClick={() => setTemplate(true)}>使用预置模板</Button>
        <Button type="primary" onClick={() => setEdit('new')}>新建{title}</Button>
      </Space>}>
      <div className="card-list">
        {rows.map((row) => {
          const status = subjectStatus(row.id, diagnostics.data);
          const actions = <>
            <IconAction title="编辑" icon={<EditOutlined />} onClick={() => setEdit(row)} />
            <IconAction title="私有规则集" icon={<ApartmentOutlined />} onClick={() => openPrivateRules(row)} />
            <IconAction title="复制" icon={<CopyOutlined />} onClick={() => setCopy(row)} />
            <IconAction title="删除" danger icon={<DeleteOutlined />} onClick={() => remove(row)} />
          </>;
          if ('classifications' in row) {
            const categories = (row.classifications ?? []).filter((item) => !item.isFinal && item.name);
            return <EntityCard key={row.id} title={row.name} count={row.classifications?.length ?? 0} countTitle="分类数量"
              status={<SubjectStatusPill text={status.text} color={status.color} subjectId={row.id} name={row.name} />}
              meta={categories.length
                ? <>{categories.slice(0, 4).map((item) => <Pill key={item.id || item.name}>{item.name}</Pill>)}{categories.length > 4 && <span>等 {categories.length} 个分类</span>}</>
                : <span>尚未配置分类</span>}
              actions={actions} />;
          }
          const resolvers = row.resolvers ?? [];
          const matches = row.matches ?? [];
          const requirements = row.requirements ?? [];
          const defaultResolver = resolvers.find((item) => item.id === row.defaultResolverId);
          return <EntityCard key={row.id} title={row.name}
            status={<>
              <SubjectStatusPill text={status.text} color={status.color} subjectId={row.id} name={row.name} />
              <Pill tone="accent">解析器 {resolvers.length}</Pill>
              <Pill>域名匹配 {matches.length}</Pill>
            </>}
            meta={<><span>默认解析器：{defaultResolver?.name || defaultResolver?.address || '未设置'}</span><span>·</span><span>{requirements.length} 个逻辑出口</span></>}
            actions={actions} />;
        })}
      </div>
    </DataState>
    {edit && (kind === 'routing'
      ? <RoutingEditor item={edit !== 'new' && 'classifications' in edit ? edit : undefined} close={() => setEdit(undefined)} />
      : <DNSEditor item={edit !== 'new' && 'resolvers' in edit ? edit : undefined} close={() => setEdit(undefined)} />)}
    {template && (kind === 'routing'
      ? <RoutingTemplateModal close={() => setTemplate(false)} />
      : <DNSTemplateModal close={() => setTemplate(false)} />)}
    {copy && <DetailModal title={'复制' + title} initial={copy.name + ' 副本'} close={() => setCopy(undefined)} save={async (name) => {
      const request = { id: copy.id, name, expectedRevision: copy.revision };
      if (kind === 'routing') await read(PoliciesService.CopyRouting(request));
      else await read(PoliciesService.CopyDNS(request));
      await client.invalidateQueries();
    }}>{(name, set) => <Field label="名称"><Input value={name} onChange={(e) => set(e.target.value)} /></Field>}</DetailModal>}
    <ConfirmCardModal card={confirm} close={() => setConfirm(undefined)} />
  </section>;
}
