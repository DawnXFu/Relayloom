import { useState } from 'react';
import { Alert, Button, Input, Select, Space, Table, Tag } from 'antd';
import { useQueryClient } from '@tanstack/react-query';
import { PoliciesService } from '../../bindings/relayloom/internal/desktop';
import type { Classification, DNSPolicy, DNSResolver, RoutingPolicy } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { useDNSPolicies, useResourceNames, useRoutingPolicies, useRuleLibrary } from '../../shared/catalog';
import { PageHeader } from '../../shared/PageHeader';
import { subjectStatus } from '../../shared/presentation';
import { ensurePresetRuleSets, routingTemplates } from '../../shared/presets';
import { DataState, DetailModal, Field, Reorder, ScopeTags, moved, useAction, useWorkbench } from '../../shared/workbench';
import { useDiagnostics } from '../diagnostics/Diagnostics';
import { RulesPage } from '../resources/RulesPage';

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
  const [privateRules, setPrivateRules] = useState<string>();
  const [search, setSearch] = useState('');
  const rows = (data.data ?? []).filter((item) => item.name.toLocaleLowerCase().includes(search.toLocaleLowerCase()));
  const client = useQueryClient();
  const wb = useWorkbench();
  const action = useAction();
  function remove(row: RoutingPolicy | DNSPolicy) {
    action.run(async () => {
      const request = { id: row.id, expectedRevision: row.revision };
      const impact = await read(kind === 'routing' ? PoliciesService.PreviewDeleteRouting(request) : PoliciesService.PreviewDeleteDNS(request));
      wb.drawer('删除' + title, <div className="editor-grid">
        <strong>{row.name}</strong><p>受影响的引用</p><ScopeTags items={(impact.dependents ?? []).map((id) => names.get(id) ?? id)} />
        <Button type="primary" danger onClick={() => action.run(async () => {
          if (kind === 'routing') await read(PoliciesService.DeleteRouting({ token: impact.token }));
          else await read(PoliciesService.DeleteDNS({ token: impact.token }));
          wb.closeDrawer();
        })}>确认删除</Button>
      </div>);
    });
  }
  return <section className="page-grid">
    <PageHeader title={title} actions={<Space wrap>
      <Button onClick={() => setTemplate(true)}>使用预置模板</Button>
      <Button type="primary" onClick={() => setEdit('new')}>新建{title}</Button>
    </Space>} />
    <Input.Search className="search-box" aria-label={'搜索' + title} placeholder={'搜索' + title} value={search} onChange={(e) => setSearch(e.target.value)} />
    {action.notice}
    <DataState error={data.error} loading={data.isPending}>
      <Table<RoutingPolicy | DNSPolicy> rowKey="id" size="small" dataSource={rows} pagination={false}
        expandable={{ showExpandColumn: false, expandedRowKeys: privateRules ? [privateRules] : [],
          expandedRowRender: (row) => <RulesPage owner={row.id} /> }}
        columns={[
          { title: '名称', dataIndex: 'name', ellipsis: true },
          { title: kind === 'routing' ? '分类' : '解析器', width: 90, render: (_, row) => 'classifications' in row ? row.classifications?.length ?? 0 : row.resolvers?.length ?? 0 },
          { title: '状态', width: 110, render: (_, row) => {
            const status = subjectStatus(row.id, diagnostics.data);
            return <Tag color={status.color}>{status.text}</Tag>;
          } },
          { title: '操作', width: 300, render: (_, row) => <Space size={4} className="table-actions">
            <Button size="small" type="link" onClick={() => setEdit(row)}>编辑</Button>
            <Button size="small" type="link" onClick={() => setPrivateRules(privateRules === row.id ? undefined : row.id)}>私有规则集</Button>
            <Button size="small" type="link" onClick={() => setCopy(row)}>复制</Button>
            <Button size="small" type="link" danger onClick={() => remove(row)}>删除</Button>
          </Space> },
        ]} />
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
  </section>;
}

function useRuleOptions(owner?: string) {
  const library = useRuleLibrary();
  return (library.data?.sets ?? []).filter((set) => !set.owner || owner && set.owner === owner)
    .map((set) => ({ value: set.id, label: set.name + (set.owner ? '（私有）' : '') }));
}

function withMissing(values: string[], options: { value: string; label: string }[]) {
  return [...options, ...values.filter((id) => id && !options.some((item) => item.value === id)).map((id) => ({ value: id, label: '已缺失 · ' + id }))];
}

function RoutingEditor({ item, close }: { item?: RoutingPolicy; close: () => void }) {
  const options = useRuleOptions(item?.id);
  const client = useQueryClient();
  const final: Classification = { id: '', name: '兜底', isFinal: true, ruleSetIds: [] };
  const initial = { name: item?.name ?? '', rows: (item?.classifications ?? [final]).map((row, index) => ({ row, key: row.id || String(index) })) };
  return <DetailModal title={item ? '编辑分流策略' : '新建分流策略'} initial={initial} close={close} save={async (value) => {
    const draft = { id: item?.id, expectedRevision: item?.revision, name: value.name, classifications: value.rows.map(({ row }) => row) };
    await read(item ? PoliciesService.UpdateRouting(draft) : PoliciesService.CreateRouting(draft));
    await client.invalidateQueries();
  }}>{(value, set) => <>
    <Field label="名称"><Input value={value.name} onChange={(e) => set({ ...value, name: e.target.value })} /></Field>
    <div className="section-toolbar"><strong>有序分类</strong><Button onClick={() => {
      const next = [...value.rows]; next.splice(next.length - 1, 0, { key: crypto.randomUUID(), row: { id: '', name: '', isFinal: false, ruleSetIds: [] } });
      set({ ...value, rows: next });
    }}>添加分类</Button></div>
    {value.rows.map(({ row, key }, index) => {
      const update = (patch: Partial<Classification>) => set({ ...value, rows: value.rows.map((entry, i) => i === index ? { ...entry, row: { ...row, ...patch } } : entry) });
      return <div className="form-card" key={key}>
        <div className="section-toolbar">
          <Tag color={row.isFinal ? 'processing' : undefined}>{row.isFinal ? '末尾兜底' : '分类 ' + (index + 1)}</Tag>
          {!row.isFinal && <Reorder index={index} count={value.rows.length - 1} move={(to) => set({ ...value, rows: moved(value.rows, index, to) })}
            remove={() => set({ ...value, rows: value.rows.filter((_, i) => i !== index) })} />}
        </div>
        <Field label="分类名称"><Input value={row.name} onChange={(e) => update({ name: e.target.value })} /></Field>
        {!row.isFinal && <Field label="匹配任一规则集">
          <Select mode="multiple" showSearch optionFilterProp="label" value={row.ruleSetIds ?? []} options={withMissing(row.ruleSetIds ?? [], options)}
            onChange={(ruleSetIds) => update({ ruleSetIds })} />
        </Field>}
      </div>;
    })}
  </>}</DetailModal>;
}

function DNSEditor({ item, close }: { item?: DNSPolicy; close: () => void }) {
  const client = useQueryClient();
  const ruleOptions = useRuleOptions(item?.id);
  const initial: DNSPolicy = item ?? {
    id: '', revision: '', name: '', resolvers: [], requirements: [], matches: [], defaultResolverId: '',
  };
  return <DetailModal title={item ? '编辑 DNS 策略' : '新建 DNS 策略'} initial={initial} close={close} save={async (policy) => {
    const request = { policy, expectedRevision: item?.revision };
    await read(item ? PoliciesService.UpdateDNS(request) : PoliciesService.CreateDNS(request));
    await client.invalidateQueries();
  }}>{(value, set) => {
    const resolvers = value.resolvers ?? [];
    const requirements = value.requirements ?? [];
    const matches = value.matches ?? [];
    const resolverOptions = resolvers.map((row) => ({ value: row.id, label: row.name || row.address || '未命名解析器' }));
    return <>
      <Field label="名称"><Input value={value.name} onChange={(e) => set({ ...value, name: e.target.value })} /></Field>
      <div className="section-toolbar"><strong>逻辑出口</strong><Button onClick={() => set({ ...value, requirements: [...requirements, { id: 'draft-' + crypto.randomUUID(), name: '' }] })}>添加逻辑出口</Button></div>
      {requirements.map((row, index) => <div className="editor-row" key={row.id}>
        <Input aria-label="逻辑出口名称" value={row.name} onChange={(e) => set({ ...value, requirements: requirements.map((item, i) => i === index ? { ...row, name: e.target.value } : item) })} />
        <Button disabled={resolvers.some((resolver) => resolver.requirementId === row.id)} onClick={() => set({ ...value, requirements: requirements.filter((item) => item.id !== row.id) })}>删除</Button>
      </div>)}
      <div className="section-toolbar"><strong>解析器</strong><Button disabled={!requirements.length} onClick={() => {
        const row = { id: 'draft-' + crypto.randomUUID(), name: '', protocol: 'udp', address: '', requirementId: requirements[0].id };
        set({ ...value, resolvers: [...resolvers, row], defaultResolverId: value.defaultResolverId || row.id });
      }}>添加解析器</Button></div>
      {resolvers.map((row, index) => {
        const update = (patch: Partial<DNSResolver>) => set({ ...value, resolvers: resolvers.map((item, i) => i === index ? { ...row, ...patch } : item) });
        return <div className="form-card" key={row.id}>
          <div className="section-toolbar"><strong>{row.name || '未命名解析器'}</strong><Button size="small" disabled={matches.some((ref) => ref.resolverId === row.id) || resolvers.some((other) => other.bootstrapId === row.id)}
            onClick={() => set({ ...value, resolvers: resolvers.filter((item) => item.id !== row.id), defaultResolverId: value.defaultResolverId === row.id ? '' : value.defaultResolverId })}>删除解析器</Button></div>
          <div className="field-columns">
            <Field label="名称"><Input value={row.name} onChange={(e) => update({ name: e.target.value })} /></Field>
            <Field label="协议"><Select value={row.protocol} options={['udp', 'tcp', 'tls', 'https'].map((protocol) => ({ value: protocol, label: protocol.toUpperCase() }))} onChange={(protocol) => update({ protocol })} /></Field>
          </div>
          <Field label="地址"><Input value={row.address} placeholder={row.protocol === 'https' ? 'dns.example/dns-query' : '127.0.0.1:53'} onChange={(e) => update({ address: e.target.value })} /></Field>
          <div className="field-columns">
            <Field label="逻辑出口"><Select value={row.requirementId} options={requirements.map((entry) => ({ value: entry.id, label: entry.name || '未命名出口' }))}
              onChange={(requirementId) => update({ requirementId })} /></Field>
            <Field label="引导解析器"><Select allowClear placeholder="IP 地址可留空" value={row.bootstrapId} options={resolverOptions.filter((entry) => entry.value !== row.id)}
              onChange={(bootstrapId) => update({ bootstrapId })} /></Field>
          </div>
        </div>;
      })}
      <Field label="默认解析器"><Select value={value.defaultResolverId || undefined} options={resolverOptions} onChange={(defaultResolverId) => set({ ...value, defaultResolverId })} /></Field>
      <div className="section-toolbar"><strong>有序域名匹配</strong><Button disabled={!resolvers.length || !ruleOptions.length} onClick={() => set({
        ...value, matches: [...matches, { ruleSetId: ruleOptions[0].value, resolverId: resolvers[0].id }],
      })}>添加匹配</Button></div>
      {matches.map((match, index) => {
        const update = (field: 'ruleSetId' | 'resolverId', id: string) => set({ ...value, matches: matches.map((row, i) => i === index ? { ...row, [field]: id } : row) });
        return <div className="editor-row" key={index}>
          <Select aria-label="域名匹配规则集" value={match.ruleSetId} options={withMissing([match.ruleSetId], ruleOptions)} onChange={(id) => update('ruleSetId', id)} />
          <Select aria-label="匹配解析器" value={match.resolverId} options={resolverOptions} onChange={(id) => update('resolverId', id)} />
          <Reorder index={index} count={matches.length} move={(to) => set({ ...value, matches: moved(matches, index, to) })}
            remove={() => set({ ...value, matches: matches.filter((_, i) => i !== index) })} />
        </div>;
      })}
    </>;
  }}</DetailModal>;
}

function RoutingTemplateModal({ close }: { close: () => void }) {
  const client = useQueryClient();
  const library = useRuleLibrary();
  const initial = { templateId: routingTemplates[0].id, name: routingTemplates[0].name };
  return <DetailModal title="从预置模板创建分流策略" okText="创建策略" initial={initial} close={close} save={async (value) => {
    const template = routingTemplates.find((item) => item.id === value.templateId) ?? routingTemplates[0];
    const { setIds } = await ensurePresetRuleSets(library.data);
    const classifications: Classification[] = template.classifications.map((row) => ({
      id: '',
      name: row.name,
      isFinal: row.isFinal,
      ruleSetIds: row.packIds.map((id) => setIds.get(id)!).filter(Boolean),
    }));
    await read(PoliciesService.CreateRouting({ name: value.name, classifications }));
    await client.invalidateQueries();
  }}>{(value, set) => {
    const selected = routingTemplates.find((item) => item.id === value.templateId) ?? routingTemplates[0];
    return <>
      <Alert showIcon type="info" title="自动导入缺失的内置规则集，并生成独立的分流策略；创建后可在配置工作台为各分类绑定出口。" />
      <Field label="预置模板"><Select value={value.templateId} options={routingTemplates.map((item) => ({ value: item.id, label: item.name }))}
        onChange={(templateId) => {
          const next = routingTemplates.find((item) => item.id === templateId);
          set({ templateId, name: next?.name ?? value.name });
        }} /></Field>
      <p className="muted">{selected.description}</p>
      <Field label="策略名称"><Input value={value.name} onChange={(e) => set({ ...value, name: e.target.value })} /></Field>
    </>;
  }}</DetailModal>;
}

function DNSTemplateModal({ close }: { close: () => void }) {
  const client = useQueryClient();
  const library = useRuleLibrary();
  return <DetailModal title="从预置模板创建 DNS 策略" okText="创建策略" initial="标准国内外分流 DNS" close={close} save={async (name) => {
    const { setIds } = await ensurePresetRuleSets(library.data);
    const overseasSet = setIds.get('overseas_dev');
    const aiSet = setIds.get('ai_services');
    const matches = [overseasSet, aiSet].filter((id): id is string => Boolean(id)).map((ruleSetId) => ({ ruleSetId, resolverId: 'res-overseas' }));
    await read(PoliciesService.CreateDNS({
      policy: {
        id: '',
        revision: '',
        name,
        requirements: [
          { id: 'req-direct', name: '国内直连' },
          { id: 'req-proxy', name: '代理出口' },
        ],
        resolvers: [
          { id: 'res-cn', name: '阿里 DNS (UDP)', protocol: 'udp', address: '223.5.5.5:53', requirementId: 'req-direct' },
          { id: 'res-overseas', name: 'Cloudflare DoH', protocol: 'https', address: '1.1.1.1/dns-query', requirementId: 'req-proxy' },
        ],
        defaultResolverId: 'res-cn',
        matches,
      },
    }));
    await client.invalidateQueries();
  }}>{(name, set) => <>
    <Alert showIcon type="info" title="海外与 AI 服务域名使用 Cloudflare DoH（1.1.1.1/dns-query，建议绑定代理出口），其余默认与节点引导使用阿里 DNS（223.5.5.5:53，建议绑定 DIRECT），兼容 sing-box 与 Mihomo 且无引导循环。" />
    <Field label="策略名称"><Input value={name} onChange={(e) => set(e.target.value)} /></Field>
  </>}</DetailModal>;
}
