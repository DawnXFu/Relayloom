import { Spin } from 'antd';
import { t } from '../../shared/i18nCore';

export function LoadingRegion({
  label = t('app.loading'),
  inline = false,
  className,
}: {
  label?: string;
  inline?: boolean;
  className?: string;
}) {
  return (
    <div
      className={['feedback', 'rl-loading', inline ? 'rl-loading-inline' : '', className].filter(Boolean).join(' ')}
      role="status"
      aria-live="polite"
    >
      <Spin aria-label={label} />
      {label && <span className="rl-loading-label">{label}</span>}
    </div>
  );
}
