import { Alert, Input, Select } from 'antd';
import { useQueryClient } from '@tanstack/react-query';
import { PoliciesService } from '../../bindings/relayloom/internal/desktop';
import type { Classification } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { useRuleLibrary } from '../../shared/catalog';
import { t } from '../../shared/i18nCore';
import { routingTemplateGroups, routingTemplates, templateRuleSetIds } from '../../shared/presets';
import { dnsRuleSetApplicable } from '../../shared/rulePack';
import { DetailModal, Field } from '../../shared/workbench';

export function RoutingTemplateModal({ close }: { close: () => void }) {
  const client = useQueryClient();
  const library = useRuleLibrary();
  const templates = routingTemplates();
  const initial = { templateId: templates[0].id, name: templates[0].name };
  return <DetailModal title={t('policyTpl.routing.title')} okText={t('policyTpl.create')} initial={initial} close={close} save={async (value) => {
    const all = routingTemplates();
    const template = all.find((item) => item.id === value.templateId) ?? all[0];
    const classifications: Classification[] = template.classifications.map((row) => ({
      id: '',
      name: row.name,
      isFinal: row.isFinal,
      ruleSetIds: templateRuleSetIds(row.ruleSetKeys, library.data ?? []),
    }));
    await read(PoliciesService.CreateRouting({ name: value.name, classifications }));
    await client.invalidateQueries();
  }}>{(value, set) => {
    const all = routingTemplates();
    const selected = all.find((item) => item.id === value.templateId) ?? all[0];
    return <>
      <Alert showIcon type="info" title={t('policyTpl.routing.notice')} />
      <Field label={t('policyTpl.field.template')}><Select value={value.templateId} options={routingTemplateGroups()}
        onChange={(templateId) => {
          const next = all.find((item) => item.id === templateId);
          set({ templateId, name: next?.name ?? value.name });
        }} /></Field>
      <p className="muted">{selected.description}</p>
      <Field label={t('policyTpl.field.name')}><Input value={value.name} onChange={(e) => set({ ...value, name: e.target.value })} /></Field>
    </>;
  }}</DetailModal>;
}

export function DNSTemplateModal({ close }: { close: () => void }) {
  const client = useQueryClient();
  const library = useRuleLibrary();
  const initial = { mode: 'cloudflare', name: t('policyTpl.dns.name.cloudflare'), ruleSets: [] as string[] };
  return <DetailModal title={t('policyTpl.dns.title')} okText={t('policyTpl.create')} initial={initial} close={close} save={async (value) => {
    const standard = {
      requirements: [
        { id: 'req-direct', name: t('policyTpl.dns.requirement.direct') },
        { id: 'req-proxy', name: t('policyTpl.dns.requirement.proxy') },
      ],
      resolvers: [
        { id: 'res-cn', name: t('policyTpl.dns.resolver.ali'), protocol: 'udp', address: '223.5.5.5:53', requirementId: 'req-direct' },
        { id: 'res-overseas', name: t('policyTpl.dns.resolver.cloudflare'), protocol: 'https', address: '1.1.1.1/dns-query', requirementId: 'req-proxy' },
      ],
      defaultResolverId: 'res-cn',
      matches: [] as { ruleSetId: string; resolverId: string }[],
    };
    const policy = value.mode === 'cloudflare' ? {
      requirements: [{ id: 'req-default', name: t('policyTpl.dns.requirement.default') }],
      resolvers: [{ id: 'res-cloudflare', name: t('policyTpl.dns.resolver.cloudflare'), protocol: 'https', address: '1.1.1.1/dns-query', requirementId: 'req-default' }],
      defaultResolverId: 'res-cloudflare',
      matches: [],
    } : {
      ...standard,
      matches: value.ruleSets.map((ruleSetId) => ({ ruleSetId, resolverId: 'res-overseas' })),
    };
    await read(PoliciesService.CreateDNS({
      policy: { id: '', revision: '', name: value.name, ...policy },
    }));
    await client.invalidateQueries();
  }}>{(value, set) => {
    const ruleSets = (library.data ?? []).filter(dnsRuleSetApplicable).map((set) => ({ value: set.id, label: set.name }));
    return <>
      <Alert showIcon type="info" title={t('policyTpl.dns.notice')} />
      <Field label={t('policyTpl.field.template')}>
        <Select value={value.mode} options={[
          { label: t('preset.group.global'), options: [{ value: 'cloudflare', label: t('policyTpl.dns.mode.cloudflare') }] },
          { label: t('preset.group.cn'), options: [{ value: 'split', label: t('policyTpl.dns.mode.split') }] },
        ]} onChange={(mode) => set({
          ...value, mode,
          name: mode === 'cloudflare' ? t('policyTpl.dns.name.cloudflare') : t('policyTpl.dns.name.split'),
          ruleSets: mode === 'cloudflare' ? [] : value.ruleSets,
        })} />
      </Field>
      {value.mode === 'split' && <Field label={t('policyTpl.dns.field.ruleSets')}>
        <Select mode="multiple" showSearch optionFilterProp="label" value={value.ruleSets}
          placeholder={ruleSets.length ? t('policyTpl.dns.pickRuleSets') : t('policyTpl.dns.noRuleSets')}
          options={ruleSets} onChange={(ruleSets) => set({ ...value, ruleSets })} />
      </Field>}
      <Field label={t('policyTpl.field.name')}><Input value={value.name} onChange={(e) => set({ ...value, name: e.target.value })} /></Field>
      <p className="muted">{value.mode === 'cloudflare'
        ? t('policyTpl.dns.hint.cloudflare')
        : t('policyTpl.dns.hint.split')}</p>
    </>;
  }}</DetailModal>;
}
