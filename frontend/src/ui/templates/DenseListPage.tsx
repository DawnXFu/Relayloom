import type { ReactNode } from 'react';
import { DataState } from '../patterns/DataState';
import { PageTitle } from '../patterns/PageTitle';

/**
 * Page template for high-density operational lists (e.g. Activity Logs) with
 * a persistent filter bar above a flat list panel.
 */
export function DenseListPage({
  title,
  description,
  actions,
  filterBar,
  notice,
  error,
  loading,
  empty,
  emptyTitle,
  emptyDescription,
  emptyAction,
  footer,
  className,
  children,
}: {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  filterBar?: ReactNode;
  notice?: ReactNode;
  error?: unknown;
  loading?: boolean;
  empty?: boolean;
  emptyTitle?: string;
  emptyDescription?: string;
  emptyAction?: ReactNode;
  footer?: ReactNode;
  className?: string;
  children?: ReactNode;
}) {
  return (
    <section className={['page-grid', 'rl-template-dense', className].filter(Boolean).join(' ')}>
      <PageTitle title={title} description={description} actions={actions} />
      {filterBar}
      {notice}
      <DataState
        error={error}
        loading={loading}
        empty={empty}
        text={emptyTitle}
        subtext={emptyDescription}
        action={emptyAction}
      >
        <div className="rl-dense-panel">{children}</div>
      </DataState>
      {footer}
    </section>
  );
}
