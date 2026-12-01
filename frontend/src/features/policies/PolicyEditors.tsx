import { useState } from 'react';
import { Button, Input, Space } from 'antd';
import { CopyOutlined, DeleteOutlined, EditOutlined } from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import { PoliciesService } from '../../bindings/relayloom/internal/desktop';
import type { DNSPolicy, RoutingPolicy } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { EntityCard, IconAction, Pill } from '../../shared/CardList';
import { useDNSPolicies, useMissingLabels, useResourceNames, useRoutingPolicies } from '../../shared/catalog';
import { t } from '../../shared/i18nCore';
import { PageHeader } from '../../shared/PageHeader';
import { missingReferenceLabel, subjectStatus } from '../../shared/presentation';
import { ConfirmCardModal, DataState, DetailModal, Field, ScopeTags, useAction } from '../../shared/workbench';
import type { ConfirmCard } from '../../shared/workbench';
import { SubjectStatusPill, useDiagnostics } from '../diagnostics/Diagnostics';
import { RoutingEditor } from './RoutingEditor';
import { DNSEditor } from './DNSEditor';
import { DNSTemplateModal, RoutingTemplateModal } from './PolicyTemplates';

export function RoutingPage() { return <PolicyPage kind="routing" />; }
export function DNSPage() { return <PolicyPage kind="dns" />; }

/** Kind-specific page copy, resolved per render so a language switch re-labels it. */
function pageWording(kind: 'routing' | 'dns') {
  return kind === 'routing' ? {
    title: t('pol.page.routingTitle'),
    newLabel: t('pol.page.newRouting'),
    searchLabel: t('pol.page.searchRouting'),
    empty: t('pol.page.emptyRouting'),
    noMatch: t('pol.page.noMatchRouting'),
    deleteLabel: t('pol.page.deleteRouting'),
    copyLabel: t('pol.page.copyRouting'),
  } : {
    title: t('pol.page.dnsTitle'),
    newLabel: t('pol.page.newDns'),
    searchLabel: t('pol.page.searchDns'),
    empty: t('pol.page.emptyDns'),
    noMatch: t('pol.page.noMatchDns'),
    deleteLabel: t('pol.page.deleteDns'),
    copyLabel: t('pol.page.copyDns'),
  };
}

function PolicyPage({ kind }: { kind: 'routing' | 'dns' }) {
  const routes = useRoutingPolicies();
  const dns = useDNSPolicies();
  const diagnostics = useDiagnostics();
  const names = useResourceNames();
  const tombstones = useMissingLabels().data;
  const data = kind === 'routing' ? routes : dns;
  const wording = pageWording(kind);
  const [edit, setEdit] = useState<RoutingPolicy | DNSPolicy | 'new'>();
  const [template, setTemplate] = useState(false);
  const [copy, setCopy] = useState<RoutingPolicy | DNSPolicy>();
  const [confirm, setConfirm] = useState<ConfirmCard>();
  const [search, setSearch] = useState('');
  const rows = (data.data ?? []).filter((item) => item.name.toLocaleLowerCase().includes(search.toLocaleLowerCase()));
  const client = useQueryClient();
  const action = useAction();
  function remove(row: RoutingPolicy | DNSPolicy) {
    action.run(async () => {
      const request = { id: row.id, expectedRevision: row.revision };
      const impact = await read(kind === 'routing' ? PoliciesService.PreviewDeleteRouting(request) : PoliciesService.PreviewDeleteDNS(request));
      setConfirm({
        title: wording.deleteLabel,
        subject: row.name,
        description: t('pol.page.deleteDescribe'),
        detail: (impact.dependents ?? []).length > 0
          ? <><strong>{t('pol.page.affectedRefs')}</strong><ScopeTags items={(impact.dependents ?? []).map((id) => names.get(id) ?? missingReferenceLabel(undefined, tombstones?.get(id)))} /></>
          : <span className="muted">{t('pol.page.noDirectRefs')}</span>,
        confirmText: t('pol.action.confirmDelete'),
        onConfirm: async () => {
          if (kind === 'routing') await read(PoliciesService.DeleteRouting({ token: impact.token }));
          else await read(PoliciesService.DeleteDNS({ token: impact.token }));
          await client.invalidateQueries();
        },
      });
    });
  }
  return <section className="page-grid">
    <PageHeader title={wording.title} actions={<Space wrap>
      <Button onClick={() => setTemplate(true)}>{t('pol.page.useTemplate')}</Button>
      <Button type="primary" onClick={() => setEdit('new')}>{wording.newLabel}</Button>
    </Space>} />
    <Input.Search className="search-box" aria-label={wording.searchLabel} placeholder={wording.searchLabel} value={search} onChange={(e) => setSearch(e.target.value)} />
    {action.notice}
    <DataState error={data.error} loading={data.isPending} empty={!rows.length}
      text={search ? wording.noMatch : wording.empty}
      subtext={search ? t('pol.page.tryAnother') : t('pol.page.emptyHint')}
      action={<Space wrap>
        <Button onClick={() => setTemplate(true)}>{t('pol.page.useTemplate')}</Button>
        <Button type="primary" onClick={() => setEdit('new')}>{wording.newLabel}</Button>
      </Space>}>
      <div className="card-list">
        {rows.map((row) => {
          const status = subjectStatus(row.id, diagnostics.data);
          const actions = <>
            <IconAction title={t('pol.action.edit')} icon={<EditOutlined />} onClick={() => setEdit(row)} />
            <IconAction title={t('pol.action.copy')} icon={<CopyOutlined />} onClick={() => setCopy(row)} />
            <IconAction title={t('pol.action.delete')} danger icon={<DeleteOutlined />} onClick={() => remove(row)} />
          </>;
          if ('classifications' in row) {
            const categories = (row.classifications ?? []).filter((item) => !item.isFinal && item.name);
            return <EntityCard key={row.id} title={row.name} count={row.classifications?.length ?? 0} countTitle={t('pol.page.classificationCount')}
              status={<SubjectStatusPill text={status.text} color={status.color} subjectId={row.id} name={row.name} />}
              meta={categories.length
                ? <>{categories.slice(0, 4).map((item) => <Pill key={item.id || item.name}>{item.name}</Pill>)}{categories.length > 4 && <span>{t('pol.page.moreClassifications', { count: categories.length })}</span>}</>
                : <span>{t('pol.page.noClassifications')}</span>}
              actions={actions} />;
          }
          const resolvers = row.resolvers ?? [];
          const matches = row.matches ?? [];
          const requirements = row.requirements ?? [];
          const defaultResolver = resolvers.find((item) => item.id === row.defaultResolverId);
          return <EntityCard key={row.id} title={row.name}
            status={<>
              <SubjectStatusPill text={status.text} color={status.color} subjectId={row.id} name={row.name} />
              <Pill tone="accent">{t('pol.page.resolverCount', { count: resolvers.length })}</Pill>
              <Pill>{t('pol.page.matchCount', { count: matches.length })}</Pill>
            </>}
            meta={<><span>{t('pol.page.defaultResolver', { name: defaultResolver?.name || defaultResolver?.address || t('pol.value.unset') })}</span><span>·</span><span>{t('pol.page.requirementCount', { count: requirements.length })}</span></>}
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
    {copy && <DetailModal title={wording.copyLabel} initial={t('pol.page.copySuffix', { name: copy.name })} close={() => setCopy(undefined)} save={async (name) => {
      const request = { id: copy.id, name, expectedRevision: copy.revision };
      if (kind === 'routing') await read(PoliciesService.CopyRouting(request));
      else await read(PoliciesService.CopyDNS(request));
      await client.invalidateQueries();
    }}>{(name, set) => <Field label={t('pol.field.name')}><Input value={name} onChange={(e) => set(e.target.value)} /></Field>}</DetailModal>}
    <ConfirmCardModal card={confirm} close={() => setConfirm(undefined)} />
  </section>;
}
