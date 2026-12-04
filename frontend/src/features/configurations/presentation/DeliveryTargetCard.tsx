import { DownloadOutlined, ReloadOutlined } from '@ant-design/icons';
import type { NavigationIntent } from '../../../shared/navigation';
import { t } from '../../../shared/i18nCore';
import { AddressChip } from '../../../ui/patterns';
import { Button, IconButton, StatusPill, Switch } from '../../../ui/primitives';
import { DiagnosticRow } from './DiagnosticRow';
import type { DeliveryTargetView } from './configurationViewModels';

/**
 * Horizontal delivery target row displaying format, artifact status, masked/reveal/copy
 * subscription address, subscription toggle, export/rotate actions, and inline diagnostics.
 */
export function DeliveryTargetCard({
  view,
  onToggleSubscription,
  onExport,
  onRotateCredential,
  onNavigateRepair,
}: {
  view: DeliveryTargetView;
  onToggleSubscription: (enabled: boolean) => void;
  onExport: () => void;
  onRotateCredential: () => void;
  onNavigateRepair?: (intent: NavigationIntent) => void;
}) {
  return (
    <article className="rl-delivery-card">
      <div className="rl-delivery-row">
        <div className="rl-delivery-ident">
          <strong className="rl-delivery-format">{view.formatLabel}</strong>
          <StatusPill tone={view.artifactTone} text={view.artifactText} />
          {view.lastSuccessText && <span className="rl-muted">{view.lastSuccessText}</span>}
        </div>

        <div className="rl-delivery-address-wrap">
          <Switch
            size="small"
            checked={view.subscriptionEnabled}
            disabled={view.subscriptionToggleDisabled}
            ariaLabel={t('cfg.detail.delivery.subSwitchAria', { format: view.formatLabel })}
            label={view.subscriptionLabel}
            onChange={onToggleSubscription}
          />
          {view.subscriptionEnabled && view.subscriptionUrl ? (
            <AddressChip value={view.subscriptionUrl} />
          ) : (
            <span className="rl-muted rl-delivery-address-hint">
              {view.subscriptionState === 'unavailable'
                ? t('cfg.detail.delivery.subUnavailable')
                : t('cfg.detail.delivery.addressPending')}
            </span>
          )}
        </div>

        <div className="rl-delivery-actions">
          <Button
            size="sm"
            icon={<DownloadOutlined />}
            disabled={!view.canExport}
            onClick={onExport}
          >
            {t('cfg.target.export.file')}
          </Button>
          <IconButton
            title={t('cfg.target.subscription.rotate')}
            icon={<ReloadOutlined />}
            disabled={!view.canRotate}
            onClick={onRotateCredential}
          />
        </div>
      </div>

      {view.diagnostics.length > 0 && (
        <div className="rl-delivery-diagnostics">
          {view.diagnostics.map((diag) => (
            <DiagnosticRow
              key={diag.id}
              diagnostic={diag}
              onNavigate={onNavigateRepair}
            />
          ))}
        </div>
      )}
    </article>
  );
}
