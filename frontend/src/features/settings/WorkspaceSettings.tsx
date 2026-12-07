import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ConfigService, WorkspaceService } from '../../bindings/relayloom/internal/desktop';
import type { DetectionTarget, RestorePreview, SettingsUpdate, WorkspaceSettings } from '../../bindings/relayloom/internal/desktop/models';
import type { GeoSettings } from '../../bindings/relayloom/internal/application/generation/models';
import { RelayloomLogo } from '../../ui/foundation/RelayloomLogo';
import { failureMessage, read } from '../../shared/api';
import { defaultGeoSettings, geoSettingsIssue } from '../../shared/geo';
import { isLocale, resolveLanguage, t, useI18n } from '../../shared/i18n';
import { queryKeys, queryScope, invalidateScopes } from '../../shared/queryKeys';
import { defaultDetectionTargets, draftChanged } from '../../shared/presentation';
import { useAction, useDraftGuard, useWorkbench } from '../../shared/workbench';
import { ConfirmImpactModal, DetailModal, SectionGroup } from '../../ui/patterns';
import type { ConfirmCard } from '../../ui/patterns';
import { Button, Notice } from '../../ui/primitives';
import { SettingsPage } from '../../ui/templates';
import { AppearanceSetting } from './AppearanceSetting';
import { KernelManagerCard } from './KernelManagerCard';
import { LicenseModal } from './LicenseModal';
import {
  DataSettingsSection,
  GeneralSettingsSection,
  GeoSettingsSection,
  SettingRow,
  SubscriptionSettingsSection,
} from './SettingsSections';
import { TargetManager } from './TargetManager';

const settingsKey = queryKeys.workspaceSettings();
const deliveryKey = queryKeys.subscriptionServer();
const defaultDetectionUrl = 'https://www.gstatic.com/generate_204';

function toDraft(settings: WorkspaceSettings): SettingsUpdate {
  const targets: DetectionTarget[] = (settings.detectionTargets ?? defaultDetectionTargets()).map((target, index) => ({
    id: target.id ?? `target-${index}`, name: target.name, url: target.url,
  }));
  return {
    refreshMinutes: settings.refreshMinutes,
    subscriptionPort: settings.subscriptionPort,
    expectedRevision: settings.revision,
    detectionUrl: settings.detectionUrl ?? defaultDetectionUrl,
    detectionTargets: targets,
    activeDetectionTargetId: settings.activeDetectionTargetId ?? targets[0]?.id,
    closeBehavior: settings.closeBehavior ?? 'tray',
    language: settings.language ?? 'auto',
    geo: settings.geo ?? defaultGeoSettings,
  };
}

/** Draft holder for the settings form, lifted so the save bar can live in the page header. */
function useSettingsDraft(settings?: WorkspaceSettings) {
  const query = useQueryClient();
  const { setLocale } = useI18n();
  const [draft, setDraft] = useState<SettingsUpdate>();
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>();
  const initial = settings && toDraft(settings);
  const value = draft ?? initial;
  const dirty = Boolean(draft && initial && draftChanged(initial, draft));

  function discard() {
    setDraft(undefined);
    setError(undefined);
    // A language picked in the form previews immediately; discarding must put
    // the saved preference back, not leave the preview active.
    const saved = settings?.effectiveLanguage;
    setLocale(isLocale(saved) ? saved : resolveLanguage(settings?.language));
  }

  async function save() {
    if (!draft || saving) return false;
    const geoIssue = draft.geo ? geoSettingsIssue(draft.geo) : '';
    if (geoIssue) { setError(new Error(geoIssue)); return false; }
    setSaving(true);
    setError(undefined);
    try {
      const saved = await read(WorkspaceService.UpdateSettings(draft));
      query.setQueryData(settingsKey, saved);
      setDraft(undefined);
      await query.invalidateQueries({ queryKey: queryScope.subscription });
      return true;
    } catch (err) {
      setError(err);
      return false;
    } finally { setSaving(false); }
  }

  useDraftGuard(dirty, save, discard);
  return { value, dirty, saving, error, update: setDraft, discard, save };
}

export function WorkspaceSettingsPanel() {
  const client = useQueryClient();
  const wb = useWorkbench();
  const action = useAction(queryScope.workspace, queryScope.subscription);
  const settings = useQuery({ queryKey: settingsKey, queryFn: () => read(WorkspaceService.GetSettings()) });
  const delivery = useQuery({ queryKey: deliveryKey, queryFn: () => read(ConfigService.GetSubscriptionServerStatus()) });
  const [preview, setPreview] = useState<RestorePreview>();
  const [notice, setNotice] = useState('');
  const [license, setLicense] = useState<string>();
  const [managingTargets, setManagingTargets] = useState(false);
  const [quitCard, setQuitCard] = useState<ConfirmCard>();
  const draft = useSettingsDraft(settings.data);
  const value = draft.value;
  const portChanged = value?.subscriptionPort !== settings.data?.subscriptionPort;

  const quit = () => wb.guard(() => {
    setQuitCard({
      title: t('settings.quit.title'),
      confirmText: t('settings.quit.button'),
      tone: 'danger',
      onConfirm: async () => { await read(WorkspaceService.RequestQuit()); },
    });
  });

  const targets = value?.detectionTargets ?? [];
  const activeTargetId = value?.activeDetectionTargetId ?? targets[0]?.id ?? '';
  const geoValue = value?.geo ?? defaultGeoSettings;

  function updateGeo(patch: Partial<GeoSettings>) {
    if (value) draft.update({ ...value, geo: { ...geoValue, ...patch } });
  }

  async function saveTargets(next: DetectionTarget[], activeId: string) {
    if (!value) return;
    const saved = await read(WorkspaceService.UpdateSettings({
      ...value, detectionTargets: next, activeDetectionTargetId: activeId,
    }));
    client.setQueryData(settingsKey, saved);
    draft.discard();
    setManagingTargets(false);
    setNotice(t('settings.detection.saved'));
  }

  const returnTo = wb.intent.returnTo;

  return (
    <>
      <SettingsPage
        title={t('nav.settings')}
        back={returnTo ? {
          label: returnTo.page === 'configurations' ? t('nav.backToConfig') : t('nav.backToList'),
          onClick: () => wb.navigate(returnTo, { isReturn: true }),
        } : undefined}
        actions={draft.dirty ? (
          <>
            <Button disabled={draft.saving} onClick={draft.discard}>{t('settings.actions.discard')}</Button>
            <Button variant="primary" loading={draft.saving} onClick={() => void draft.save()}>
              {t('settings.actions.save')}
            </Button>
          </>
        ) : undefined}
        notice={
          <>
            {action.notice}
            {draft.error != null && <Notice tone="error" title={failureMessage(draft.error)} />}
            {notice && <Notice tone="success" title={notice} closable onClose={() => setNotice('')} />}
          </>
        }
        error={settings.error}
        loading={settings.isPending}
      >
        {value && (
          <>
            <GeneralSettingsSection value={value} update={draft.update}>
              <AppearanceSetting />
            </GeneralSettingsSection>

            <KernelManagerCard />

            <SubscriptionSettingsSection
              value={value}
              update={draft.update}
              delivery={delivery}
              actionBusy={action.busy}
              portChanged={portChanged}
              saving={draft.saving}
              onRebind={() => action.run(async () => {
                const next = await read(ConfigService.RebindSubscriptionServer());
                client.setQueryData(deliveryKey, next);
              })}
              targets={targets}
              activeTargetId={activeTargetId}
              onManageTargets={() => setManagingTargets(true)}
            />

            <GeoSettingsSection geo={geoValue} updateGeo={updateGeo} />

            <DataSettingsSection
              busy={action.busy}
              onOpenDir={() => action.run(async () => { await read(WorkspaceService.OpenDataDir()); })}
              onBackup={() => action.run(async () => {
                const result = await read(WorkspaceService.Backup());
                if (!result.cancelled) setNotice(t('settings.data.backup.saved'));
              })}
              onRestore={() => wb.guard(() => action.run(async () => {
                const result = await read(WorkspaceService.RestorePreview());
                if (!result.cancelled && result.token) setPreview(result);
              }))}
            />

            <SectionGroup title={t('settings.about.title')} surface="card">
              <div className="about-row">
                <RelayloomLogo decorative />
                <div className="about-text">
                  <strong>Relayloom</strong>
                  <span className="setting-desc">{t('settings.about.tagline')}</span>
                </div>
                <Button
                  size="sm"
                  onClick={() => action.run(async () => {
                    setLicense(await read(WorkspaceService.GetLicenseSummary()));
                  })}
                >
                  {t('settings.about.license.view')}
                </Button>
              </div>
              <SettingRow
                label={t('tray.quit')}
                description={t('settings.quit.description')}
                danger
                buttonRole={false}
                onClick={quit}
              >
                <Button
                  variant="danger"
                  size="sm"
                  onClick={(event) => {
                    event.stopPropagation();
                    quit();
                  }}
                >
                  {t('settings.quit.button')}
                </Button>
              </SettingRow>
            </SectionGroup>
          </>
        )}
      </SettingsPage>

      {preview?.token && (
        <DetailModal
          title={t('settings.data.restore.title')}
          okText={t('settings.data.restore.confirm')}
          initial={preview.token}
          close={() => setPreview(undefined)}
          save={async (token) => {
            await read(WorkspaceService.RestoreConfirm({ token }));
            // A restore replaces every stored resource, so every scope is stale.
            await invalidateScopes(client, ...Object.values(queryScope));
            setNotice(t('settings.data.restore.done'));
          }}
        >
          {() => (
            <Notice
              tone="warning"
              title={t('settings.data.restore.warning')}
              description={preview.expiresAt
                ? t('settings.data.restore.expires', { time: new Date(preview.expiresAt).toLocaleTimeString() })
                : undefined}
            />
          )}
        </DetailModal>
      )}

      {license != null && <LicenseModal text={license} close={() => setLicense(undefined)} />}

      {managingTargets && (
        <TargetManager
          initial={targets}
          activeId={activeTargetId}
          close={() => setManagingTargets(false)}
          save={saveTargets}
        />
      )}

      <ConfirmImpactModal card={quitCard} close={() => setQuitCard(undefined)} />
    </>
  );
}
