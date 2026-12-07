import { Input, Select, Space } from 'antd';
import { PlusOutlined } from '@ant-design/icons';
import type { Ref, RoutingPolicy, RoutingRule, RuleSet } from '../../bindings/relayloom/internal/domain/resources/models';
import { t } from '../../shared/i18nCore';
import { OutboundSelect } from '../../shared/OutboundSelect';
import { RuleSetSelect } from '../../shared/RuleSetSelect';
import { OrderRow, SectionGroup } from '../../ui/patterns';
import { Button, Field, Metadata, Notice, Pill } from '../../ui/primitives';

/**
 * Local and subscription rule layers of a configuration-private routing policy.
 * Every rule carries its concrete outbound within the owning configuration.
 */
export function RoutingRulesSection({
  draft,
  ruleSets,
  outboundOptions,
  outboundLabel,
  prerequisites,
  busy,
  localEditable,
  onChangeRule,
  onMoveRule,
  onRemoveRule,
  onAddRuleSets,
  onMoveRuleSet,
  onRemoveRuleSet,
  onAddClassification,
  onRemoveIllegalFinal,
  onGoSources,
  onGoRuleSets,
}: {
  draft: RoutingPolicy;
  ruleSets: RuleSet[];
  outboundOptions: { value: string; label: string }[];
  outboundLabel: (ref?: Ref | null) => string;
  prerequisites: { hasOutbounds: boolean; hasRuleSets: boolean; ready: boolean };
  busy: boolean;
  localEditable: boolean;
  onChangeRule: (id: string, patch: Partial<RoutingRule>) => void;
  onMoveRule: (from: number, to: number) => void;
  onRemoveRule: (id: string) => void;
  onAddRuleSets: (ruleId: string, ids: string[]) => void;
  onMoveRuleSet: (ruleId: string, from: number, to: number) => void;
  onRemoveRuleSet: (ruleId: string, id: string) => void;
  onAddClassification: () => void;
  onRemoveIllegalFinal: () => void;
  onGoSources: () => void;
  onGoRuleSets: () => void;
}) {
  const ruleSetById = new Map(ruleSets.map((set) => [set.id, set.name]));

  const localRules = draft.localRules ?? [];
  const subscriptionRules = draft.subscriptionRules ?? [];
  const localFinal = localRules.find((rule) => rule.isFinal);
  const conditionalRules = localRules.filter((rule) => !rule.isFinal);
  const movableCount = conditionalRules.length;
  const subscriptionOffset = draft.mode === 'overlay'
    ? localRules.filter((rule) => !rule.isFinal).length
    : 0;

  function ruleSetNames(rule: RoutingRule): string[] {
    const ids = rule.ruleSetIds ?? [];
    if (ids.length === 0) return [t('pol.routing.noRuleSetsSelected')];
    return [ids
      .map((id) => ruleSetById.get(id) ?? t('pol.common.missingReference'))
      .join(t('common.listSeparator'))];
  }

  const prereqTitle = !prerequisites.hasOutbounds && !prerequisites.hasRuleSets
    ? t('pol.routing.prereqBoth')
    : !prerequisites.hasOutbounds
      ? t('pol.routing.prereqNodes')
      : t('pol.routing.prereqRuleSets');

  return (
    <SectionGroup
      title={t('pol.routing.rulesSection')}
      description={t('pol.routing.rulesDescription')}
      surface="card"
      actions={localEditable ? (
        <Space wrap>
          <Button
            size="sm"
            icon={<PlusOutlined />}
            disabled={busy || !prerequisites.ready}
            onClick={onAddClassification}
          >
            {t('pol.routing.addClassification')}
          </Button>
        </Space>
      ) : undefined}
    >
      {localEditable && !prerequisites.ready && (
        <Notice
          tone="warning"
          title={prereqTitle}
          description={t('pol.routing.prereqHint')}
          action={(
            <Space size={6} wrap>
              {!prerequisites.hasOutbounds && (
                <Button size="sm" onClick={onGoSources}>{t('pol.routing.goSources')}</Button>
              )}
              {!prerequisites.hasRuleSets && (
                <Button size="sm" onClick={onGoRuleSets}>{t('pol.routing.goRuleSets')}</Button>
              )}
            </Space>
          )}
        />
      )}
      {draft.mode === 'overlay' && localFinal && (
        <Notice
          tone="warning"
          title={t('pol.validation.localFinalNotAllowed')}
          action={(
            <Button size="sm" disabled={busy} onClick={onRemoveIllegalFinal}>
              {t('pol.routing.removeIllegalFinal')}
            </Button>
          )}
        />
      )}
      {draft.mode === 'overlay' && (
        <Notice tone="info" title={t('pol.routing.localFirst')} />
      )}
      {draft.mode === 'follow' && (
        <Notice
          tone="info"
          title={t('pol.routing.followReadonly')}
          description={localRules.length > 0
            ? t('pol.routing.dormantLocal', { count: localRules.length })
            : undefined}
        />
      )}

      {localEditable && (
        <>
          <div className="section-toolbar">
            <strong>{t('pol.routing.localLayer')}</strong>
            <span className="muted">{t('pol.routing.classificationCount', { count: conditionalRules.length })}</span>
          </div>
          {conditionalRules.length === 0 ? (
            <span className="muted">{t('pol.routing.emptyClassifications')}</span>
          ) : (
            conditionalRules.map((rule, index) => (
              <OrderRow
                key={`${rule.id}-${index}`}
                index={index}
                count={movableCount}
                disabled={busy}
                onMove={(to) => onMoveRule(index, to)}
                onRemove={() => onRemoveRule(rule.id)}
                leading={<span className="muted">{index + 1}</span>}
              >
                <div className="rule-form">
                  <div className="field-columns">
                    <Field label={t('pol.field.classificationName')}>
                      <Input
                        value={rule.name}
                        disabled={busy}
                        placeholder={t('pol.field.classificationName')}
                        onChange={(event) => onChangeRule(rule.id, { name: event.target.value })}
                      />
                    </Field>
                    <Field label={t('pol.field.outbound')}>
                      <OutboundSelect
                        value={rule.outbound}
                        options={outboundOptions}
                        labelForRef={outboundLabel}
                        disabled={busy}
                        placeholder={t('cfg.config.binding.pick')}
                        onChange={(outbound) => {
                          if (outbound) onChangeRule(rule.id, { outbound });
                        }}
                      />
                    </Field>
                  </div>
                  <Field
                    label={t('pol.field.ruleSets')}
                    hint={t('pol.routing.ruleSetOrderHint')}
                  >
                    <div className="rule-set-order">
                      {(rule.ruleSetIds ?? []).length === 0 ? (
                        <span className="muted">{t('pol.routing.noRuleSetsSelected')}</span>
                      ) : (
                        (rule.ruleSetIds ?? []).map((ruleSetId, orderIndex) => (
                          <OrderRow
                            key={ruleSetId}
                            index={orderIndex}
                            count={(rule.ruleSetIds ?? []).length}
                            disabled={busy}
                            onMove={(to) => onMoveRuleSet(rule.id, orderIndex, to)}
                            onRemove={() => onRemoveRuleSet(rule.id, ruleSetId)}
                            leading={<span className="muted">{orderIndex + 1}</span>}
                          >
                            <span className={ruleSetById.has(ruleSetId) ? 'rule-set-order-name' : 'rule-set-order-name muted'}>
                              {ruleSetById.get(ruleSetId) ?? t('pol.routing.missingRuleSet')}
                            </span>
                          </OrderRow>
                        ))
                      )}
                      <RuleSetSelect
                        ruleSets={ruleSets.filter((set) => !(rule.ruleSetIds ?? []).includes(set.id))}
                        value={null}
                        disabled={busy}
                        placeholder={t('pol.routing.addRuleSet')}
                        onChange={(ids) => onAddRuleSets(rule.id, Array.isArray(ids) ? ids : [ids])}
                      />
                    </div>
                  </Field>
                </div>
              </OrderRow>
            ))
          )}
        </>
      )}

      {draft.mode !== 'replace' && (
        <>
          <div className="section-toolbar">
            <strong>{t('pol.routing.subscriptionLayer')}</strong>
            <span className="muted">{t('pol.routing.classificationCount', { count: subscriptionRules.length })}</span>
          </div>
          {subscriptionRules.length === 0 ? (
            <span className="muted">{t('pol.routing.emptySubscription')}</span>
          ) : (
            subscriptionRules.map((rule, index) => (
              <OrderRow
                key={`subscription-${rule.id}-${index}`}
                index={index}
                count={subscriptionRules.length}
                readonly
                leading={<span className="muted">{subscriptionOffset + index + 1}</span>}
                extraActions={(
                  <Space size={6}>
                    <Pill tone="accent">{outboundLabel(rule.outbound)}</Pill>
                    {rule.isFinal && <Pill tone="muted">{t('pol.routing.finalBadge')}</Pill>}
                  </Space>
                )}
              >
                <div className="rule-form">
                  <strong>{rule.name}</strong>
                  {!rule.isFinal && <Metadata items={ruleSetNames(rule)} />}
                </div>
              </OrderRow>
            ))
          )}
        </>
      )}
    </SectionGroup>
  );
}

/** Rule source and fallback settings for the owning configuration. */
export function RoutingModeSection({
  mode,
  hasOrigin,
  originText,
  modeHint,
  modeNotice,
  busy,
  finalOutbound,
  outboundOptions,
  outboundLabel,
  onMode,
  onFinalOutbound,
  onClearModeNotice,
}: {
  mode: string;
  finalOutbound?: Ref | null;
  outboundOptions: { value: string; label: string }[];
  outboundLabel: (ref?: Ref | null) => string;
  onFinalOutbound: (ref: Ref) => void;
  hasOrigin: boolean;
  originText: string;
  modeHint: string;
  modeNotice: string;
  busy: boolean;
  onMode: (mode: string) => void;
  onClearModeNotice: () => void;
}) {
  return (
    <SectionGroup title={t('pol.routing.modeSection')} surface="card">
      <div className="field-columns">
        <Field label={t('pol.routing.modeLabel')}>
          <Select
            value={mode}
            disabled={busy}
            options={[
              { value: 'replace', label: t('cfg.owned.policy.replace') },
              { value: 'overlay', label: t('cfg.owned.policy.overlay'), disabled: !hasOrigin },
              { value: 'follow', label: t('pol.routing.follow'), disabled: !hasOrigin },
            ]}
            onChange={onMode}
          />
        </Field>
        {mode === 'replace' && (
          <Field label={t('pol.routing.defaultOutbound')} hint={t('pol.routing.defaultOutboundHint')}>
            <OutboundSelect
              value={finalOutbound}
              options={outboundOptions}
              labelForRef={outboundLabel}
              disabled={busy}
              placeholder={t('cfg.config.binding.pick')}
              onChange={(outbound) => {
                if (outbound) onFinalOutbound(outbound);
              }}
            />
          </Field>
        )}
      </div>
      {hasOrigin && <Metadata items={[originText]} />}
      <Notice
        tone={modeNotice ? 'success' : (hasOrigin ? 'info' : 'warning')}
        title={modeNotice || (hasOrigin ? modeHint : t('pol.routing.originRequired'))}
        closable={Boolean(modeNotice)}
        onClose={onClearModeNotice}
      />
    </SectionGroup>
  );
}
