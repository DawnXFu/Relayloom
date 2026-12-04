import type { NavigationIntent } from '../../../shared/navigation';
import { ResourceLink } from '../../../ui/patterns';
import { StatusPill } from '../../../ui/primitives';
import { t } from '../../../shared/i18nCore';
import type { DiagnosticView } from './configurationViewModels';

/**
 * Actionable diagnostic row rendered directly beneath an affected delivery target
 * (or in configuration-level diagnostics), preserving returnTo context on repair jumps.
 */
export function DiagnosticRow({
  diagnostic,
  onNavigate,
}: {
  diagnostic: DiagnosticView;
  onNavigate?: (intent: NavigationIntent) => void;
}) {
  const severityLabel = t(diagnostic.severity === 'error' ? 'diagPage.severity.error' : 'diagPage.severity.warning');

  return (
    <div className={['rl-diagnostic-row', `rl-severity-${diagnostic.severity}`].join(' ')}>
      <div className="rl-diagnostic-main">
        <div className="rl-diagnostic-head">
          <StatusPill tone={diagnostic.severity === 'error' ? 'error' : 'warning'} text={severityLabel} />
          <strong className="rl-diagnostic-title">{diagnostic.title}</strong>
          <span className="rl-diagnostic-loc">{diagnostic.location}</span>
        </div>
        {diagnostic.reason && <div className="rl-diagnostic-reason">{diagnostic.reason}</div>}
        {diagnostic.impact && <div className="rl-diagnostic-impact">{diagnostic.impact}</div>}
      </div>
      {diagnostic.repairIntent && onNavigate && (
        <div className="rl-diagnostic-action">
          <ResourceLink
            label={diagnostic.repairLabel ?? t('cfg.detail.delivery.repairAction')}
            onClick={() => onNavigate(diagnostic.repairIntent!)}
          />
        </div>
      )}
    </div>
  );
}
