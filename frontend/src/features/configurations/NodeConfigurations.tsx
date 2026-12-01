import { useEffect, useState } from 'react';
import { Alert, App, Button, Checkbox, Descriptions, Input, Select, Space, Tabs, Tag } from 'antd';
import {
  ApiOutlined, ArrowLeftOutlined, ArrowRightOutlined, ControlOutlined, CopyOutlined, DeleteOutlined,
  GlobalOutlined, InfoCircleOutlined, ProfileOutlined, WarningOutlined,
} from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ConfigService, SourceService } from '../../bindings/relayloom/internal/desktop';
import type { Binding, Configuration, Ref, Target } from '../../bindings/relayloom/internal/domain/resources/models';
import { failureMessage, read, ServiceError } from '../../shared/api';
import { EntityCard, IconAction } from '../../shared/CardList';
import { refKey, useConfigurations, useDNSPolicies, useProxyChoices, useResourceNames, useRoutingPolicies } from '../../shared/catalog';
import { PageHeader } from '../../shared/PageHeader';
import { draftChanged, targetStatus } from '../../shared/presentation';
import { ConfirmCardModal, DataState, DetailModal, Field, ResourcePicker, ScopeTags, useAction, useDraftGuard, useWorkbench } from '../../shared/workbench';
import type { ConfirmCard } from '../../shared/workbench';
import { Diagnostics } from '../diagnostics/Diagnostics';
import { GroupsPage, ProxyMembers } from '../resources/GroupsPage';
import { TargetDelivery, formats } from './TargetDelivery';

const emptyConfig: Configuration = { id: '', revision: '', name: '', scope: [], targets: [], routingBindings: [], dnsBindings: [], connectionPreferences: [] };

export function NodeConfigurations() {
  const data = useConfigurations();
  const names = useResourceNames();
  const routes = useRoutingPolicies();
  const dns = useDNSPolicies();
  const [opened, setOpened] = useState(() => sessionStorage.getItem('relayloom.config.opened') ?? '');
  const [search, setSearch] = useState(() => sessionStorage.getItem('relayloom.config.search') ?? '');
  const [create, setCreate] = useState(false);
  const [copy, setCopy] = useState<Configuration>();
  const [removing, setRemoving] = useState<ConfirmCard>();
  const query = useQueryClient();
  const wb = useWorkbench();
  const action = useAction();
  const selected = data.data?.find((cfg) => cfg.id === opened);
  function open(id: string) {
    setOpened(id);
    sessionStorage.setItem('relayloom.config.opened', id);
  }
  useEffect(() => {
    wb.locate(selected ? { title: selected.name, close: () => open('') } : undefined);
    return () => wb.locate(undefined);
  }, [selected?.id, selected?.name]);
  const rows = data.data?.filter((cfg) => cfg.name.toLocaleLowerCase().includes(search.toLocaleLowerCase())) ?? [];
  const routeName = (cfg: Configuration) => routes.data?.find((item) => item.id === cfg.routingPolicyId)?.name ?? '未选择';
  const dnsName = (cfg: Configuration) => dns.data?.find((item) => item.id === cfg.dnsPolicyId)?.name ?? '目标原生默认';
  function remove(cfg: Configuration) {
    action.run(async () => {
      const impact = await read(ConfigService.PreviewDelete({ id: cfg.id, expectedRevision: cfg.revision }));
      setRemoving({
        title: '删除配置',
        subject: cfg.name,
        description: '产物与本机订阅将撤销。',
        detail: <>
          <div><strong>移除的目标</strong></div>
          <ScopeTags items={impact.removedTargets ?? []} />
          {Boolean(impact.dependents?.length) && <>
            <div><strong>受影响的定义</strong></div>
            <ScopeTags items={(impact.dependents ?? []).map((id) => names.get(id) ?? id)} />
          </>}
        </>,
        confirmText: '确认删除配置',
        onConfirm: async () => {
          await read(ConfigService.Delete({ token: impact.token }));
          if (opened === cfg.id) open('');
          await query.invalidateQueries();
        },
      });
    });
  }
  if (selected) return <ConfigDetail cfg={selected} onClose={() => wb.guard(() => open(''))} />;
  return <section className="page-grid">
    <PageHeader title="配置工作台" actions={<Button type="primary" onClick={() => wb.guard(() => setCreate(true))}>新建配置</Button>} />
    {((data.data?.length ?? 0) > 0 || search) && <Input.Search className="search-box" aria-label="搜索配置" placeholder="搜索配置" value={search} onChange={(e) => {
      setSearch(e.target.value); sessionStorage.setItem('relayloom.config.search', e.target.value);
    }} />}
    {action.notice}
    <DataState error={data.error} loading={data.isPending} empty={!rows.length}
      text={search ? '没有匹配的配置' : '暂无配置'}
      subtext={search ? '换个关键词试试。' : '新建一个配置，把资源、策略与目标产物组合成一条交付流水线。'}
      action={!search ? <Button type="primary" onClick={() => wb.guard(() => setCreate(true))}>新建配置</Button> : undefined}>
      <div className="card-list">
        {rows.map((cfg) => <EntityCard key={cfg.id}
          title={cfg.name}
          count={cfg.scope?.length ?? 0}
          meta={<>
            <span>分流：{routeName(cfg)}</span><span>·</span>
            <span>DNS：{dnsName(cfg)}</span>
            {(cfg.targets ?? []).length > 0 && <><span>·</span><Space size={4} wrap>{(cfg.targets ?? []).map((target) => <TargetBadge key={target.id} target={target} />)}</Space></>}
          </>}
          actions={<>
            <IconAction title="打开" icon={<ArrowRightOutlined />} onClick={() => wb.guard(() => open(cfg.id))} />
            <IconAction title="复制" icon={<CopyOutlined />} onClick={() => wb.guard(() => setCopy(cfg))} />
            <IconAction title="删除" danger icon={<DeleteOutlined />} onClick={() => wb.guard(() => remove(cfg))} />
          </>}
          onOpen={() => wb.guard(() => open(cfg.id))} />)}
      </div>
    </DataState>
    {create && <DetailModal title="新建配置" initial={{ name: '', formats: [] as string[] }} close={() => setCreate(false)}
      save={async (value) => {
        const cfg = await read(ConfigService.Create({ definition: { ...emptyConfig, name: value.name, targets: value.formats.map((format) => ({ id: '', format })) } }));
        await query.invalidateQueries();
        open(cfg.id);
      }}>{(value, set) => <>
      <Field label="名称"><Input value={value.name} onChange={(e) => set({ ...value, name: e.target.value })} /></Field>
      <Field label="目标格式"><Checkbox.Group value={value.formats} options={Object.entries(formats).map(([format, label]) => ({ value: format, label }))}
        onChange={(selectedFormats) => set({ ...value, formats: selectedFormats })} /></Field>
    </>}</DetailModal>}
    {copy && <DetailModal title="复制配置" initial={copy.name + ' 副本'} close={() => setCopy(undefined)} save={async (name) => {
      const cfg = await read(ConfigService.Copy({ id: copy.id, expectedRevision: copy.revision, name }));
      await query.invalidateQueries();
      open(cfg.id);
    }}>{(name, set) => <Field label="名称"><Input value={name} onChange={(e) => set(e.target.value)} /></Field>}</DetailModal>}
    <ConfirmCardModal card={removing} close={() => setRemoving(undefined)} />
  </section>;
}

function useArtifact(id: string) {
  return useQuery({ queryKey: ['artifact', id], queryFn: () => read(ConfigService.GetArtifactStatus({ id })) });
}

function TargetBadge({ target }: { target: Target }) {
  const data = useArtifact(target.id);
  const status = targetStatus(data.data?.state);
  return <Tag color={data.isError ? 'error' : status.color}>{formats[target.format] ?? target.format} · {data.isError ? '读取失败' : status.text}</Tag>;
}

function ConfigDetail({ cfg, onClose }: { cfg: Configuration; onClose: () => void }) {
  const { modal } = App.useApp();
  const [draft, setDraft] = useState<Configuration>();
  const [tab, setTab] = useState('overview');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const client = useQueryClient();
  const wb = useWorkbench();
  const proxies = useProxyChoices(cfg.id);
  const routes = useRoutingPolicies();
  const dns = useDNSPolicies();
  const scope = useQuery({ queryKey: ['configurations', cfg.id, 'scope'], queryFn: () => read(ConfigService.GetEffectiveScope({ id: cfg.id })) });
  const draftScope = draft?.scope ?? [];
  const candidates = useQuery({
    queryKey: ['configurations', cfg.id, 'bindings', draft ? draftScope : null],
    queryFn: () => read(draft
      ? ConfigService.PreviewBindingCandidates({ configId: cfg.id, scope: draftScope })
      : ConfigService.ListBindingCandidates({ id: cfg.id })),
  });
  const view = draft ?? cfg;
  const changed = Boolean(draft && draftChanged(cfg, draft));
  const currentRoute = routes.data?.find((item) => item.id === view.routingPolicyId);
  const currentDNS = dns.data?.find((item) => item.id === view.dnsPolicyId);
  async function save() {
    if (!draft || busy) return false;
    setError(undefined);
    setBusy(true);
    const request = { definition: draft, expectedRevision: draft.revision };
    try {
      try {
        await read(ConfigService.Update(request));
      } catch (err) {
        if (!(err instanceof ServiceError) || err.problem?.code !== 'CONFIRMATION_REQUIRED') throw err;
        const impact = await read(ConfigService.PreviewImpact(request));
        const proceed = await new Promise<boolean>((resolve) => modal.confirm({
          title: '确认配置影响', zIndex: 1150, okText: '确认保存', onOk: () => resolve(true), onCancel: () => resolve(false),
          content: <div className="editor-grid"><p>撤销 {impact.removedTargets?.length ?? 0} 个目标，{impact.missingBindings?.length ?? 0} 条绑定将缺失。</p><ScopeTags items={impact.removedTargets ?? []} /></div>,
        }));
        if (!proceed) return false;
        await read(ConfigService.ConfirmImpact({ token: impact.token }));
      }
      setDraft(undefined);
      await client.invalidateQueries();
      return true;
    } catch (err) {
      setError(err);
      return false;
    } finally { setBusy(false); }
  }
  useDraftGuard(changed, save, () => setDraft(undefined));
  const bindingOptions = (candidates.data ?? []).map((ref) => {
    const option = proxies.data?.find((row) => row.key === refKey(ref));
    return option ?? { key: refKey(ref), value: ref, label: ref.id };
  });
  function bindingEditor(kind: 'routingBindings' | 'dnsBindings', items: { id: string; name: string }[]) {
    const saved = view[kind] ?? [];
    return <div className="editor-grid">
      {candidates.isError && <Alert showIcon type="error" title={failureMessage(candidates.error)} />}
      {!items.length && <span className="muted">暂无出口需求。</span>}
      {items.map((item) => {
        const attached = saved.find((binding) => binding.requirementId === item.id);
        const option = attached && bindingOptions.find((binding) => binding.key === refKey(attached.outbound));
        const apply = (ref?: Ref) => {
          const updated: Binding[] = saved.filter((binding) => binding.requirementId !== item.id);
          if (ref) updated.push({ requirementId: item.id, outbound: ref });
          setDraft({ ...view, [kind]: updated });
        };
        return <div className="editor-row" key={item.id}>
          <span>{item.name}</span>
          {option ? <Tag>{option.label}</Tag> : <Tag color="warning">{attached ? '出口缺失' : '未绑定'}</Tag>}
          {draft && <Space>
            <Button size="small" loading={candidates.isFetching} disabled={candidates.isError} onClick={() => wb.drawer('选择出口', <ResourcePicker options={bindingOptions} selected={option ? [option.key] : []}
              onPick={apply} onClose={wb.closeDrawer} />)}>选择出口</Button>
            {attached && <Button size="small" onClick={() => apply()}>清除</Button>}
          </Space>}
        </div>;
      })}
    </div>;
  }
  return <section className="page-grid">
    <div className="detail-header">
      <Button icon={<ArrowLeftOutlined />} onClick={onClose}>返回</Button>
      <h1>{view.name}</h1>
      <Tag color={draft ? 'processing' : undefined}>{draft ? '编辑中' : '已保存'}</Tag>
      <div className="detail-actions">
        {changed && <span className="muted">有未保存更改</span>}
        {!draft ? <Button onClick={() => setDraft(cfg)}>编辑配置</Button> : <Space>
          <Button onClick={() => wb.guard(() => setDraft(undefined))}>取消编辑</Button>
          <Button type="primary" loading={busy} disabled={!changed} onClick={() => void save()}>保存配置</Button>
        </Space>}
      </div>
    </div>
    {error != null && <Alert showIcon type="error" title={failureMessage(error)} />}
    <Tabs activeKey={tab} onChange={setTab} animated={false} items={[
      { key: 'overview', label: <><InfoCircleOutlined /> 概览</>, children: <div className="overview-grid">
        <div className="form-card">
          {draft && <Field label="配置名称"><Input value={view.name} onChange={(e) => setDraft({ ...view, name: e.target.value })} /></Field>}
          <Descriptions column={1} items={[
            { key: 'scope', label: '有效资源', children: (scope.data?.Nodes?.length ?? 0) + ' 个节点 · ' + (scope.data?.Groups?.length ?? 0) + ' 个组' },
            { key: 'route', label: '分流策略', children: currentRoute?.name ?? '未选择' },
            { key: 'dns', label: 'DNS 策略', children: currentDNS?.name ?? '目标原生默认' },
          ]} />
        </div>
        <div className="form-card">{(cfg.targets ?? []).length ? (cfg.targets ?? []).map((target) => <TargetBadge key={target.id} target={target} />) : <span className="muted">暂无目标</span>}</div>
      </div> },
      { key: 'resources', label: <><ApiOutlined /> 代理资源与私有组</>, children: <div className="editor-grid">
        <strong>显式配置范围</strong>
        {draft ? <ProxyMembers label="添加范围资源" members={view.scope ?? []} options={(proxies.data ?? []).filter((row) => row.value.kind !== 'builtin')}
          onChange={(members) => setDraft({ ...view, scope: members })} /> : <ScopeTags items={(view.scope ?? []).map((ref) => proxies.data?.find((v) => v.key === refKey(ref))?.label ?? ref.id)} />}
        <GroupsPage owner={cfg.id} />
      </div> },
      { key: 'route', label: <><ControlOutlined /> 分流策略与绑定</>, children: <div className="editor-grid">
        {draft && <Field label="分流策略"><Select allowClear value={view.routingPolicyId} options={(routes.data ?? []).map((p) => ({ value: p.id, label: p.name }))}
          onChange={(routingPolicyId) => setDraft({ ...view, routingPolicyId })} /></Field>}
        {!draft && <strong>{currentRoute?.name ?? '尚未选择分流策略'}</strong>}
        {bindingEditor('routingBindings', currentRoute?.classifications ?? [])}
      </div> },
      { key: 'dns', label: <><GlobalOutlined /> DNS 策略与绑定</>, children: <div className="editor-grid">
        {draft && <Field label="DNS 策略"><Select allowClear placeholder="目标原生默认" value={view.dnsPolicyId} options={(dns.data ?? []).map((p) => ({ value: p.id, label: p.name }))}
          onChange={(dnsPolicyId) => setDraft({ ...view, dnsPolicyId })} /></Field>}
        {!draft && <strong>{currentDNS?.name ?? '目标原生默认'}</strong>}
        {bindingEditor('dnsBindings', currentDNS?.requirements ?? [])}
      </div> },
      { key: 'targets', label: <><ProfileOutlined /> 三目标产物与交付</>, children: <div className="editor-grid">
        {draft && <Field label="目标格式"><Checkbox.Group value={(view.targets ?? []).map((target) => target.format)}
          onChange={(selected) => {
            const targets = selected.map((format) => view.targets?.find((t) => t.format === format) ?? cfg.targets?.find((t) => t.format === format) ?? { id: '', format });
            setDraft({ ...view, targets });
          }} options={Object.entries(formats).map(([value, label]) => ({ value, label }))} /></Field>}
        <DataState empty={(cfg.targets ?? []).length === 0} text="尚未添加目标产物" subtext="编辑配置以选择并交付目标格式。">
          {(cfg.targets ?? []).map((target) => <TargetDelivery key={target.id} target={target} />)}
        </DataState>
        {draft && <ConnectionSelection config={view} nodeIDs={scope.data?.Nodes ?? []} onChange={setDraft} />}
      </div> },
      { key: 'diagnostics', label: <><WarningOutlined /> 诊断</>, children: <Diagnostics subjectId={cfg.id} /> },
    ]} />
  </section>;
}

function ConnectionSelection({ config, nodeIDs, onChange }: { config: Configuration; nodeIDs: string[]; onChange: (value: Configuration) => void }) {
  const [target, setTarget] = useState<string>();
  const [node, setNode] = useState<string>();
  const proxies = useProxyChoices(config.id);
  const data = useQuery({ queryKey: ['sources', 'node', node], enabled: Boolean(node), queryFn: () => read(SourceService.GetNode({ id: node! })) });
  const selections = config.connectionPreferences ?? [];
  const current = selections.find((p) => p.targetId === target && p.nodeId === node);
  return <div className="form-card">
    <strong>目标连接选择</strong>
    <div className="field-columns">
      <Field label="目标"><Select value={target} onChange={setTarget} options={(config.targets ?? []).filter((t) => t.id).map((t) => ({ value: t.id, label: formats[t.format] }))} /></Field>
      <Field label="节点"><Select showSearch optionFilterProp="label" value={node} onChange={setNode}
        options={nodeIDs.map((id) => ({ value: id, label: proxies.data?.find((p) => p.value.kind === 'node' && p.value.id === id)?.label ?? id }))} /></Field>
    </div>
    <Field label="定义"><Select allowClear placeholder="自动" value={current?.definitionId} disabled={!target || !node}
      options={(data.data?.definitions ?? []).map((item) => ({ value: item.id, label: item.name + ' · ' + item.protocol }))}
      onChange={(id) => {
        if (!target || !node) return;
        const next = selections.filter((p) => p.targetId !== target || p.nodeId !== node);
        if (id) next.push({ targetId: target, nodeId: node, definitionId: id });
        onChange({ ...config, connectionPreferences: next });
      }} /></Field>
  </div>;
}
