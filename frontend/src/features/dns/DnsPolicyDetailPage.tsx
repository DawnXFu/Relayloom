import { useEffect, useMemo, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { Space } from 'antd';
import { CopyOutlined, DeleteOutlined, SaveOutlined, UndoOutlined } from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { PolicyService } from '../../bindings/relayloom/internal/desktop';
import type {
  Configuration,
  DnsPolicy,
  DNSDefinition,
  DNSMatch,
  DNSResolver,
  RuleSet,
} from '../../bindings/relayloom/internal/domain/resources/models';
import { failureMessage, read } from '../../shared/api';
import { t } from '../../shared/i18nCore';
import { invalidateScopes, queryKeys, queryScope } from '../../shared/queryKeys';
import { dnsRuleSetApplicable } from '../../shared/rulePack';
import { useVersionedDraft } from '../../shared/useVersionedDraft';
import { useWorkbench } from '../../shared/workbench';
import { ConfirmImpactModal, SectionGroup, UsageList } from '../../ui/patterns';
import type { ConfirmCard, UsageListItem } from '../../ui/patterns';
import { Button, Metadata, Notice, Pill } from '../../ui/primitives';
import { ObjectDetailPage } from '../../ui/templates';
import { bindingStateTone, mapPolicyUsage } from '../routing/presentation/routingViewModels';
import {
  DnsDefaultResolverSection,
  DnsMatchesSection,
  DnsModeSection,
  DnsResolversSection,
} from './DnsPolicySections';
import { newResolverId, resolverSelectOptions } from './dnsSelectors';
import {
  asDnsDefinition,
  cloneDnsPolicy,
  dnsDraftIssues,
  dnsLayerSwitch,
  dnsModeHint,
  dnsOriginText,
  newDnsPolicy,
  persistDnsPolicy,
} from './dnsEditor';
import {
  dnsHasOrigin,
  dnsModeLabel,
  dnsUpstreamMissing,
  formatDnsIssues,
  insertDnsMatch,
  insertDnsResolver,
  makeDnsMatch,
  makeDnsResolver,
  moveDnsMatch,
  moveDnsResolver,
  projectDnsDefinition,
  removeDnsMatch,
  removeDnsResolver,
  setDnsDefaultResolver,
  updateDnsMatch,
  updateDnsResolver,
} from './presentation/dnsViewModels';
import type { DnsDefinitionLike, DnsIssue } from './presentation/dnsViewModels';

/**
 * Full-page DNS policy editor. Kept separate so the draft/query lifecycle
 * remounts cleanly when the selected policy changes.
 */
export function DnsPolicyDetailPage({
  policy,
  creating,
  backLabel,
  onBack,
  onCopy,
  onDelete,
  onCreated,
  ruleSets,
  ruleSetsReady,
  configurations,
  loading,
  externalNotice,
  externalBusy = false,
}: {
  policy?: DnsPolicy;
  creating: boolean;
  backLabel: string;
  onBack: () => void;
  onCopy: (policy: DnsPolicy) => void;
  onDelete: (policy: DnsPolicy) => void;
  onCreated: (policy: DnsPolicy) => void;
  ruleSets: RuleSet[];
  ruleSetsReady: boolean;
  configurations: Configuration[];
  loading: boolean;
  externalNotice?: ReactNode;
  externalBusy?: boolean;
}) {
  const client = useQueryClient();
  const wb = useWorkbench();

  const [initial] = useState<DnsPolicy>(() => cloneDnsPolicy(policy ?? newDnsPolicy()));
  const [showValidation, setShowValidation] = useState(false);
  const [savedNotice, setSavedNotice] = useState('');
  const [modeNotice, setModeNotice] = useState('');
  const [modeConfirm, setModeConfirm] = useState<ConfirmCard>();
  const explicitSave = useRef(false);

  const draftState = useVersionedDraft<DnsPolicy>(initial, {
    beforeSave: (next, prior) => {
      if (issuesFor(next, prior).length > 0) {
        setShowValidation(true);
        return false;
      }
      return true;
    },
    save: async (next, prior) => {
      const notify = explicitSave.current && !creating;
      explicitSave.current = false;
      const saved = await persistDnsPolicy({ client, policy, creating, next, prior, onCreated });
      setShowValidation(false);
      setSavedNotice(notify ? t('pol.dns.notice.saved') : '');
      return saved;
    },
    onConflict: () => {
      void client.invalidateQueries({ queryKey: queryScope.dnsPolicies });
    },
    discard: () => {
      draftState.reset();
      setShowValidation(false);
      setSavedNotice('');
      setModeNotice('');
      setModeConfirm(undefined);
    },
  });
  const { draft, baseline, dirty, saving, conflict } = draftState;

  const localDef = useMemo(() => asDnsDefinition(draft.localDns), [draft.localDns]);
  const subscriptionDef = useMemo(
    () => asDnsDefinition(draft.subscriptionDns),
    [draft.subscriptionDns],
  );
  const projection = projectDnsDefinition(draft);
  const editable = projection.editable;
  const activeDef = projection.layer === 'subscription' ? subscriptionDef : localDef;
  const activeResolvers = activeDef.resolvers ?? [];
  const activeMatches = activeDef.matches ?? [];
  const localResolvers = localDef.resolvers ?? [];
  const localMatches = localDef.matches ?? [];
  const hasOrigin = dnsHasOrigin(draft);
  const upstreamMissing = dnsUpstreamMissing(draft);
  const activeDefaultId = activeDef.defaultResolverId ?? '';
  const defaultMissing = Boolean(activeDefaultId)
    && !activeResolvers.some((resolver) => resolver.id === activeDefaultId);

  const applicableRuleSets = useMemo(
    () => ruleSets.filter((set) => dnsRuleSetApplicable(set)),
    [ruleSets],
  );
  const ruleSetById = useMemo(
    () => new Map(ruleSets.map((set) => [set.id, set.name])),
    [ruleSets],
  );
  const activeResolverById = useMemo(
    () => new Map(activeResolvers.map((resolver) => [resolver.id, resolver])),
    [activeResolvers],
  );

  const usageQuery = useQuery({
    queryKey: queryKeys.dnsUsage(policy?.id),
    queryFn: () => read(PolicyService.GetPolicyUsage({ kind: 'dns_policy', id: policy?.id ?? '' })),
    enabled: Boolean(policy?.id),
  });

  function issuesFor(next: DnsPolicy, prior: DnsPolicy): DnsIssue[] {
    return dnsDraftIssues(next, creating ? undefined : prior, ruleSetsReady ? ruleSets : undefined);
  }

  const issues: DnsIssue[] = useMemo(
    () => issuesFor(draft, baseline),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [draft, baseline, ruleSets, ruleSetsReady, creating],
  );
  const locked = saving || externalBusy;

  useEffect(() => {
    // Adopt an externally refreshed revision only while the draft is untouched.
    if (policy) draftState.adopt(cloneDnsPolicy(policy));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [policy?.id, policy?.revision]);

  useEffect(() => {
    setShowValidation(false);
    setSavedNotice('');
    setModeNotice('');
    setModeConfirm(undefined);
  }, [policy?.id]);

  function saveExplicitly() {
    explicitSave.current = true;
    void draftState.save();
  }

  function setLocal(next: DnsDefinitionLike) {
    draftState.setDraft({ ...draft, localDns: asDnsDefinition(next) });
  }

  function changeMode(nextMode: string) {
    if (nextMode === draft.mode) return;
    if (nextMode === 'local' || nextMode === 'follow') {
      setModeConfirm({
        title: t(nextMode === 'local' ? 'pol.dns.switchLocalTitle' : 'pol.dns.switchFollowTitle'),
        description: t(nextMode === 'local'
          ? 'pol.dns.switchLocalDescription'
          : 'pol.dns.switchFollowDescription'),
        tone: 'warning',
        confirmText: t(nextMode === 'local'
          ? 'pol.dns.switchLocalAction'
          : 'pol.dns.switchFollowAction'),
        onConfirm: async () => {
          const { next, notice } = dnsLayerSwitch(draft, nextMode, subscriptionDef);
          draftState.setDraft(next);
          setModeNotice(notice);
        },
      });
      return;
    }
    draftState.setDraft({ ...draft, mode: nextMode });
  }

  function addResolver() {
    const resolver = makeDnsResolver(newResolverId);
    let next = insertDnsResolver(localDef, resolver);
    if (!next.defaultResolverId) next = setDnsDefaultResolver(next, resolver.id);
    setLocal(next);
  }

  function addMatch() {
    setLocal(insertDnsMatch(localDef, makeDnsMatch({
      ruleSetId: applicableRuleSets[0]?.id ?? '',
      resolverId: localDef.defaultResolverId || localResolvers[0]?.id || '',
    })));
  }

  const originText = dnsOriginText(draft, configurations);
  const modeHint = dnsModeHint(draft.mode);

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
            {formatDnsIssues(issues).map((message, index) => <li key={index}>{message}</li>)}
          </ul>
        )}
      />
    )
    : undefined;

  return (
    <>
      <ObjectDetailPage
        title={creating ? t('pol.dns.newTitle') : (policy?.name ?? draft.name)}
        description={t('pol.dns.detailDescription')}
        status={(
          <Space size={6} wrap>
            <Pill tone="accent">{dnsModeLabel(draft.mode, hasOrigin)}</Pill>
            {upstreamMissing && <Pill tone="warn">{t('pol.dns.noUpstream')}</Pill>}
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
                      if (policy) draftState.replace(cloneDnsPolicy(policy));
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
        <DnsModeSection
          name={draft.name}
          mode={draft.mode}
          hasOrigin={hasOrigin}
          localEnabled={Boolean(localDef.enabled)}
          originText={originText}
          modeHint={modeHint}
          modeNotice={modeNotice}
          locked={locked}
          onName={(name) => draftState.setDraft({ ...draft, name })}
          onMode={changeMode}
          onLocalEnabled={(enabled) => setLocal({ ...localDef, enabled })}
          onClearModeNotice={() => setModeNotice('')}
        />

        <DnsDefaultResolverSection
          editable={editable}
          locked={locked}
          defaultResolverId={activeDefaultId}
          options={resolverSelectOptions(activeResolvers, activeDefaultId)}
          defaultMissing={defaultMissing}
          onChange={(id) => editable && setLocal(setDnsDefaultResolver(localDef, id))}
        />

        <DnsResolversSection
          editable={editable}
          locked={locked}
          activeResolvers={activeResolvers}
          localResolvers={localResolvers}
          follow={draft.mode === 'follow'}
          activeResolverById={activeResolverById}
          onAdd={addResolver}
          onUpdate={(id: string, patch: Partial<DNSResolver>) => {
            setLocal(updateDnsResolver(localDef, id, patch));
          }}
          onRemove={(id) => setLocal(removeDnsResolver(localDef, id))}
          onMove={(from, to) => setLocal(moveDnsResolver(localDef, from, to))}
        />

        <DnsMatchesSection
          editable={editable}
          locked={locked}
          activeMatches={activeMatches}
          localMatches={localMatches}
          follow={draft.mode === 'follow'}
          applicableRuleSets={applicableRuleSets}
          ruleSetById={ruleSetById}
          activeResolverById={activeResolverById}
          activeResolvers={activeResolvers}
          localResolvers={localResolvers}
          onAdd={addMatch}
          onUpdate={(index: number, patch: Partial<DNSMatch>) => {
            setLocal(updateDnsMatch(localDef, index, patch));
          }}
          onRemove={(index) => setLocal(removeDnsMatch(localDef, index))}
          onMove={(from, to) => setLocal(moveDnsMatch(localDef, from, to))}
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
                    returnTo: { page: 'dns', objectId: policy.id },
                  });
                }}
              />
            )}
          </SectionGroup>
        )}
      </ObjectDetailPage>

      <ConfirmImpactModal card={modeConfirm} close={() => setModeConfirm(undefined)} />
    </>
  );
}
