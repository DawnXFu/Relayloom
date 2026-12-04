import type { ReactNode } from 'react';
import { DataState } from '../patterns/DataState';
import { PageTitle } from '../patterns/PageTitle';
import type { PageBackAction } from '../patterns/PageTitle';

/**
 * Page template for full-page object inspection and editing (Configuration detail,
 * Routing/DNS policy detail, RuleSet detail) with typed back action and peer sections.
 */
export function ObjectDetailPage({
  title,
  description,
  status,
  back,
  actions,
  notice,
  error,
  loading,
  empty,
  emptyTitle,
  emptyDescription,
  emptyAction,
  className,
  children,
}: {
  title: ReactNode;
  description?: ReactNode;
  status?: ReactNode;
  back?: PageBackAction;
  actions?: ReactNode;
  notice?: ReactNode;
  error?: unknown;
  loading?: boolean;
  empty?: boolean;
  emptyTitle?: string;
  emptyDescription?: string;
  emptyAction?: ReactNode;
  className?: string;
  children?: ReactNode;
}) {
  return (
    <section className={['page-grid', 'rl-template-detail', className].filter(Boolean).join(' ')}>
      <PageTitle
        title={title}
        description={description}
        status={status}
        back={back}
        actions={actions}
      />
      {notice}
      <DataState
        error={error}
        loading={loading}
        empty={empty}
        text={emptyTitle}
        subtext={emptyDescription}
        action={emptyAction}
      >
        <div className="rl-detail-sections">{children}</div>
      </DataState>
    </section>
  );
}
