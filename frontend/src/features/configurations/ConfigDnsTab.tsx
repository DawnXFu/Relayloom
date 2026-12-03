import { useState } from 'react';
import { Alert, Button, ConfigProvider, Input, Select, Space, Tag } from 'antd';
import { DeleteOutlined, PlusOutlined } from '@ant-design/icons';
import { ConfigService } from '../../bindings/relayloom/internal/desktop';
import type { ConfigurationTree } from '../../bindings/relayloom/internal/desktop/models';
import type { Configuration, DNSMatch, DNSResolver, EmbeddedDNS } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { t } from '../../shared/i18nCore';
import { dnsRuleSetApplicable } from '../../shared/rulePack';
import { DetailModal, Field, useAction } from '../../shared/workbench';
import { buildOutboundOptions, createDefaultResolver, keyToRef, refToKey } from './configHelpers';

const protocols = [
  { value: 'udp', label: 'UDP' },
  { value: 'tcp', label: 'TCP' },
  { value: 'tls', label: 'DoT (TLS)' },
  { value: 'https', label: 'DoH (HTTPS)' },
];

export function ConfigDnsTab({
  config,
  tree,
  scopeNodes,
  dirty,
  onSaved,
}: {
  config: Configuration;
  tree: ConfigurationTree;
  scopeNodes: { id: string; name: string }[];
  dirty: boolean;
  onSaved: () => Promise<void>;
}) {
  const [editing, setEditing] = useState(false);
  const action = useAction();
  const local = tree.dnsMode === 'local';
  const blocked = dirty || action.busy;

  async function save(mode: 'follow' | 'local', dns?: EmbeddedDNS) {
    await read(ConfigService.ApplyConfigurationChange({ configId: config.id, expectedRevision: config.revision,
      kind: `dns-${mode}`, resource: { kind: '', id: '' }, dns }));
    await onSaved();
  }

  function initial(): EmbeddedDNS {
    if (tree.localDns.enabled) return tree.localDns;
    const current = config.dns;
    const resolverIDs = new Map((current.resolvers ?? []).map((resolver) => [resolver.id, `dns-${crypto.randomUUID()}`]));
    return { enabled: true,
      resolvers: (current.resolvers ?? []).map((resolver) => ({ ...resolver, id: resolverIDs.get(resolver.id)!,
        bootstrapId: resolver.bootstrapId ? resolverIDs.get(resolver.bootstrapId) : undefined })),
      matches: (current.matches ?? []).map((match) => ({ ...match, resolverId: resolverIDs.get(match.resolverId) ?? '' })),
      defaultResolverId: resolverIDs.get(current.defaultResolverId) ?? '' };
  }

  return <div className="editor-grid">
    {action.notice}
    <div className="form-card section-toolbar">
      <div><strong>{t('cfg.owned.policy.title')}</strong>{' '}
        <Tag color="processing">{t(local ? 'cfg.owned.policy.localDns' : tree.hasOrigin ? 'cfg.owned.policy.follow' : 'cfg.config.dns.nativeDefault')}</Tag>
      </div>
      <Space wrap>
        {local && <Button size="small" disabled={blocked}
          onClick={() => action.run(() => save('follow'))}>{t(tree.hasOrigin ? 'cfg.owned.policy.follow' : 'cfg.config.dns.nativeDefault')}</Button>}
        <Button size="small" type="primary" disabled={blocked} onClick={() => setEditing(true)}>{t('cfg.owned.policy.localDns')}</Button>
      </Space>
    </div>
    {config.dns.enabled
      ? <ConfigProvider componentDisabled><DnsFields config={config} scopeNodes={scopeNodes} onChange={() => {}} readOnly /></ConfigProvider>
      : <Alert showIcon type="info" title={t('cfg.dns.nativeDefaultNotice')} />}
    {editing && <DetailModal title={t('cfg.owned.policy.localDns')} initial={initial()} close={() => setEditing(false)}
      save={(dns) => save('local', dns)} okText={t('cfg.owned.policy.save')}>
      {(dns, set) => <DnsFields config={{ ...config, dns }} scopeNodes={scopeNodes} onChange={set} />}
    </DetailModal>}
  </div>;
}

function DnsFields({ config, scopeNodes, onChange, readOnly = false }: {
  config: Configuration;
  scopeNodes: { id: string; name: string }[];
  onChange: (dns: EmbeddedDNS) => void;
  readOnly?: boolean;
}) {
  const dns = config.dns ?? { enabled: false, resolvers: [], matches: [], defaultResolverId: '' };
  const resolvers = dns.resolvers ?? [];
  const matches = dns.matches ?? [];
  const applicableRuleSets = (config.ruleSets ?? []).filter(dnsRuleSetApplicable);
  const outbounds = buildOutboundOptions(config, scopeNodes).map((opt) => ({
    value: opt.key,
    label: opt.kind === 'builtin' ? opt.label : `${opt.label} (${opt.kind === 'group' ? t('catalog.ref.group') : t('catalog.ref.node')})`,
  }));

  function updateDns(patch: Partial<Configuration['dns']>) {
    onChange({ ...dns, ...patch });
  }

  function addResolver() {
    const created = { ...createDefaultResolver(), address: '', outbound: { kind: '', id: '' } };
    const nextResolvers = [...resolvers, created];
    updateDns({
      resolvers: nextResolvers,
      defaultResolverId: dns.defaultResolverId || created.id,
    });
  }

  function updateResolver(index: number, patch: Partial<DNSResolver>) {
    const next = resolvers.map((r, i) => (i === index ? { ...r, ...patch } : r));
    updateDns({ resolvers: next });
  }

  function removeResolver(id: string) {
    const nextResolvers = resolvers.filter((r) => r.id !== id).map((r) => (r.bootstrapId === id ? { ...r, bootstrapId: undefined } : r));
    const nextMatches = matches.filter((m) => m.resolverId !== id);
    const nextDefault = dns.defaultResolverId === id ? (nextResolvers[0]?.id ?? '') : dns.defaultResolverId;
    updateDns({ resolvers: nextResolvers, matches: nextMatches, defaultResolverId: nextDefault });
  }

  function addMatch() {
    const firstSet = applicableRuleSets[0]?.id ?? '';
    const firstResolver = dns.defaultResolverId || resolvers[0]?.id || '';
    updateDns({ matches: [...matches, { ruleSetId: firstSet, resolverId: firstResolver }] });
  }

  function updateMatch(index: number, patch: Partial<DNSMatch>) {
    updateDns({ matches: matches.map((m, i) => (i === index ? { ...m, ...patch } : m)) });
  }

  function removeMatch(index: number) {
    updateDns({ matches: matches.filter((_, i) => i !== index) });
  }

  return <div className="editor-grid">
      <div className="form-card">
        <div className="section-toolbar">
          <strong>{t('cfg.dns.resolversTitle')}</strong>
          {!readOnly && <Button size="small" type="primary" icon={<PlusOutlined />} onClick={addResolver}>{t('cfg.dns.addResolver')}</Button>}
        </div>
        {!resolvers.length && <p className="muted">{t('cfg.dns.resolversEmpty')}</p>}
        {resolvers.map((resolver, index) => (
          <div className="config-dns-row" key={resolver.id}>
            <div className="field-columns">
              <Field label={t('res.field.name')}>
                <Input value={resolver.name} placeholder="Google DoH"
                  onChange={(e) => updateResolver(index, { name: e.target.value })} />
              </Field>
              <Field label={t('cfg.dns.protocol')}>
                <Select value={resolver.protocol} options={protocols}
                  onChange={(protocol) => updateResolver(index, { protocol })} />
              </Field>
              <Field label={t('cfg.dns.address')}>
                <Input value={resolver.address} spellCheck={false} placeholder={resolver.protocol === 'https' ? '192.0.2.1/dns-query' : '192.0.2.1'}
                  onChange={(e) => updateResolver(index, { address: e.target.value })} />
              </Field>
              <Field label={t('cfg.routing.outbound')}>
                <Select showSearch optionFilterProp="label"
                  value={refToKey(resolver.outbound) || undefined}
                  options={outbounds}
                  onChange={(key) => updateResolver(index, { outbound: keyToRef(key) })} />
              </Field>
              <Field label={t('cfg.dns.bootstrap')}>
                <Select allowClear placeholder={t('common.none')}
                  value={resolver.bootstrapId || undefined}
                  options={resolvers.filter((r) => r.id !== resolver.id).map((r) => ({ value: r.id, label: r.name || r.address }))}
                  onChange={(bootstrapId) => updateResolver(index, { bootstrapId: bootstrapId ?? '' })} />
              </Field>
            </div>
            {!readOnly && <Button size="small" danger icon={<DeleteOutlined />} onClick={() => removeResolver(resolver.id)}>{t('common.remove')}</Button>}
          </div>
        ))}
        {resolvers.length > 0 && (
          <Field label={t('cfg.dns.defaultResolver')}>
            <Select value={dns.defaultResolverId || undefined}
              options={resolvers.map((r) => ({ value: r.id, label: r.name || r.address }))}
              onChange={(defaultResolverId) => updateDns({ defaultResolverId })} />
          </Field>
        )}
      </div>

      <div className="form-card">
        <div className="section-toolbar">
          <strong>{t('cfg.dns.matchesTitle')}</strong>
          {!readOnly && <Button size="small" icon={<PlusOutlined />} disabled={!applicableRuleSets.length || !resolvers.length}
            onClick={addMatch}>{t('cfg.dns.addMatch')}</Button>}
        </div>
        {!applicableRuleSets.length && <p className="muted">{t('cfg.dns.noApplicableRuleSets')}</p>}
        {matches.map((match, index) => (
          <div className="editor-row" key={index}>
            <Select style={{ minWidth: 200, flex: 1 }}
              value={match.ruleSetId || undefined}
              placeholder={t('cfg.routing.pickRuleSets')}
              options={applicableRuleSets.map((rs) => ({ value: rs.id, label: rs.name }))}
              onChange={(ruleSetId) => updateMatch(index, { ruleSetId })} />
            <Select style={{ minWidth: 180, flex: 1 }}
              value={match.resolverId || undefined}
              placeholder={t('cfg.dns.pickResolver')}
              options={resolvers.map((r) => ({ value: r.id, label: r.name || r.address }))}
              onChange={(resolverId) => updateMatch(index, { resolverId })} />
            {!readOnly && <Button size="small" danger icon={<DeleteOutlined />} aria-label={t('common.remove')} onClick={() => removeMatch(index)} />}
          </div>
        ))}
      </div>
  </div>;
}
