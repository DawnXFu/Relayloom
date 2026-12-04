import type { ReactNode } from 'react';
import { Empty } from 'antd';
import { t } from '../../shared/i18nCore';

export function EmptyState({
  title = t('app.empty'),
  description,
  action,
  compact = false,
  className,
}: {
  title?: ReactNode;
  description?: ReactNode;
  action?: ReactNode;
  compact?: boolean;
  className?: string;
}) {
  return (
    <div className={['empty-state', 'rl-empty', compact ? 'rl-empty-compact' : '', className].filter(Boolean).join(' ')}>
      <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={null} />
      <div className="empty-state-title rl-empty-title">{title}</div>
      {description != null && <div className="empty-state-subtext rl-empty-desc">{description}</div>}
      {action != null && <div className="empty-state-action rl-empty-action">{action}</div>}
    </div>
  );
}
