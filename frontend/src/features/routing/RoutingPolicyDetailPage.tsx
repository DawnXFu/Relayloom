import { useEffect, useMemo, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { Space } from 'antd';
import { DeleteOutlined, SaveOutlined, UndoOutlined } from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import type {
  Configuration,
  Ref,
  RoutingPolicy,
  RoutingRule,
  RuleSet,
} from '../../bindings/relayloom/internal/domain/resources/models';
import { t } from '../../shared/i18nCore';
import { queryScope } from '../../shared/queryKeys';
import { useVersionedDraft } from '../../shared/useVersionedDraft';
import { useWorkbench } from '../../shared/workbench';
import { ResourceLink } from '../../ui/patterns';
import { Button, Notice, Pill } from '../../ui/primitives';
import { ObjectDetailPage } from '../../ui/templates';
import { useConfigOutbounds } from '../../shared/outbound';
import {
  formatRoutingIssues,
  insertLocalRule,
  localLayerEditable,
  makeFinalRule,
  makeLocalRule,
  moveLocalRule,
  removeLocalRule,
  routingHasOrigin,
  routingModeLabel,
  routingPrerequisites,
  routingUpstreamMissing,
  stripLocalFinal,
  switchRoutingMode,
  validateRoutingDraft,
} from './presentation/routingViewModels';
import type { RoutingIssue } from './presentation/routingViewModels';
import {
  cloneRoutingPolicy,
  newRoutingPolicy,
  persistRoutingPolicy,
  routingModeHint,
  routingOriginText,
} from './routingEditor';
import { RoutingModeSection, RoutingRulesSection } from './RoutingPolicySections';

function newRuleId(): string {
  const random = typeof crypto !== 'undefined' && 'randomUUID' in crypto
    ? crypto.randomUUID()
    : Math.random().toString(36).slice(2);
  return `cat-${random}`;
}

function defaultOutboundFor(config: Configuration): Ref {
  const firstGroup = config.groups?.[0];
  if (firstGroup?.id) return { kind: 'group', id: firstGroup.id };
  return { kind: 'builtin', id: 'DIRECT' };
}

/**
 * Full-page configuration-private routing policy editor.
 * Every rule edits its RuleSets and concrete Outbound directly within ownerConfig.
 */
export function RoutingPolicyDetailPage({
  ownerConfig,
  policy,
  creating,
  backLabel,
  onBack,
  onDelete,
  onCreated,
  ruleSets,
  configurations,
  loading,
  externalNotice,
  externalBusy = false,
}: {
  ownerConfig: Configuration;
  policy?: RoutingPolicy;
  creating: boolean;
  backLabel: string;
  onBack: () => void;
  onDelete: (policy: RoutingPolicy) => void;
  onCreated: (policy: RoutingPolicy) => void;
  ruleSets: RuleSet[];
  configurations: Configuration[];
  loading: boolean;
  externalNotice?: ReactNode;
  externalBusy?: boolean;
}) {
  const client = useQueryClient();
  const wb = useWorkbench();
  const { refLabel, outboundOptions } = useConfigOutbounds(ownerConfig, ['DIRECT', 'REJECT']);

  const [initial] = useState<RoutingPolicy>(() => cloneRoutingPolicy(
    policy ?? newRoutingPolicy(ownerConfig.id, ownerConfig.name, defaultOutboundFor(ownerConfig)),
  ));
  const [savedNotice, setSavedNotice] = useState('');
  const [showValidation, setShowValidation] = useState(false);
  const [modeNotice, setModeNotice] = useState('');
  const explicitSave = useRef(false);

  const draftState = useVersionedDraft<RoutingPolicy>(initial, {
    beforeSave: (next) => {
      if (validateRoutingDraft(next).length > 0) {
        setShowValidation(true);
        return false;
      }
      return true;
    },
    save: async (next, prior) => {
      const notify = explicitSave.current && !creating;
      explicitSave.current = false;
      const withOwner: RoutingPolicy = { ...next, configId: ownerConfig.id };
      const saved = await persistRoutingPolicy({ client, policy, creating, next: withOwner, prior, onCreated });
      setShowValidation(false);
      setSavedNotice(notify ? t('pol.notice.saved') : '');
      return saved;
    },
    onConflict: () => {
      void client.invalidateQueries({ queryKey: queryScope.routingPolicies });
    },
    discard: () => {
      draftState.reset();
      setShowValidation(false);
      setSavedNotice('');
      setModeNotice('');
    },
  });
  const { draft, dirty, saving, conflict } = draftState;

  const hasOrigin = routingHasOrigin(draft);
  const upstreamMissing = routingUpstreamMissing(draft);
  const localEditable = localLayerEditable(draft.mode);
  const issues: RoutingIssue[] = useMemo(() => validateRoutingDraft(draft), [draft]);
  const prerequisites = useMemo(
    () => routingPrerequisites(ownerConfig, ruleSets.length),
    [ownerConfig, ruleSets.length],
  );

  const finalRule = (draft.localRules ?? []).find((rule) => rule.isFinal);

  useEffect(() => {
    if (policy) draftState.adopt(cloneRoutingPolicy(policy));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [policy?.id, policy?.revision]);

  useEffect(() => {
    setSavedNotice('');
    setShowValidation(false);
    setModeNotice('');
  }, [policy?.id, ownerConfig.id]);

  function saveExplicitly() {
    explicitSave.current = true;
    void draftState.save(creating);
  }

  function changeMode(nextMode: string) {
    if (nextMode === draft.mode) return;
    draftState.setDraft(switchRoutingMode(draft, nextMode) as RoutingPolicy);
    if (nextMode === 'follow') setModeNotice(t('pol.routing.modeNoticeFollow'));
    else if (nextMode === 'overlay') setModeNotice(t('pol.routing.modeNoticeOverlay'));
    else setModeNotice(t('pol.routing.modeNoticeReplace'));
  }

  function updateLocalRule(id: string, patch: Partial<RoutingRule>) {
    draftState.setDraft({
      ...draft,
      localRules: (draft.localRules ?? []).map((rule) => (
        rule.id === id ? { ...rule, ...patch } : rule
      )),
    });
  }

  function moveRule(from: number, to: number) {
    draftState.setDraft({ ...draft, localRules: moveLocalRule(draft.localRules ?? [], from, to) as RoutingRule[] });
  }

  function removeRule(id: string) {
    draftState.setDraft({ ...draft, localRules: removeLocalRule(draft.localRules ?? [], id) as RoutingRule[] });
  }

  function addClassification() {
    const rule = makeLocalRule(newRuleId(), t('pol.routing.newClassificationName'), defaultOutboundFor(ownerConfig)) as RoutingRule;
    draftState.setDraft({
      ...draft,
      localRules: insertLocalRule(draft.localRules ?? [], rule) as RoutingRule[],
    });
  }

  function setFinalOutbound(outbound: Ref) {
    if (finalRule) {
      updateLocalRule(finalRule.id, { outbound });
      return;
    }
    const rule = makeFinalRule(newRuleId(), t('pol.routing.defaultFinalName'), outbound) as RoutingRule;
    draftState.setDraft({
      ...draft,
      localRules: insertLocalRule(draft.localRules ?? [], rule) as RoutingRule[],
    });
  }

  function removeIllegalLocalFinal() {
    draftState.setDraft({
      ...draft,
      localRules: stripLocalFinal(draft.localRules ?? []) as RoutingRule[],
    });
    setModeNotice(t('pol.routing.illegalFinalRemoved'));
  }

  const returnToHere = {
    page: 'routing' as const,
    configScopeId: ownerConfig.id,
    ...(policy?.id ? { objectId: policy.id } : {}),
  };

  const validationNotice = issues.length > 0 && (dirty || showValidation || !creating)
    ? (
      <Notice
        tone="error"
        title={t('pol.validation.title')}
        description={(
          <ul className="rl-notice-list">
            {formatRoutingIssues(issues).map((message, index) => <li key={index}>{message}</li>)}
          </ul>
        )}
      />
    )
    : undefined;

  const locked = saving || externalBusy;

  return (
    <ObjectDetailPage
      title={creating ? t('pol.routing.newTitle') : (policy?.name ?? draft.name)}
      description={t('pol.routing.ownerDescription', { name: ownerConfig.name })}
      status={(
        <Space size={6} wrap>
          <Pill tone="accent">{routingModeLabel(draft.mode, hasOrigin)}</Pill>
          <ResourceLink
            label={ownerConfig.name}
            onClick={() => wb.navigate({ page: 'configurations', objectId: ownerConfig.id, returnTo: returnToHere })}
          />
          {upstreamMissing && <Pill tone="warn">{t('pol.routing.noUpstream')}</Pill>}
        </Space>
      )}
      back={{ label: backLabel, onClick: onBack }}
      actions={(
        <Space wrap>
          <Button
            size="sm"
            variant="primary"
            icon={<SaveOutlined />}
            loading={saving}
            disabled={(!creating && !dirty) || locked || issues.length > 0}
            onClick={saveExplicitly}
          >
            {t('common.save')}
          </Button>
          <Button
            size="sm"
            icon={<UndoOutlined />}
            disabled={!dirty || locked}
            onClick={() => draftState.reset()}
          >
            {t('pol.routing.revert')}
          </Button>
          {!creating && policy && (
            <Button
              size="sm"
              variant="danger"
              icon={<DeleteOutlined />}
              disabled={locked}
              onClick={() => wb.guard(() => onDelete(policy))}
            >
              {t('pol.action.delete')}
            </Button>
          )}
        </Space>
      )}
      notice={
        <>
          {externalNotice}
          {validationNotice}
          {conflict && (
            <Notice
              tone="error"
              title={t('pol.error.revisionConflict')}
              action={(
                <Button
                  size="sm"
                  onClick={() => {
                    if (policy) draftState.replace(cloneRoutingPolicy(policy));
                    setShowValidation(false);
                  }}
                >
                  {t('pol.action.reload')}
                </Button>
              )}
              closable
              onClose={() => draftState.clearConflict()}
            />
          )}
          {draftState.error != null && (
            <Notice
              tone="error"
              title={draftState.error}
              description={draftState.fieldIssues.length > 0 ? (
                <ul className="rl-notice-list">
                  {draftState.fieldIssues.map((issue) => (
                    <li key={issue.path}>{issue.message}</li>
                  ))}
                </ul>
              ) : undefined}
              closable
              onClose={() => draftState.clearError()}
            />
          )}
          {savedNotice && (
            <Notice
              tone="success"
              title={savedNotice}
              closable
              onClose={() => setSavedNotice('')}
            />
          )}
        </>
      }
      loading={loading}
    >
      <RoutingModeSection
        name={draft.name}
        mode={draft.mode}
        hasOrigin={hasOrigin}
        originText={routingOriginText(draft, configurations)}
        modeHint={routingModeHint(draft.mode)}
        modeNotice={modeNotice}
        busy={locked}
        finalOutbound={finalRule?.outbound}
        outboundOptions={outboundOptions}
        outboundLabel={refLabel}
        onFinalOutbound={setFinalOutbound}
        onName={(name) => draftState.setDraft({ ...draft, name })}
        onMode={changeMode}
        onClearModeNotice={() => setModeNotice('')}
      />

      <RoutingRulesSection
        draft={draft}
        ruleSets={ruleSets}
        outboundOptions={outboundOptions}
        outboundLabel={refLabel}
        prerequisites={prerequisites}
        busy={locked}
        localEditable={localEditable}
        onChangeRule={updateLocalRule}
        onMoveRule={moveRule}
        onRemoveRule={removeRule}
        onAddClassification={addClassification}
        onRemoveIllegalFinal={removeIllegalLocalFinal}
        onGoSources={() => wb.navigate({ page: 'sources', configScopeId: ownerConfig.id, returnTo: returnToHere })}
        onGoRuleSets={() => wb.navigate({ page: 'rulesets', returnTo: returnToHere })}
      />
    </ObjectDetailPage>
  );
}
