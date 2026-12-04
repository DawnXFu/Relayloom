import { useMemo, useState } from 'react';
import { Checkbox, Input, Select, Space } from 'antd';
import { EditOutlined, PlusOutlined, ReloadOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { ConfigService } from '../../bindings/relayloom/internal/desktop';
import type { Configuration, Ref } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { refKey, useDnsPolicies, useResourceNames, useRoutingPolicies } from '../../shared/catalog';
import { t } from '../../shared/i18nCore';
import { queryKeys, queryScope } from '../../shared/queryKeys';
import { ResourcePicker, useAction, useWorkbench } from '../../shared/workbench';
import type { PickOption } from '../../shared/workbench';
import { PickerModal, ResourceLink } from '../../ui/patterns';
import { Button, Metadata } from '../../ui/primitives';
import { keyToRef, refToKey } from './configHelpers';
import { CompositionEditRow } from './presentation/CompositionEditRow';
import { buildCompositionGroup, effectiveDnsDefinition, effectiveRoutingRules } from './presentation/configurationViewModels';
import { TargetBadgeFormats } from './targetFormats';

type CompositionView = ReturnType<typeof buildCompositionGroup>;

type CompositionChange = {
  kind: string;
  routingPolicyRef?: string;
  categoryBindings?: Record<string, Ref> | null;
  dnsPolicyRef?: string;
  resolverOutboundBindings?: Record<string, Ref> | null;
};

/**
 * The inline composition editor: name, scope, policy bindings, per-rule and
 * per-resolver outbound bindings, and delivery formats — all edits that move
 * the whole configuration revision, so they gate on the page's draft state.
 */
export function CompositionEditPanel({
  cfg,
  view,
  composition,
  changed,
  busy,
  remote,
  onDraft,
  onDiscard,
  onSave,
}: {
  cfg: Configuration;
  view: Configuration;
  composition: CompositionView;
  changed: boolean;
  busy: boolean;
  remote: boolean;
  onDraft: (next: Configuration) => void;
  onDiscard: () => void;
  onSave: () => void;
}) {
  const wb = useWorkbench();
  const names = useResourceNames();
  const action = useAction(
    queryScope.configurations, queryScope.artifact, queryScope.subscription, queryScope.ruleSets,
  );
  const routingPolicies = useRoutingPolicies();
  const dnsPolicies = useDnsPolicies();
  const [scopeModalOpen, setScopeModalOpen] = useState(false);

  const tree = useQuery({
    queryKey: queryKeys.configurationTree(cfg.id),
    queryFn: () => read(ConfigService.GetConfigurationTree({ configId: cfg.id })),
  });
  const bindings = useQuery({
    queryKey: queryKeys.configurationBindings(cfg.id),
    queryFn: () => read(ConfigService.ListBindingCandidates({ id: cfg.id })),
  });

  const returnToSelf = { page: 'configurations' as const, objectId: cfg.id };

  const routingPolicy = useMemo(
    () => (view.routingPolicyRef
      ? (routingPolicies.data ?? []).find((policy) => policy.id === view.routingPolicyRef)
      : undefined),
    [routingPolicies.data, view.routingPolicyRef],
  );
  const dnsPolicy = useMemo(
    () => (view.dnsPolicyRef
      ? (dnsPolicies.data ?? []).find((policy) => policy.id === view.dnsPolicyRef)
      : undefined),
    [dnsPolicies.data, view.dnsPolicyRef],
  );

  const scopePickerOptions: PickOption<Ref>[] = useMemo(() => {
    const sources = (tree.data?.sources ?? []).filter((src) => !src.missing);
    const nodes = (tree.data?.sources ?? []).flatMap((item) => item.nodes ?? []).filter((node) => !node.missing);
    return [
      ...sources.map((src) => ({
        key: refKey({ kind: 'source', id: src.id }),
        value: { kind: 'source', id: src.id },
        label: src.name,
        kind: 'source',
        description: t('catalog.refDescription.source'),
      })),
      ...nodes.map((node) => ({
        key: refKey({ kind: 'node', id: node.id }),
        value: { kind: 'node', id: node.id },
        label: node.name,
        kind: 'node',
        description: t('catalog.refDescription.node'),
      })),
    ];
  }, [tree.data?.sources]);

  const selectedScopeKeys = (view.scope ?? []).map((ref) => refKey(ref));

  function refLabel(ref: Ref): string {
    if (ref.kind === 'builtin') {
      if (ref.id === 'DIRECT') return t('cfg.outbound.direct');
      if (ref.id === 'REJECT') return t('cfg.outbound.reject');
      return ref.id;
    }
    return names.get(ref.id) ?? ref.id;
  }

  const bindingOptions = (bindings.data ?? []).map((ref) => ({
    value: refToKey(ref),
    label: refLabel(ref),
  }));

  function applyChange(change: CompositionChange) {
    if (action.busy || busy || changed) return;
    action.run(async () => {
      await read(ConfigService.ApplyConfigurationChange({
        configId: cfg.id,
        expectedRevision: cfg.revision,
        resource: { kind: '', id: '' },
        ...change,
      }));
    });
  }

  function setCategoryBinding(ruleId: string, key?: string) {
    const next: Record<string, Ref> = {};
    for (const [id, ref] of Object.entries(view.categoryBindings ?? {})) {
      if (ref) next[id] = ref;
    }
    if (key) next[ruleId] = keyToRef(key);
    else delete next[ruleId];
    applyChange({ kind: 'set-category-bindings', categoryBindings: next });
  }

  function setResolverBinding(resolverId: string, key?: string) {
    const next: Record<string, Ref> = {};
    for (const [id, ref] of Object.entries(view.resolverOutboundBindings ?? {})) {
      if (ref) next[id] = ref;
    }
    if (key) next[resolverId] = keyToRef(key);
    else delete next[resolverId];
    applyChange({ kind: 'set-resolver-bindings', resolverOutboundBindings: next });
  }

  const routingOptions = [
    { value: '', label: t('cfg.detail.edit.policyUnbound') },
    ...(routingPolicies.data ?? []).map((policy) => ({ value: policy.id, label: policy.name })),
  ];
  if (view.routingPolicyRef && !routingPolicy) {
    routingOptions.push({ value: view.routingPolicyRef, label: t('cfg.detail.edit.policyMissing') });
  }
  const dnsOptions = [
    { value: '', label: t('cfg.detail.edit.policyUnbound') },
    ...(dnsPolicies.data ?? []).map((policy) => ({ value: policy.id, label: policy.name })),
  ];
  if (view.dnsPolicyRef && !dnsPolicy) {
    dnsOptions.push({ value: view.dnsPolicyRef, label: t('cfg.detail.edit.policyMissing') });
  }

  const routingRows = effectiveRoutingRules(routingPolicy);
  const dnsResolvers = effectiveDnsDefinition(dnsPolicy)?.definition.resolvers ?? [];
  const editDisabled = changed || busy || action.busy;

  return (
    <>
      {action.notice}
      <section className="rl-composition-editor-card" aria-labelledby="cfg-composition-edit-heading">
        <div className="rl-composition-editor-head">
          <div className="rl-composition-editor-title">
            <EditOutlined aria-hidden="true" />
            <h3 id="cfg-composition-edit-heading">{t('cfg.detail.edit.title')}</h3>
          </div>
          <span className="rl-muted">{t('cfg.detail.edit.desc')}</span>
        </div>

        <div className="rl-composition-editor-rows">
          <CompositionEditRow
            label={t('cfg.config.field.name')}
            htmlFor="cfg-edit-name"
            status={t(changed ? 'cfg.config.status.unsaved' : 'cfg.config.status.saved')}
            control={
              <Input
                id="cfg-edit-name"
                size="small"
                value={view.name}
                onChange={(event) => onDraft({ ...view, name: event.target.value })}
              />
            }
            action={
              changed ? (
                <Space size={6}>
                  <Button size="sm" disabled={busy} onClick={onDiscard}>
                    {t('cfg.detail.edit.discard')}
                  </Button>
                  <Button variant="primary" size="sm" loading={busy} onClick={onSave}>
                    {t('cfg.config.action.save')}
                  </Button>
                </Space>
              ) : (
                <span className="rl-muted">{t('cfg.detail.edit.savedHint')}</span>
              )
            }
          />

          <CompositionEditRow
            label={t('cfg.detail.edit.scopeLabel')}
            status={t('cfg.detail.edit.scopePicked', { count: (view.scope ?? []).length })}
            control={
              <div className="rl-comp-edit-inline">
                <Button
                  size="sm"
                  icon={<PlusOutlined />}
                  disabled={busy || scopePickerOptions.length === 0}
                  onClick={() => setScopeModalOpen(true)}
                >
                  {t('cfg.detail.edit.scopePick')}
                </Button>
                <Metadata
                  items={[
                    t('cfg.config.meta.sourcesCount', { count: composition.sources.sourceCount }),
                    t('cfg.config.meta.nodesCount', { count: composition.sources.nodeCount }),
                  ]}
                />
              </div>
            }
            action={
              remote ? (
                <Button
                  size="sm"
                  icon={<ReloadOutlined />}
                  loading={action.busy}
                  disabled={changed || busy}
                  onClick={() => action.run(async () => {
                    await read(ConfigService.RefreshConfiguration({ configId: cfg.id }));
                  })}
                >
                  {t('cfg.owned.refreshConfig')}
                </Button>
              ) : (
                <ResourceLink
                  label={t('cfg.detail.sources.manageLink')}
                  onClick={() => wb.navigate({ page: 'sources', configScopeId: cfg.id, returnTo: returnToSelf })}
                />
              )
            }
          />

          <CompositionEditRow
            label={t('cfg.config.field.routing')}
            status={composition.routing.modeLabel}
            control={
              <Select
                size="small"
                className="rl-comp-edit-select"
                aria-label={t('cfg.config.field.routing')}
                value={view.routingPolicyRef || ''}
                disabled={editDisabled}
                onChange={(value) => applyChange(value
                  ? { kind: 'set-routing-policy', routingPolicyRef: value }
                  : { kind: 'clear-routing-policy' })}
                options={routingOptions}
              />
            }
            action={
              <ResourceLink
                label={t('cfg.detail.routing.viewLink')}
                onClick={() => wb.navigate({ page: 'routing', configScopeId: cfg.id, returnTo: returnToSelf })}
              />
            }
          />

          {composition.routing.state === 'bound' && routingRows.map(({ rule }) => {
            const binding = view.categoryBindings?.[rule.id];
            return (
              <CompositionEditRow
                key={`binding-${rule.id}`}
                label={t('cfg.detail.edit.categoryBinding', { name: rule.name })}
                status={binding ? refLabel(binding) : t('cfg.config.binding.unbound')}
                control={
                  <Select
                    size="small"
                    className="rl-comp-edit-select"
                    aria-label={t('cfg.detail.edit.categoryBinding', { name: rule.name })}
                    allowClear
                    value={binding ? refToKey(binding) : undefined}
                    placeholder={t('cfg.config.binding.pick')}
                    disabled={editDisabled || bindings.isPending}
                    onChange={(key) => setCategoryBinding(rule.id, key ?? undefined)}
                    options={bindingOptions}
                  />
                }
                action={<span className="rl-muted">{t('cfg.detail.edit.bindingHint')}</span>}
              />
            );
          })}

          <CompositionEditRow
            label={t('cfg.config.field.dns')}
            status={composition.dns.modeLabel}
            control={
              <Select
                size="small"
                className="rl-comp-edit-select"
                aria-label={t('cfg.config.field.dns')}
                value={view.dnsPolicyRef || ''}
                disabled={editDisabled}
                onChange={(value) => applyChange(value
                  ? { kind: 'set-dns-policy', dnsPolicyRef: value }
                  : { kind: 'clear-dns-policy' })}
                options={dnsOptions}
              />
            }
            action={
              <ResourceLink
                label={t('cfg.detail.dns.viewLink')}
                onClick={() => wb.navigate({ page: 'dns', configScopeId: cfg.id, returnTo: returnToSelf })}
              />
            }
          />

          {composition.dns.state === 'bound' && dnsResolvers.map((resolver) => {
            const binding = view.resolverOutboundBindings?.[resolver.id];
            return (
              <CompositionEditRow
                key={`resolver-${resolver.id}`}
                label={t('cfg.detail.edit.resolverBinding', { name: resolver.name || resolver.address })}
                status={binding ? refLabel(binding) : t('cfg.config.binding.unbound')}
                control={
                  <Select
                    size="small"
                    className="rl-comp-edit-select"
                    aria-label={t('cfg.detail.edit.resolverBinding', { name: resolver.name || resolver.address })}
                    allowClear
                    value={binding ? refToKey(binding) : undefined}
                    placeholder={t('cfg.config.binding.pick')}
                    disabled={editDisabled || bindings.isPending}
                    onChange={(key) => setResolverBinding(resolver.id, key ?? undefined)}
                    options={bindingOptions.filter((option) => keyToRef(option.value).kind !== 'builtin'
                      || keyToRef(option.value).id !== 'REJECT')}
                  />
                }
                action={<span className="rl-muted">{t('cfg.detail.edit.bindingHint')}</span>}
              />
            );
          })}

          <CompositionEditRow
            label={t('cfg.config.field.formats')}
            status={t('cfg.detail.edit.targetsCount', { count: (view.targets ?? []).length })}
            control={
              <Checkbox.Group
                value={(view.targets ?? []).map((item) => item.format)}
                options={Object.entries(TargetBadgeFormats).map(([value, label]) => ({ value, label }))}
                onChange={(selectedFormats) => {
                  const targets = selectedFormats.map((format) => (
                    view.targets?.find((item) => item.format === format)
                    ?? cfg.targets?.find((item) => item.format === format)
                    ?? { id: '', format: String(format) }
                  ));
                  onDraft({ ...view, targets });
                }}
              />
            }
            action={
              <Button
                variant="primary"
                size="sm"
                disabled={!changed || busy}
                loading={busy}
                onClick={onSave}
              >
                {t('cfg.detail.edit.applyTargets')}
              </Button>
            }
          />
        </div>
      </section>

      {scopeModalOpen && (
        <PickerModal title={t('cfg.detail.edit.scopeLabel')} close={() => setScopeModalOpen(false)}>
          <ResourcePicker
            options={scopePickerOptions}
            selected={selectedScopeKeys}
            onPick={(ref) => {
              const exists = (view.scope ?? []).some((item) => item.kind === ref.kind && item.id === ref.id);
              if (!exists) onDraft({ ...view, scope: [...(view.scope ?? []), ref] });
            }}
            onClose={() => setScopeModalOpen(false)}
          />
        </PickerModal>
      )}
    </>
  );
}
