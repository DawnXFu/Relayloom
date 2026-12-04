import type { ReactNode } from 'react';
import { t } from '../../shared/i18nCore';
import { EmptyState } from '../primitives/Empty';
import { ObjectRow } from './ObjectRow';

export type UsageListItem = {
  id: string;
  title: ReactNode;
  subtitle?: ReactNode;
  status?: ReactNode;
  meta?: ReactNode;
  detail?: ReactNode;
  actions?: ReactNode;
};

/**
 * Pure list of objects referencing the current entity (e.g. configurations
 * using a shared policy or rule set). Domain-agnostic via `UsageListItem`.
 */
export function UsageList({
  items,
  emptyText = t('ui.usage.empty'),
  onOpen,
  className,
}: {
  items: UsageListItem[];
  emptyText?: string;
  onOpen?: (item: UsageListItem) => void;
  className?: string;
}) {
  if (!items.length) {
    return <EmptyState compact title={emptyText} />;
  }
  return (
    <div className={['rl-usage-list', className].filter(Boolean).join(' ')}>
      {items.map((item) => (
        <ObjectRow
          key={item.id}
          title={item.title}
          description={item.subtitle}
          status={item.status}
          meta={item.meta}
          detail={item.detail}
          actions={item.actions}
          compact
          onClick={onOpen ? () => onOpen(item) : undefined}
        />
      ))}
    </div>
  );
}
