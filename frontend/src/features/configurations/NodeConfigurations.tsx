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
import { t } from '../../shared/i18nCore';
import { refKey, useConfigurations, useDNSPolicies, useMissingLabels, useProxyChoices, useResourceNames, useRoutingPolicies } from '../../shared/catalog';
import { PageHeader } from '../../shared/PageHeader';
import { draftChanged, missingReferenceLabel, targetStatus } from '../../shared/presentation';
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
  const tombstones = useMissingLabels().data;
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
  const routeName = (cfg: Configuration) => {
    if (!cfg.routingPolicyId) return t('cfg.config.routing.none');
    return routes.data?.find((item) => item.id === cfg.routingPolicyId)?.name ??
      missingReferenceLabel('routing_policy', tombstones?.get(cfg.routingPolicyId));
  };
  const dnsName = (cfg: Configuration) => {
    if (!cfg.dnsPolicyId) return t('cfg.config.dns.nativeDefault');
    return dns.data?.find((item) => item.id === cfg.dnsPolicyId)?.name ??
      missingReferenceLabel('dns_policy', tombstones?.get(cfg.dnsPolicyId));
  };
  function remove(cfg: Configuration) {
    action.run(async () => {
      const impact = await read(ConfigService.PreviewDelete({ id: cfg.id, expectedRevision: cfg.revision }));
      setRemoving({
        title: t('cfg.config.delete.title'),
        subject: cfg.name,
        description: t('cfg.config.delete.description'),
        detail: <>
          <div><strong>{t('cfg.config.delete.removed')}</strong></div>
          <ScopeTags items={impact.removedTargets ?? []} />
          {Boolean(impact.dependents?.length) && <>
            <div><strong>{t('cfg.config.delete.dependents')}</strong></div>
            <ScopeTags items={(impact.dependents ?? []).map((id) => names.get(id) ?? missingReferenceLabel(undefined, tombstones?.get(id)))} />
          </>}
        </>,
        confirmText: t('cfg.config.delete.confirm'),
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
    <PageHeader title={t('nav.configurations')} actions={<Button type="primary" onClick={() => wb.guard(() => setCreate(true))}>{t('cfg.config.create')}</Button>} />
    {((data.data?.length ?? 0) > 0 || search) && <Input.Search className="search-box" aria-label={t('cfg.config.search')} placeholder={t('cfg.config.search')} value={search} onChange={(e) => {
      setSearch(e.target.value); sessionStorage.setItem('relayloom.config.search', e.target.value);
    }} />}
    {action.notice}
    <DataState error={data.error} loading={data.isPending} empty={!rows.length}
      text={search ? t('cfg.config.empty.search') : t('cfg.config.empty.none')}
      subtext={search ? t('cfg.config.empty.searchHint') : t('cfg.config.empty.hint')}
      action={!search ? <Button type="primary" onClick={() => wb.guard(() => setCreate(true))}>{t('cfg.config.create')}</Button> : undefined}>
      <div className="card-list">
        {rows.map((cfg) => <EntityCard key={cfg.id}
          title={cfg.name}
          count={cfg.scope?.length ?? 0}
          meta={<>
            <span>{t('cfg.config.meta.routing', { name: routeName(cfg) })}</span><span>·</span>
            <span>{t('cfg.config.meta.dns', { name: dnsName(cfg) })}</span>
            {(cfg.targets ?? []).length > 0 && <><span>·</span><Space size={4} wrap>{(cfg.targets ?? []).map((target) => <TargetBadge key={target.id} target={target} />)}</Space></>}
          </>}
          actions={<>
            <IconAction title={t('cfg.config.action.open')} icon={<ArrowRightOutlined />} onClick={() => wb.guard(() => open(cfg.id))} />
            <IconAction title={t('cfg.config.action.copy')} icon={<CopyOutlined />} onClick={() => wb.guard(() => setCopy(cfg))} />
            <IconAction title={t('common.delete')} danger icon={<DeleteOutlined />} onClick={() => wb.guard(() => remove(cfg))} />
          </>}
          onOpen={() => wb.guard(() => open(cfg.id))} />)}
      </div>
    </DataState>
    {create && <DetailModal title={t('cfg.config.create')} initial={{ name: '', formats: [] as string[] }} close={() => setCreate(false)}
      save={async (value) => {
        const cfg = await read(ConfigService.Create({ definition: { ...emptyConfig, name: value.name, targets: value.formats.map((format) => ({ id: '', format })) } }));
        await query.invalidateQueries();
        open(cfg.id);
      }}>{(value, set) => <>
      <Field label={t('cfg.config.field.displayName')}><Input value={value.name} onChange={(e) => set({ ...value, name: e.target.value })} /></Field>
      <Field label={t('cfg.config.field.formats')}><Checkbox.Group value={value.formats} options={Object.entries(formats).map(([format, label]) => ({ value: format, label }))}
        onChange={(selectedFormats) => set({ ...value, formats: selectedFormats })} /></Field>
    </>}</DetailModal>}
    {copy && <DetailModal title={t('cfg.config.copy.title')} initial={t('cfg.config.copy.defaultName', { name: copy.name })} close={() => setCopy(undefined)} save={async (name) => {
      const cfg = await read(ConfigService.Copy({ id: copy.id, expectedRevision: copy.revision, name }));
      await query.invalidateQueries();
      open(cfg.id);
    }}>{(name, set) => <Field label={t('cfg.config.field.displayName')}><Input value={name} onChange={(e) => set(e.target.value)} /></Field>}</DetailModal>}
    <ConfirmCardModal card={removing} close={() => setRemoving(undefined)} />
  </section>;
}

function useArtifact(id: string) {
  return useQuery({ queryKey: ['artifact', id], queryFn: () => read(ConfigService.GetArtifactStatus({ id })) });
}

function TargetBadge({ target }: { target: Target }) {
  const data = useArtifact(target.id);
  const status = targetStatus(data.data?.state);
  return <Tag color={data.isError ? 'error' : status.color}>{formats[target.format] ?? target.format} · {data.isError ? t('cfg.target.readFailed') : status.text}</Tag>;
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
  const tombstones = useMissingLabels().data;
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
          title: t('cfg.config.confirm.title'), zIndex: 1150, okText: t('cfg.config.confirm.save'), onOk: () => resolve(true), onCancel: () => resolve(false),
          content: <div className="editor-grid"><p>{t('cfg.config.confirm.impact', { targets: impact.removedTargets?.length ?? 0, bindings: impact.missingBindings?.length ?? 0 })}</p><ScopeTags items={impact.removedTargets ?? []} /></div>,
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
    return option ?? { key: refKey(ref), value: ref, label: missingReferenceLabel(ref.kind, tombstones?.get(ref.id)) };
  });
  function bindingEditor(kind: 'routingBindings' | 'dnsBindings', items: { id: string; name: string }[]) {
    const saved = view[kind] ?? [];
    return <div className="editor-grid">
      {candidates.isError && <Alert showIcon type="error" title={failureMessage(candidates.error)} />}
      {!items.length && <span className="muted">{t('cfg.config.binding.empty')}</span>}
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
          {option ? <Tag>{option.label}</Tag> : <Tag color="warning">{attached ? t('cfg.config.binding.missing') : t('cfg.config.binding.unbound')}</Tag>}
          {draft && <Space>
            <Button size="small" loading={candidates.isFetching} disabled={candidates.isError} onClick={() => wb.drawer(t('cfg.config.binding.pick'), <ResourcePicker options={bindingOptions} selected={option ? [option.key] : []}
              onPick={apply} onClose={wb.closeDrawer} />)}>{t('cfg.config.binding.pick')}</Button>
            {attached && <Button size="small" onClick={() => apply()}>{t('cfg.config.binding.clear')}</Button>}
          </Space>}
        </div>;
      })}
    </div>;
  }
  return <section className="page-grid">
    <div className="detail-header">
      <Button icon={<ArrowLeftOutlined />} onClick={onClose}>{t('common.back')}</Button>
      <h1>{view.name}</h1>
      <Tag color={draft ? 'processing' : undefined}>{draft ? t('cfg.config.status.editing') : t('cfg.config.status.saved')}</Tag>
      <div className="detail-actions">
        {changed && <span className="muted">{t('cfg.config.status.unsaved')}</span>}
        {!draft ? <Button onClick={() => setDraft(cfg)}>{t('cfg.config.action.edit')}</Button> : <Space>
          <Button onClick={() => wb.guard(() => setDraft(undefined))}>{t('cfg.config.action.cancelEdit')}</Button>
          <Button type="primary" loading={busy} disabled={!changed} onClick={() => void save()}>{t('cfg.config.action.save')}</Button>
        </Space>}
      </div>
    </div>
    {error != null && <Alert showIcon type="error" title={failureMessage(error)} />}
    <Tabs activeKey={tab} onChange={setTab} animated={false} items={[
      { key: 'overview', label: <><InfoCircleOutlined /> {t('cfg.config.tab.overview')}</>, children: <div className="overview-grid">
        <div className="form-card">
          {draft && <Field label={t('cfg.config.field.name')}><Input value={view.name} onChange={(e) => setDraft({ ...view, name: e.target.value })} /></Field>}
          <Descriptions column={1} items={[
            { key: 'scope', label: t('cfg.config.field.scope'), children: t('cfg.config.scope.summary', { nodes: scope.data?.Nodes?.length ?? 0, groups: scope.data?.Groups?.length ?? 0 }) },
            { key: 'route', label: t('cfg.config.field.routing'), children: currentRoute?.name ?? t('cfg.config.routing.none') },
            { key: 'dns', label: t('cfg.config.field.dns'), children: currentDNS?.name ?? t('cfg.config.dns.nativeDefault') },
          ]} />
        </div>
        <div className="form-card">{(cfg.targets ?? []).length ? (cfg.targets ?? []).map((target) => <TargetBadge key={target.id} target={target} />) : <span className="muted">{t('cfg.config.targets.empty')}</span>}</div>
      </div> },
      { key: 'resources', label: <><ApiOutlined /> {t('cfg.config.tab.resources')}</>, children: <div className="editor-grid">
        <strong>{t('cfg.config.scope.title')}</strong>
        {draft ? <ProxyMembers label={t('cfg.config.scope.add')} members={view.scope ?? []} options={(proxies.data ?? []).filter((row) => row.value.kind !== 'builtin')}
          onChange={(members) => setDraft({ ...view, scope: members })} /> : <ScopeTags items={(view.scope ?? []).map((ref) => proxies.data?.find((v) => v.key === refKey(ref))?.label ?? missingReferenceLabel(ref.kind, tombstones?.get(ref.id)))} />}
        <GroupsPage owner={cfg.id} />
      </div> },
      { key: 'route', label: <><ControlOutlined /> {t('cfg.config.tab.route')}</>, children: <div className="editor-grid">
        {draft && <Field label={t('cfg.config.field.routing')}><Select allowClear value={view.routingPolicyId} options={(routes.data ?? []).map((p) => ({ value: p.id, label: p.name }))}
          onChange={(routingPolicyId) => setDraft({ ...view, routingPolicyId })} /></Field>}
        {!draft && <strong>{currentRoute?.name ?? t('cfg.config.routing.unset')}</strong>}
        {bindingEditor('routingBindings', currentRoute?.classifications ?? [])}
      </div> },
      { key: 'dns', label: <><GlobalOutlined /> {t('cfg.config.tab.dns')}</>, children: <div className="editor-grid">
        {draft && <Field label={t('cfg.config.field.dns')}><Select allowClear placeholder={t('cfg.config.dns.nativeDefault')} value={view.dnsPolicyId} options={(dns.data ?? []).map((p) => ({ value: p.id, label: p.name }))}
          onChange={(dnsPolicyId) => setDraft({ ...view, dnsPolicyId })} /></Field>}
        {!draft && <strong>{currentDNS?.name ?? t('cfg.config.dns.nativeDefault')}</strong>}
        {bindingEditor('dnsBindings', currentDNS?.requirements ?? [])}
      </div> },
      { key: 'targets', label: <><ProfileOutlined /> {t('cfg.config.tab.targets')}</>, children: <div className="editor-grid">
        {draft && <Field label={t('cfg.config.field.formats')}><Checkbox.Group value={(view.targets ?? []).map((target) => target.format)}
          onChange={(selected) => {
            const targets = selected.map((format) => view.targets?.find((t) => t.format === format) ?? cfg.targets?.find((t) => t.format === format) ?? { id: '', format });
            setDraft({ ...view, targets });
          }} options={Object.entries(formats).map(([value, label]) => ({ value, label }))} /></Field>}
        <DataState empty={(cfg.targets ?? []).length === 0} text={t('cfg.config.targets.none')} subtext={t('cfg.config.targets.noneHint')}>
          {(cfg.targets ?? []).map((target) => <TargetDelivery key={target.id} target={target} />)}
        </DataState>
        {draft && <ConnectionSelection config={view} nodeIDs={scope.data?.Nodes ?? []} onChange={setDraft} />}
      </div> },
      { key: 'diagnostics', label: <><WarningOutlined /> {t('cfg.config.tab.diagnostics')}</>, children: <Diagnostics subjectId={cfg.id} /> },
    ]} />
  </section>;
}

function ConnectionSelection({ config, nodeIDs, onChange }: { config: Configuration; nodeIDs: string[]; onChange: (value: Configuration) => void }) {
  const [target, setTarget] = useState<string>();
  const [node, setNode] = useState<string>();
  const proxies = useProxyChoices(config.id);
  const tombstones = useMissingLabels().data;
  const data = useQuery({ queryKey: ['sources', 'node', node], enabled: Boolean(node), queryFn: () => read(SourceService.GetNode({ id: node! })) });
  const selections = config.connectionPreferences ?? [];
  const current = selections.find((p) => p.targetId === target && p.nodeId === node);
  return <div className="form-card">
    <strong>{t('cfg.config.connection.title')}</strong>
    <div className="field-columns">
      <Field label={t('cfg.config.connection.target')}><Select value={target} onChange={setTarget} options={(config.targets ?? []).filter((t) => t.id).map((t) => ({ value: t.id, label: formats[t.format] }))} /></Field>
      <Field label={t('cfg.config.connection.node')}><Select showSearch optionFilterProp="label" value={node} onChange={setNode}
        options={nodeIDs.map((id) => ({ value: id, label: proxies.data?.find((p) => p.value.kind === 'node' && p.value.id === id)?.label ?? missingReferenceLabel('node', tombstones?.get(id)) }))} /></Field>
    </div>
    <Field label={t('cfg.config.connection.definition')}><Select allowClear placeholder={t('cfg.config.connection.auto')} value={current?.definitionId} disabled={!target || !node}
      options={(data.data?.definitions ?? []).map((item) => ({ value: item.id, label: item.name + ' · ' + item.protocol }))}
      onChange={(id) => {
        if (!target || !node) return;
        const next = selections.filter((p) => p.targetId !== target || p.nodeId !== node);
        if (id) next.push({ targetId: target, nodeId: node, definitionId: id });
        onChange({ ...config, connectionPreferences: next });
      }} /></Field>
  </div>;
}
