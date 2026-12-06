import { useState } from 'react';
import { Checkbox, Space } from 'antd';
import { ReloadOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ConfigService } from '../../bindings/relayloom/internal/desktop';
import type { Configuration, Target } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { useResourceNames } from '../../shared/catalog';
import { t } from '../../shared/i18nCore';
import { queryKeys, queryScope, invalidateScopes } from '../../shared/queryKeys';
import { useAction, useWorkbench } from '../../shared/workbench';
import { ConfirmImpactModal, DataState, SectionGroup } from '../../ui/patterns';
import type { ConfirmCard } from '../../ui/patterns';
import { Button } from '../../ui/primitives';
import { buildDeliveryTargetView, buildDiagnosticView } from './presentation/configurationViewModels';
import type { DiagnosticLike } from './presentation/configurationViewModels';
import { DeliveryTargetCard } from './presentation/DeliveryTargetCard';
import { DiagnosticRow } from './presentation/DiagnosticRow';
import { TargetBadgeFormats } from './targetFormats';

/**
 * Delivery (artifact/subscription) section: one row per target plus any
 * diagnostics that no target has claimed yet.
 */
export function CompositionDeliverySection({
  cfg,
  view,
  remote,
  changed,
  busy,
  diagnostics,
  onTargetsChange,
  onDiscard,
  onSave,
  onGenerate,
}: {
  cfg: Configuration;
  view: Configuration;
  remote: boolean;
  changed: boolean;
  busy: boolean;
  diagnostics: DiagnosticLike[];
  onTargetsChange: (formats: string[]) => void;
  onDiscard: () => void;
  onSave: () => void;
  onGenerate: () => void;
}) {
  const wb = useWorkbench();
  const names = useResourceNames();
  const action = useAction(
    queryScope.configurations, queryScope.artifact, queryScope.subscription, queryScope.ruleSets,
  );
  const targetIds = new Set((cfg.targets ?? []).map((item) => item.id));
  const unattached = diagnostics
    .filter((item) => !item.targetId || !targetIds.has(item.targetId))
    .map((item) => buildDiagnosticView(item, names, cfg.id));

  return (
    <SectionGroup
      title={t('cfg.detail.delivery.title')}
      description={t('cfg.detail.delivery.desc')}
      actions={
        remote ? (
          <Button
            variant="primary"
            size="sm"
            icon={<ReloadOutlined />}
            loading={action.busy}
            disabled={changed || busy}
            onClick={() => action.run(async () => {
              await read(ConfigService.RefreshConfiguration({ configId: cfg.id }));
            })}
          >
            {t('cfg.config.action.refreshGenerate')}
          </Button>
        ) : (
          <Button
            variant="primary"
            size="sm"
            icon={<ThunderboltOutlined />}
            loading={busy}
            disabled={changed || busy}
            onClick={onGenerate}
          >
            {t('cfg.config.action.generate')}
          </Button>
        )
      }
    >
      {action.notice}
      <div className="rl-delivery-formats-bar">
        <span className="rl-delivery-formats-label">{t('cfg.config.field.formats')}</span>
        <Checkbox.Group
          value={(view.targets ?? []).map((item) => item.format)}
          disabled={busy}
          options={Object.entries(TargetBadgeFormats).map(([value, label]) => ({ value, label }))}
          onChange={(selectedFormats) => onTargetsChange(selectedFormats.map(String))}
        />
        {changed && (
          <Space size={6} className="rl-delivery-formats-actions">
            <Button size="sm" disabled={busy} onClick={onDiscard}>
              {t('cfg.detail.edit.discard')}
            </Button>
            <Button variant="primary" size="sm" loading={busy} onClick={onSave}>
              {t('cfg.detail.edit.applyTargets')}
            </Button>
          </Space>
        )}
      </div>
      <DataState
        empty={(cfg.targets ?? []).length === 0}
        text={t('cfg.config.targets.none')}
        subtext={t('cfg.config.targets.noneHint')}
      >
        <div className="rl-delivery-list">
          {(cfg.targets ?? []).map((target) => (
            <DeliveryTargetRow
              key={target.id}
              configId={cfg.id}
              target={target}
              configDiagnostics={diagnostics}
              names={names}
            />
          ))}
        </div>
      </DataState>

      {unattached.length > 0 && (
        <div className="rl-delivery-extra-diags">
          <strong className="rl-delivery-extra-title">
            {t('cfg.detail.delivery.otherDiagnostics')}
          </strong>
          {unattached.map((diag) => (
            <DiagnosticRow
              key={diag.id}
              diagnostic={diag}
              onNavigate={(intent) => wb.navigate(intent)}
            />
          ))}
        </div>
      )}
    </SectionGroup>
  );
}

function DeliveryTargetRow({
  configId,
  target,
  configDiagnostics,
  names,
}: {
  configId: string;
  target: Target;
  configDiagnostics: DiagnosticLike[];
  names: Map<string, string>;
}) {
  const wb = useWorkbench();
  const client = useQueryClient();
  const action = useAction(
    queryScope.configurations, queryScope.artifact, queryScope.subscription, queryScope.ruleSets,
  );
  const [rotateConfirm, setRotateConfirm] = useState<ConfirmCard>();
  const [exportConfirm, setExportConfirm] = useState<ConfirmCard>();
  const [overwriteConfirm, setOverwriteConfirm] = useState<ConfirmCard>();

  const request = { id: target.id };
  const artifact = useQuery({
    queryKey: queryKeys.artifact(target.id),
    queryFn: () => read(ConfigService.GetArtifactStatus(request)),
  });
  const subscription = useQuery({
    queryKey: queryKeys.subscription(target.id),
    queryFn: () => read(ConfigService.GetSubscriptionStatus(request)),
  });
  const subUrl = useQuery({
    queryKey: queryKeys.subscriptionURL(target.id),
    queryFn: () => read(ConfigService.GetSubscriptionURL(request)),
    enabled: subscription.data?.state === 'enabled',
  });

  const formatLabel = TargetBadgeFormats[target.format] ?? target.format;
  const targetView = buildDeliveryTargetView({
    target,
    formatLabel,
    artifact: artifact.isError
      ? { readError: true }
      : artifact.data
        ? {
            state: artifact.data.state,
            digest: artifact.data.digest,
            lastSuccess: artifact.data.lastSuccess,
            diagnostics: artifact.data.diagnostics,
          }
        : undefined,
    subscription: subscription.data
      ? {
          state: subscription.data.state,
          port: subscription.data.port,
          diagnostic: subscription.data.diagnostic,
        }
      : undefined,
    subscriptionUrl: subUrl.data,
    configDiagnostics,
    names,
    configId,
    busy: action.busy,
  });

  function handleExport() {
    const digest = targetView.artifactDigest;
    if (!digest) return;
    setExportConfirm({
      title: t('cfg.target.export.title', { format: formatLabel }),
      subject: formatLabel,
      description: targetView.artifactStale
        ? t('cfg.target.export.staleNotice')
        : t('cfg.target.export.secretsNotice'),
      tone: 'warning',
      confirmText: t('cfg.target.export.choosePath'),
      onConfirm: async () => {
        const result = await read(ConfigService.ExportArtifact({
          targetId: target.id,
          expectedDigest: digest,
          confirmSecrets: true,
        }));
        if (result.overwriteRequired && result.path) {
          const targetPath = result.path;
          setOverwriteConfirm({
            title: t('cfg.target.export.overwriteTitle'),
            subject: targetPath,
            description: t('cfg.target.export.overwriteDesc'),
            tone: 'danger',
            confirmText: t('cfg.target.export.overwriteConfirm'),
            onConfirm: async () => {
              await read(ConfigService.ExportArtifact({
                targetId: target.id,
                expectedDigest: digest,
                confirmSecrets: true,
                path: targetPath,
                overwrite: true,
              }));
              await invalidateScopes(client, queryScope.configurations, queryScope.artifact);
            },
          });
          return;
        }
        await invalidateScopes(client, queryScope.configurations, queryScope.artifact);
      },
    });
  }

  function handleRotate() {
    setRotateConfirm({
      title: t('cfg.target.subscription.rotate'),
      subject: formatLabel,
      description: t('cfg.detail.delivery.rotateConfirmDesc'),
      tone: 'warning',
      confirmText: t('cfg.target.subscription.rotateAction'),
      onConfirm: async () => {
        await read(ConfigService.ResetSubscriptionCredential(request));
        await client.invalidateQueries({ queryKey: queryScope.subscription });
      },
    });
  }

  return (
    <>
      {action.notice}
      <DeliveryTargetCard
        view={targetView}
        onToggleSubscription={(enabled) => {
          action.run(async () => {
            await read(ConfigService.SetSubscriptionEnabled({ id: target.id, enabled }));
            await client.invalidateQueries({ queryKey: queryScope.subscription });
          });
        }}
        onExport={handleExport}
        onRotateCredential={handleRotate}
        onNavigateRepair={(intent) => wb.navigate(intent)}
      />
      <ConfirmImpactModal card={rotateConfirm} close={() => setRotateConfirm(undefined)} />
      <ConfirmImpactModal card={exportConfirm} close={() => setExportConfirm(undefined)} />
      <ConfirmImpactModal card={overwriteConfirm} close={() => setOverwriteConfirm(undefined)} />
    </>
  );
}
