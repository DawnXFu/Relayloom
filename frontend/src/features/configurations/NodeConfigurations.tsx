import { useEffect, useMemo, useState } from 'react';
import { Alert, App, Button, Checkbox, Input, Radio, Space, Tabs, Tag } from 'antd';
import {
  ApiOutlined, ArrowLeftOutlined, ArrowRightOutlined, CloudOutlined, ControlOutlined, CopyOutlined,
  DeleteOutlined, GlobalOutlined, ImportOutlined, ProfileOutlined, ReloadOutlined,
} from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ConfigService } from '../../bindings/relayloom/internal/desktop';
import type { Configuration, Ref, Target } from '../../bindings/relayloom/internal/domain/resources/models';
import { failureMessage, fieldIssueText, read, ServiceError } from '../../shared/api';
import { EntityCard, IconAction } from '../../shared/CardList';
import { refKind, useConfigurations } from '../../shared/catalog';
import { t } from '../../shared/i18nCore';
import { PageHeader } from '../../shared/PageHeader';
import { draftChanged, targetStatus } from '../../shared/presentation';
import { ConfirmCardModal, DataState, DetailModal, Field, ScopeTags, useAction, useDraftGuard, useWorkbench } from '../../shared/workbench';
import type { ConfirmCard } from '../../shared/workbench';
import { ConfigDnsTab } from './ConfigDnsTab';
import { ConfigGroupsTab } from './ConfigGroupsTab';
import { createEmptyConfig, refToKey } from './configHelpers';
import type { ConfigPreset } from './configHelpers';
import { ConfigurationImportModal } from './ConfigImports';
import { ConfigRoutingTab } from './ConfigRoutingTab';
import { ConfigSourcesTab } from './ConfigSourcesTab';
import type { ResourceAction } from './ConfigSourcesTab';
import { ConfigTargetsTab } from './ConfigTargetsTab';
import { TargetBadgeFormats } from './targetFormats';

export function NodeConfigurations() {
  const data = useConfigurations();
  const [opened, setOpened] = useState(() => sessionStorage.getItem('relayloom.config.opened') ?? '');
  const [search, setSearch] = useState(() => sessionStorage.getItem('relayloom.config.search') ?? '');
  const [create, setCreate] = useState(false);
  const [importing, setImporting] = useState(false);
  const [importNotice, setImportNotice] = useState<{ id: string; summary: string; issues: string[] }>();
  const [copy, setCopy] = useState<Configuration>();
  const [removing, setRemoving] = useState<ConfirmCard>();
  const query = useQueryClient();
  const wb = useWorkbench();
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

  function remove(cfg: Configuration) {
    setRemoving({
        title: t('cfg.config.delete.title'),
        subject: cfg.name,
        description: t('cfg.config.delete.description'),
        detail: <>
          <div><strong>{t('cfg.config.delete.removed')}</strong></div>
          <ScopeTags items={(cfg.targets ?? []).map((target) => TargetBadgeFormats[target.format] ?? target.format)} />
        </>,
        confirmText: t('cfg.config.delete.confirm'),
        onConfirm: async () => {
          await read(ConfigService.DeleteConfiguration({ configId: cfg.id, expectedRevision: cfg.revision, confirmed: true }));
          if (opened === cfg.id) open('');
          await query.invalidateQueries();
        },
    });
  }

  if (selected) return <ConfigDetail key={selected.id} cfg={selected} onClose={() => wb.guard(() => open(''))}
    importNotice={importNotice?.id === selected.id ? importNotice : undefined} clearNotice={() => setImportNotice(undefined)} />;

  return <section className="page-grid">
    <PageHeader title={t('nav.configurations')} actions={<Space wrap>
      <Button onClick={() => wb.guard(() => setCreate(true))}>{t('cfg.config.create')}</Button>
      <Button type="primary" icon={<ImportOutlined />} onClick={() => wb.guard(() => setImporting(true))}>{t('cfg.import.action')}</Button>
    </Space>} />
    {((data.data?.length ?? 0) > 0 || search) && <Input.Search className="search-box" aria-label={t('cfg.config.search')} placeholder={t('cfg.config.search')} value={search} onChange={(e) => {
      setSearch(e.target.value); sessionStorage.setItem('relayloom.config.search', e.target.value);
    }} />}
    <DataState error={data.error} loading={data.isPending} empty={!rows.length}
      text={search ? t('cfg.config.empty.search') : t('cfg.config.empty.none')}
      subtext={search ? t('cfg.config.empty.searchHint') : t('cfg.config.empty.hint')}
      action={!search ? <Button type="primary" onClick={() => wb.guard(() => setImporting(true))}>{t('cfg.import.action')}</Button> : undefined}>
      <div className="card-list">
        {rows.map((cfg) => <EntityCard key={cfg.id}
          title={cfg.name}
          count={cfg.scope?.length ?? 0}
          meta={<>
            <span>{t('cfg.config.meta.rules', { count: cfg.routing?.rules?.length ?? 0 })}</span><span>·</span>
            <span>{t('cfg.config.meta.groups', { count: cfg.groups?.length ?? 0 })}</span><span>·</span>
            <span>{t('cfg.config.meta.dns', { name: cfg.dns?.enabled ? t('cfg.config.dns.custom') : t('cfg.config.dns.nativeDefault') })}</span>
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

    {importing && <ConfigurationImportModal close={() => setImporting(false)} onImported={(config, summary, issues) => {
      setImporting(false);
      query.setQueryData<Configuration[]>(['configurations'], (current) => [...(current ?? []), config]);
      setImportNotice({ id: config.id, summary, issues });
      open(config.id);
      void query.invalidateQueries();
    }} />}

    {create && <DetailModal title={t('cfg.config.create')} initial={{ name: '', preset: 'standard' as ConfigPreset, formats: ['mihomo', 'singbox'] as string[] }} close={() => setCreate(false)}
      save={async (value) => {
        const cfg = await read(ConfigService.Create({ definition: createEmptyConfig(value.name.trim(), value.formats, value.preset) }));
        await query.invalidateQueries();
        open(cfg.id);
      }}>{(value, set) => <>
      <Field label={t('cfg.config.field.displayName')}><Input value={value.name} onChange={(e) => set({ ...value, name: e.target.value })} /></Field>
      <Field label={t('cfg.config.field.preset')}>
        <Radio.Group value={value.preset} onChange={(e) => set({ ...value, preset: e.target.value as ConfigPreset })}>
          <Radio value="standard">{t('cfg.config.preset.standard')}</Radio>
          <Radio value="blank">{t('cfg.config.preset.blank')}</Radio>
        </Radio.Group>
      </Field>
      <Field label={t('cfg.config.field.formats')}><Checkbox.Group value={value.formats} options={Object.entries(TargetBadgeFormats).map(([format, label]) => ({ value: format, label }))}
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
  return <Tag color={data.isError ? 'error' : status.color}>{TargetBadgeFormats[target.format] ?? target.format} · {data.isError ? t('cfg.target.readFailed') : status.text}</Tag>;
}

function ConfigDetail({ cfg, onClose, importNotice, clearNotice }: {
  cfg: Configuration;
  onClose: () => void;
  importNotice?: { summary: string; issues: string[] };
  clearNotice: () => void;
}) {
  const { modal } = App.useApp();
  const [draft, setDraft] = useState<Configuration>();
  const [tab, setTab] = useState('routing');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [resourceConfirmation, setResourceConfirmation] = useState<ConfirmCard>();
  const client = useQueryClient();
  const wb = useWorkbench();
  const action = useAction();
  const tree = useQuery({ queryKey: ['configurations', 'tree', cfg.id],
    queryFn: () => read(ConfigService.GetConfigurationTree({ configId: cfg.id })),
  });
  const allNodes = useMemo(() => (tree.data?.sources ?? []).flatMap((item) => item.nodes ?? []), [tree.data]);

  const view = draft ?? cfg;
  const changed = Boolean(draft && draftChanged(cfg, draft));

  const scopeNodes = useMemo(() => {
    const seen = new Set<string>();
    const nodes = new Map(allNodes.filter((node) => !node.missing).map((node) => [node.id, node]));
    const sources = new Map((tree.data?.sources ?? []).filter((source) => !source.missing).map((source) => [source.id, source]));
    const groups = new Map((view.groups ?? []).map((group) => [group.id, group]));
    const invalids = new Set((tree.data?.members ?? []).filter((edge) => edge.invalidatedAt)
      .map((edge) => `${edge.groupId}/${refToKey(edge.target)}`));
    const result: { id: string; name: string }[] = [];
    function visit(ref: Ref) {
      const key = refToKey(ref);
      if (seen.has(key)) return;
      seen.add(key);
      if (ref.kind === 'source') {
        for (const node of sources.get(ref.id)?.nodes ?? []) visit({ kind: 'node', id: node.id });
      } else if (ref.kind === 'node') {
        const node = nodes.get(ref.id);
        if (node) result.push(node);
      } else if (ref.kind === 'group') {
        for (const member of groups.get(ref.id)?.members ?? []) {
          if (!invalids.has(`${ref.id}/${refToKey(member)}`)) visit(member);
        }
      }
    }
    for (const ref of view.scope ?? []) visit(ref);
    for (const group of view.groups ?? []) visit({ kind: 'group', id: group.id });
    return result;
  }, [view.scope, view.groups, allNodes, tree.data]);

  async function refresh() {
    await client.invalidateQueries();
  }

  function labelFor(ref: Ref) {
    switch (ref.kind) {
      case 'group': return cfg.groups?.find((group) => group.id === ref.id)?.name ?? refKind(ref.kind);
      case 'routing_rule': return cfg.routing.rules?.find((rule) => rule.id === ref.id)?.name ?? t('cfg.routing.rulesTitle');
      case 'dns_resolver': return cfg.dns.resolvers?.find((item) => item.id === ref.id)?.name ?? t('cfg.dns.resolversTitle');
      default: return refKind(ref.kind);
    }
  }

  const onResourceAction: ResourceAction = (kind, resource, name) => {
    const deleting = kind === 'delete-resource';
    const takingOver = kind === 'take-over';
    function confirm(detail?: React.ReactNode) {
      setResourceConfirmation({ title: t(deleting ? 'common.delete' : takingOver ? 'cfg.owned.takeOver' : 'cfg.owned.restore'),
        subject: name, tone: deleting ? 'danger' : 'warning',
        description: t(deleting ? 'cfg.owned.deleteDescription' : takingOver ? 'cfg.owned.takeOverDescription' : 'cfg.owned.restoreDescription'),
        detail,
        onConfirm: async () => {
          await read(ConfigService.ApplyConfigurationChange({ configId: cfg.id, expectedRevision: cfg.revision,
            kind, resource, confirmed: true }));
          await refresh();
        },
      });
    }
    if (!deleting) { confirm(); return; }
    action.run(async () => {
      const impact = await read(ConfigService.GetDeleteImpact({ configId: cfg.id, resource }));
      confirm(<>
        <div>{t('cfg.owned.deleteImpact', { dependents: impact.dependents?.length ?? 0, targets: impact.targetIds?.length ?? 0 })}</div>
        <ScopeTags items={(impact.dependents ?? []).map(labelFor)} />
      </>);
    });
  };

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
      await refresh();
      return true;
    } catch (err) {
      setError(err);
      return false;
    } finally { setBusy(false); }
  }

  useDraftGuard(changed, save, () => setDraft(undefined));

  return <section className="page-grid">
    <div className="detail-header">
      <Button icon={<ArrowLeftOutlined />} onClick={onClose}>{t('common.back')}</Button>
      <Input className="detail-name-input" value={view.name} aria-label={t('cfg.config.field.name')}
        onChange={(e) => setDraft({ ...view, name: e.target.value })} />
      <Tag color={changed ? 'processing' : undefined}>{changed ? t('cfg.config.status.unsaved') : t('cfg.config.status.saved')}</Tag>
      <div className="detail-actions">
        {tree.data?.remote && <Button icon={<ReloadOutlined />} loading={action.busy} disabled={changed || busy}
          onClick={() => action.run(async () => { await read(ConfigService.RefreshConfiguration({ configId: cfg.id })); })}>{t('cfg.owned.refreshConfig')}</Button>}
        {changed && <Space>
          <Button disabled={busy} onClick={() => wb.guard(() => setDraft(undefined))}>{t('settings.actions.discard')}</Button>
          <Button type="primary" loading={busy} onClick={() => void save()}>{t('cfg.config.action.save')}</Button>
        </Space>}
      </div>
    </div>
    {action.notice}
    {importNotice && <Alert showIcon closable type={importNotice.issues.length ? 'info' : 'success'} onClose={clearNotice}
      title={importNotice.summary} description={importNotice.issues.length > 0 ? <ul>{importNotice.issues.map((issue, index) => <li key={index}>{issue}</li>)}</ul> : undefined} />}
    {error != null && <Alert showIcon type="error" title={failureMessage(error)}
      description={error instanceof ServiceError && error.problem?.fieldIssues?.map((issue) => `${issue.path} · ${fieldIssueText(issue)}`).join(t('workbench.fieldIssueSeparator'))} />}
    <DataState loading={tree.isPending} error={tree.error}>
      {tree.data && <Tabs activeKey={tab} onChange={setTab} animated={false} items={[
      {
        key: 'routing',
        label: <><ControlOutlined /> {t('cfg.config.tab.route')}</>,
        children: <ConfigRoutingTab config={view} tree={tree.data} dirty={changed} scopeNodes={scopeNodes} onChange={setDraft}
          onSaved={refresh} onResourceAction={onResourceAction} />,
      },
      {
        key: 'sources',
        label: <><CloudOutlined /> {t('cfg.owned.sources')}</>,
        children: <ConfigSourcesTab config={cfg} tree={tree.data} disabled={changed || action.busy} onSaved={refresh} onResourceAction={onResourceAction} />,
      },
      {
        key: 'groups',
        label: <><ApiOutlined /> {t('cfg.config.tab.groups')}</>,
        children: <ConfigGroupsTab config={view} saved={cfg} tree={tree.data} dirty={changed} allNodes={allNodes} onChange={setDraft}
          onSaved={refresh} onResourceAction={onResourceAction} />,
      },
      {
        key: 'dns',
        label: <><GlobalOutlined /> {t('cfg.config.tab.dns')}</>,
        children: <ConfigDnsTab config={view} tree={tree.data} dirty={changed} scopeNodes={scopeNodes} onSaved={refresh} />,
      },
      {
        key: 'targets',
        label: <><ProfileOutlined /> {t('cfg.config.tab.targets')}</>,
        children: <ConfigTargetsTab saved={cfg} view={view} onChange={setDraft} />,
      },
    ]} />}
    </DataState>
    <ConfirmCardModal card={resourceConfirmation} close={() => setResourceConfirmation(undefined)} />
  </section>;
}
