import { Input, Select, Space, Tooltip } from 'antd';
import { ImportOutlined, PlusOutlined } from '@ant-design/icons';
import type {
  DNSMatch,
  DNSResolver,
  Ref,
  RuleSet,
} from '../../bindings/relayloom/internal/domain/resources/models';
import { t } from '../../shared/i18nCore';
import { OrderedRuleSetList } from '../../shared/OrderedRuleSetList';
import { OutboundSelect } from '../../shared/OutboundSelect';
import { OrderRow, SectionGroup } from '../../ui/patterns';
import { Button, Field, Metadata, Notice, Switch } from '../../ui/primitives';
import {
  bootstrapOptions,
  protocolOptions,
  resolverName,
  resolverSelectOptions,
} from './dnsSelectors';
import { dnsAddressNeedsBootstrap, dnsMatchRuleSetIds } from './presentation/dnsViewModels';

/** Policy name, mode switch and the mode hint for the selected layer. */
export function DnsModeSection({
  name,
  mode,
  hasOrigin,
  localEnabled,
  originText,
  modeHint,
  modeNotice,
  locked,
  onName,
  onMode,
  onLocalEnabled,
  onClearModeNotice,
}: {
  name: string;
  mode: string;
  hasOrigin: boolean;
  localEnabled: boolean;
  originText: string;
  modeHint: string;
  modeNotice: string;
  locked: boolean;
  onName: (name: string) => void;
  onMode: (mode: string) => void;
  onLocalEnabled: (enabled: boolean) => void;
  onClearModeNotice: () => void;
}) {
  return (
    <SectionGroup
      title={t('pol.routing.modeSection')}
      surface="card"
      actions={
        mode === 'local' ? (
          <Tooltip title={t('pol.dns.localEnabledHint')}>
            <span className="rl-switch-wrap">
              <span className="rl-switch-label">{t('pol.dns.localEnabled')}</span>
              <Switch
                size="small"
                checked={localEnabled}
                disabled={locked}
                ariaLabel={t('pol.dns.localEnabled')}
                onChange={onLocalEnabled}
              />
            </span>
          </Tooltip>
        ) : undefined
      }
    >
      <div className="field-columns">
        <Field label={t('pol.field.policyName')}>
          <Input value={name} disabled={locked} onChange={(event) => onName(event.target.value)} />
        </Field>
        <Field label={t('pol.routing.modeLabel')}>
          <Select
            value={mode}
            disabled={locked}
            options={[
              { value: 'local', label: t('cfg.owned.policy.localDns') },
              { value: 'follow', label: t('cfg.owned.policy.follow'), disabled: !hasOrigin },
            ]}
            onChange={onMode}
          />
        </Field>
      </div>
      <Metadata items={[originText]} />
      <Notice
        tone={modeNotice ? 'success' : (hasOrigin ? 'info' : 'warning')}
        title={modeNotice || (hasOrigin ? modeHint : t('pol.dns.originRequired'))}
        closable={Boolean(modeNotice)}
        onClose={onClearModeNotice}
      />
    </SectionGroup>
  );
}

/** Selection of the active layer's default resolver. */
export function DnsDefaultResolverSection({
  editable,
  locked,
  defaultResolverId,
  options,
  defaultMissing,
  onChange,
}: {
  editable: boolean;
  locked: boolean;
  defaultResolverId: string;
  options: { value: string; label: string }[];
  defaultMissing: boolean;
  onChange: (id: string) => void;
}) {
  return (
    <SectionGroup
      title={t('pol.dns.defaultSection')}
      description={t('pol.dns.defaultDescription')}
      surface="card"
    >
      <Field label={t('pol.dns.defaultResolver')}>
        <Select
          value={defaultResolverId || undefined}
          disabled={!editable || locked}
          placeholder={t('pol.dns.pickDefaultResolver')}
          options={options}
          onChange={(id?: string) => onChange(id ?? '')}
        />
      </Field>
      {defaultMissing && <Notice tone="warning" title={t('pol.dns.defaultMissing')} />}
    </SectionGroup>
  );
}

/** Resolver list: editable rows in the local layer, read-only summaries in follow. */
export function DnsResolversSection({
  editable,
  locked,
  activeResolvers,
  localResolvers,
  follow,
  activeResolverById,
  outboundOptions,
  outboundLabel,
  onOpenPresets,
  onAdd,
  onUpdate,
  onRemove,
  onMove,
}: {
  editable: boolean;
  locked: boolean;
  activeResolvers: DNSResolver[];
  localResolvers: DNSResolver[];
  follow: boolean;
  activeResolverById: ReadonlyMap<string, DNSResolver>;
  outboundOptions: { value: string; label: string }[];
  outboundLabel: (ref?: Ref | null) => string;
  onOpenPresets: () => void;
  onAdd: () => void;
  onUpdate: (id: string, patch: Partial<DNSResolver>) => void;
  onRemove: (id: string) => void;
  onMove: (from: number, to: number) => void;
}) {
  const dormantById = new Map(localResolvers.map((item) => [item.id, item]));
  return (
    <SectionGroup
      title={t('pol.dns.resolversSection')}
      description={t('pol.dns.resolversDescription')}
      surface="card"
      actions={editable ? (
        <Space wrap>
          <Button size="sm" variant="primary" icon={<ImportOutlined />} disabled={locked} onClick={onOpenPresets}>
            {t('pol.dns.importPresets')}
          </Button>
          <Button size="sm" icon={<PlusOutlined />} disabled={locked} onClick={onAdd}>
            {t('pol.dns.addResolver')}
          </Button>
        </Space>
      ) : undefined}
    >
      {!editable && <Notice tone="info" title={t('pol.dns.followReadonly')} />}
      {activeResolvers.length === 0 ? (
        <span className="muted">{t('pol.dns.emptyResolvers')}</span>
      ) : editable ? (
        activeResolvers.map((resolver, index) => {
          const showBootstrap = dnsAddressNeedsBootstrap(resolver.address) || Boolean(resolver.bootstrapId);
          return (
            <OrderRow
              key={resolver.id || index}
              index={index}
              count={activeResolvers.length}
              disabled={locked}
              onMove={(to) => onMove(index, to)}
              onRemove={() => onRemove(resolver.id)}
            >
              <div className="field-columns">
                <Field label={t('pol.field.name')}>
                  <Input
                    value={resolver.name}
                    disabled={locked}
                    onChange={(event) => onUpdate(resolver.id, { name: event.target.value })}
                  />
                </Field>
                <Field label={t('pol.dns.protocol')}>
                  <Select
                    value={resolver.protocol}
                    disabled={locked}
                    options={protocolOptions}
                    onChange={(protocol: string) => onUpdate(resolver.id, { protocol })}
                  />
                </Field>
                <Field label={t('pol.dns.address')}>
                  <Input
                    value={resolver.address}
                    disabled={locked}
                    spellCheck={false}
                    placeholder={resolver.protocol === 'https'
                      ? t('pol.dns.addressPlaceholderHttps')
                      : t('pol.dns.addressPlaceholderUdp')}
                    onChange={(event) => onUpdate(resolver.id, { address: event.target.value })}
                  />
                </Field>
                {showBootstrap && (
                  <Field label={t('pol.dns.bootstrap')}>
                    <Select
                      allowClear
                      value={resolver.bootstrapId || undefined}
                      disabled={locked}
                      placeholder={t('pol.dns.bootstrapNone')}
                      options={bootstrapOptions(resolver, localResolvers)}
                      onChange={(id?: string) => onUpdate(resolver.id, { bootstrapId: id ?? '' })}
                    />
                  </Field>
                )}
                <Field label={t('pol.field.outbound')}>
                  <OutboundSelect
                    value={resolver.outbound}
                    options={outboundOptions}
                    labelForRef={outboundLabel}
                    disabled={locked}
                    placeholder={t('cfg.config.binding.pick')}
                    onChange={(outbound) => {
                      if (outbound) onUpdate(resolver.id, { outbound });
                    }}
                  />
                </Field>
              </div>
            </OrderRow>
          );
        })
      ) : (
        activeResolvers.map((resolver, index) => (
          <ResolverSummary
            key={resolver.id || index}
            resolver={resolver}
            index={index}
            count={activeResolvers.length}
            resolverById={activeResolverById}
            outboundLabel={outboundLabel}
          />
        ))
      )}

      {follow && localResolvers.length > 0 && (
        <>
          <div className="section-toolbar">
            <strong>{t('pol.dns.dormantLocalTitle')}</strong>
            <span className="muted">
              {t('pol.dns.dormantLocal', { count: localResolvers.length })}
            </span>
          </div>
          {localResolvers.map((resolver, index) => (
            <ResolverSummary
              key={`dormant-${resolver.id || index}`}
              resolver={resolver}
              index={index}
              count={localResolvers.length}
              resolverById={dormantById}
              outboundLabel={outboundLabel}
            />
          ))}
        </>
      )}
    </SectionGroup>
  );
}

/** Rule-set → resolver matches for the active layer. */
export function DnsMatchesSection({
  editable,
  locked,
  activeMatches,
  localMatches,
  follow,
  applicableRuleSets,
  ruleSetById,
  activeResolverById,
  activeResolvers,
  localResolvers,
  onAdd,
  onUpdate,
  onAddRuleSets,
  onMoveRuleSet,
  onRemoveRuleSet,
  onRemove,
  onMove,
}: {
  editable: boolean;
  locked: boolean;
  activeMatches: DNSMatch[];
  localMatches: DNSMatch[];
  follow: boolean;
  applicableRuleSets: RuleSet[];
  ruleSetById: ReadonlyMap<string, string>;
  activeResolverById: ReadonlyMap<string, DNSResolver>;
  activeResolvers: DNSResolver[];
  localResolvers: DNSResolver[];
  onAdd: () => void;
  onUpdate: (index: number, patch: Partial<DNSMatch>) => void;
  onAddRuleSets: (index: number, ids: string[]) => void;
  onMoveRuleSet: (index: number, from: number, to: number) => void;
  onRemoveRuleSet: (index: number, id: string) => void;
  onRemove: (index: number) => void;
  onMove: (from: number, to: number) => void;
}) {
  const dormantById = new Map(localResolvers.map((item) => [item.id, item]));
  const applicableNameById = new Map(applicableRuleSets.map((set) => [set.id, set.name]));
  return (
    <SectionGroup
      title={t('pol.dns.matchesSection')}
      description={t('pol.dns.matchesDescription')}
      surface="card"
      actions={editable ? (
        <Button
          size="sm"
          icon={<PlusOutlined />}
          disabled={locked || applicableRuleSets.length === 0 || localResolvers.length === 0}
          onClick={onAdd}
        >
          {t('pol.dns.addMatch')}
        </Button>
      ) : undefined}
    >
      {editable && applicableRuleSets.length === 0 && (
        <Notice tone="warning" title={t('pol.dns.noApplicableRuleSets')} />
      )}
      {activeMatches.length === 0 ? (
        <span className="muted">{t('pol.dns.emptyMatches')}</span>
      ) : editable ? (
        activeMatches.map((match, index) => (
          <OrderRow
            key={match.id || `match-${index}`}
            index={index}
            count={activeMatches.length}
            disabled={locked}
            leading={<span className="muted">{index + 1}</span>}
            onMove={(to) => onMove(index, to)}
            onRemove={() => onRemove(index)}
          >
            <div className="rule-form">
              <Field label={t('pol.dns.targetResolver')}>
                <Select
                  value={match.resolverId || undefined}
                  disabled={locked}
                  placeholder={t('pol.dns.pickResolver')}
                  options={resolverSelectOptions(activeResolvers, match.resolverId)}
                  onChange={(resolverId: string) => onUpdate(index, { resolverId })}
                />
              </Field>
              <Field
                label={t('pol.field.ruleSets')}
                hint={t('pol.dns.ruleSetOrderHint')}
              >
                <OrderedRuleSetList
                  ruleSetIds={dnsMatchRuleSetIds(match)}
                  availableRuleSets={applicableRuleSets}
                  ruleSetById={applicableNameById}
                  disabled={locked}
                  emptyText={t('pol.dns.noRuleSetsSelected')}
                  addPlaceholder={t('pol.dns.addRuleSet')}
                  missingLabel={(id) => (ruleSetById.has(id)
                    ? t('pol.dns.inapplicableRuleSet')
                    : t('pol.dns.missingRuleSet'))}
                  onAdd={(ids) => onAddRuleSets(index, ids)}
                  onMove={(from, to) => onMoveRuleSet(index, from, to)}
                  onRemove={(id) => onRemoveRuleSet(index, id)}
                />
              </Field>
            </div>
          </OrderRow>
        ))
      ) : (
        activeMatches.map((match, index) => (
          <MatchSummary
            key={match.id || `readonly-${index}`}
            match={match}
            index={index}
            count={activeMatches.length}
            ruleSetById={ruleSetById}
            resolverById={activeResolverById}
          />
        ))
      )}

      {follow && localMatches.length > 0 && (
        <>
          <div className="section-toolbar">
            <strong>{t('pol.dns.dormantLocalTitle')}</strong>
            <span className="muted">
              {t('pol.dns.dormantLocalMatches', { count: localMatches.length })}
            </span>
          </div>
          {localMatches.map((match, index) => (
            <MatchSummary
              key={`dormant-${match.id || index}`}
              match={match}
              index={index}
              count={localMatches.length}
              ruleSetById={ruleSetById}
              resolverById={dormantById}
            />
          ))}
        </>
      )}
    </SectionGroup>
  );
}

function ResolverSummary({
  resolver,
  index,
  count,
  resolverById,
  outboundLabel,
}: {
  resolver: DNSResolver;
  index: number;
  count: number;
  resolverById: ReadonlyMap<string, DNSResolver>;
  outboundLabel: (ref?: Ref | null) => string;
}) {
  const bootstrap = resolver.bootstrapId ? resolverById.get(resolver.bootstrapId) : undefined;
  return (
    <OrderRow index={index} count={count} readonly>
      <div className="rule-form">
        <strong>{resolverName(resolver)}</strong>
        <Metadata
          items={[
            resolver.protocol.toUpperCase(),
            resolver.address || t('pol.value.noAddress'),
            bootstrap
              ? t('pol.dns.bootstrapRef', { name: resolverName(bootstrap) })
              : undefined,
            outboundLabel(resolver.outbound),
          ]}
        />
      </div>
    </OrderRow>
  );
}

function MatchSummary({
  match,
  index,
  count,
  ruleSetById,
  resolverById,
}: {
  match: DNSMatch;
  index: number;
  count: number;
  ruleSetById: ReadonlyMap<string, string>;
  resolverById: ReadonlyMap<string, DNSResolver>;
}) {
  const ids = dnsMatchRuleSetIds(match);
  const names = ids.length > 0
    ? ids.map((id) => ruleSetById.get(id) ?? t('pol.dns.missingRuleSet')).join(t('common.listSeparator'))
    : t('pol.dns.noRuleSetsSelected');
  return (
    <OrderRow index={index} count={count} readonly leading={<span className="muted">{index + 1}</span>}>
      <div className="rule-form">
        <strong>
          {resolverById.has(match.resolverId)
            ? resolverName(resolverById.get(match.resolverId))
            : t('pol.common.missingReference')}
        </strong>
        <Metadata items={[names]} />
      </div>
    </OrderRow>
  );
}
