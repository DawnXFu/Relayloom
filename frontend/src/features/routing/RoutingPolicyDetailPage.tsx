import { useEffect, useMemo, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { Space } from 'antd';
import { CopyOutlined, DeleteOutlined, SaveOutlined, UndoOutlined } from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { PolicyService } from '../../bindings/relayloom/internal/desktop';
import type {
  Configuration,
  RoutingPolicy,
  RoutingRule,
  RuleSet,
} from '../../bindings/relayloom/internal/domain/resources/models';
import { failureMessage, read } from '../../shared/api';
import { t } from '../../shared/i18nCore';
import { queryKeys, queryScope } from '../../shared/queryKeys';
import { useVersionedDraft } from '../../shared/useVersionedDraft';
import { useWorkbench } from '../../shared/workbench';
import { SectionGroup, UsageList } from '../../ui/patterns';
import type { UsageListItem } from '../../ui/patterns';
import { Button, Metadata, Notice, Pill } from '../../ui/primitives';
import { ObjectDetailPage } from '../../ui/templates';
import { bindingStateTone, mapPolicyUsage } from './presentation/routingViewModels';
import {
  insertLocalRule,
  localLayerEditable,
  makeFinalRule,
  makeLocalRule,
  moveLocalRule,
  removeLocalRule,
  routingHasOrigin,
  routingModeLabel,
  routingUpstreamMissing,
  stripLocalFinal,
  switchRoutingMode,
  validateRoutingDraft,
  formatRoutingIssues,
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

/**
 * Full-page routing policy editor. Kept separate so the draft/query lifecycle
 * remounts cleanly when the selected policy changes.
 */
export function RoutingPolicyDetailPage({
  policy,
  creating,
  backLabel,
  onBack,
  onCopy,
  onDelete,
  onCreated,
  ruleSets,
  configurations,
  loading,
  externalNotice,
  externalBusy = false,
}: {
  policy?: RoutingPolicy;
  creating: boolean;
  backLabel: string;
  onBack: () => void;
  onCopy: (policy: RoutingPolicy) => void;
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

  const [initial] = useState<RoutingPolicy>(() => cloneRoutingPolicy(policy ?? newRoutingPolicy()));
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
      const saved = await persistRoutingPolicy({ client, policy, creating, next, prior, onCreated });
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
  const { draft, baseline, dirty, saving, conflict } = draftState;

  const hasOrigin = routingHasOrigin(draft);
  const upstreamMissing = routingUpstreamMissing(draft);
  const localEditable = localLayerEditable(draft.mode);
  const issues: RoutingIssue[] = useMemo(() => validateRoutingDraft(draft), [draft]);

  const usageQuery = useQuery({
    queryKey: queryKeys.routingUsage(policy?.id),
    queryFn: () => read(PolicyService.GetPolicyUsage({ kind: 'routing_policy', id: policy?.id ?? '' })),
    enabled: Boolean(policy?.id),
  });

  useEffect(() => {
    // Adopt an externally refreshed revision only while the draft is untouched.
    if (policy) draftState.adopt(cloneRoutingPolicy(policy));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [policy?.id, policy?.revision]);

  useEffect(() => {
    // Reset transient notices when the edited object changes; the parent keys
    // this component by policy id so the draft state itself remounts.
    setSavedNotice('');
    setShowValidation(false);
    setModeNotice('');
  }, [policy?.id]);

  function saveExplicitly() {
    explicitSave.current = true;
    void draftState.save();
  }

  function changeMode(nextMode: string) {
    if (nextMode === draft.mode) return;
    // Shared with the unit tests so the replace -> overlay Final strip is
    // exercised through the same function the page uses.
    draftState.setDraft(switchRoutingMode(draft, nextMode));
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
    draftState.setDraft({ ...draft, localRules: moveLocalRule(draft.localRules ?? [], from, to) });
  }

  function removeRule(id: string) {
    draftState.setDraft({ ...draft, localRules: removeLocalRule(draft.localRules ?? [], id) });
  }

  function addClassification() {
    const rule = makeLocalRule(newRuleId(), t('pol.routing.newClassificationName'));
    draftState.setDraft({
      ...draft,
      localRules: insertLocalRule(draft.localRules ?? [], rule),
    });
  }

  function addFinal() {
    const rule = makeFinalRule(newRuleId(), t('pol.routing.defaultFinalName'));
    draftState.setDraft({
      ...draft,
      localRules: insertLocalRule(draft.localRules ?? [], rule),
    });
  }

  /** Explicit repair for an already persisted overlay policy, never silent. */
  function removeIllegalLocalFinal() {
    draftState.setDraft({
      ...draft,
      localRules: stripLocalFinal(draft.localRules ?? []),
    });
    setModeNotice(t('pol.routing.illegalFinalRemoved'));
  }

  const usageItems: UsageListItem[] = mapPolicyUsage(usageQuery.data).map((item) => ({
    id: item.id,
    title: item.configName,
    subtitle: (
      <Metadata
        items={[
          item.stateLabel,
          item.targets.length > 0
            ? t('pol.usage.targets', { targets: item.targets.join(t('common.listSeparator')) })
            : undefined,
        ]}
      />
    ),
    status: <Pill tone={bindingStateTone(item.bindingState)}>{item.stateLabel}</Pill>,
  }));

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
      description={t('pol.routing.detailDescription')}
      status={(
        <Space size={6} wrap>
          <Pill tone="accent">{routingModeLabel(draft.mode, hasOrigin)}</Pill>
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
            disabled={!dirty || locked || issues.length > 0}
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
            <>
              <Button
                size="sm"
                icon={<CopyOutlined />}
                disabled={locked}
                onClick={() => wb.guard(() => onCopy(policy))}
              >
                {t('pol.action.copy')}
              </Button>
              <Button
                size="sm"
                variant="danger"
                icon={<DeleteOutlined />}
                disabled={locked}
                onClick={() => wb.guard(() => onDelete(policy))}
              >
                {t('pol.action.delete')}
              </Button>
            </>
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
        onName={(name) => draftState.setDraft({ ...draft, name })}
        onMode={changeMode}
        onClearModeNotice={() => setModeNotice('')}
      />

      <RoutingRulesSection
        draft={draft}
        ruleSets={ruleSets}
        busy={locked}
        localEditable={localEditable}
        onChangeRule={updateLocalRule}
        onMoveRule={moveRule}
        onRemoveRule={removeRule}
        onAddClassification={addClassification}
        onAddFinal={addFinal}
        onRemoveIllegalFinal={removeIllegalLocalFinal}
      />

      {!creating && (
        <SectionGroup title={t('pol.routing.usageSection')} surface="card">
          {usageQuery.error != null ? (
            <Notice tone="error" title={failureMessage(usageQuery.error)} />
          ) : usageQuery.isPending ? (
            <span className="muted">{t('app.loading')}</span>
          ) : (
            <UsageList
              items={usageItems}
              emptyText={t('pol.page.noDirectRefs')}
              onOpen={(item) => {
                if (!policy) return;
                wb.navigate({
                  page: 'configurations',
                  objectId: item.id,
                  returnTo: { page: 'routing', objectId: policy.id },
                });
              }}
            />
          )}
        </SectionGroup>
      )}
    </ObjectDetailPage>
  );
}
