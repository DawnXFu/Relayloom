import type { ReactNode } from 'react';
import { DataState } from '../patterns/DataState';
import { PageTitle } from '../patterns/PageTitle';
import type { PageBackAction } from '../patterns/PageTitle';
import { PageToolbar } from '../patterns/PageToolbar';

/**
 * Page template for object collections (cards or grouped sections) with
 * compact header, optional back action, toolbar, state feedback, and responsive grid/list body.
 */
export function CollectionPage({
  title,
  description,
  back,
  actions,
  toolbar,
  notice,
  error,
  loading,
  empty,
  emptyTitle,
  emptyDescription,
  emptyAction,
  columns = 'stack',
  footer,
  className,
  children,
}: {
  title: ReactNode;
  description?: ReactNode;
  back?: PageBackAction;
  actions?: ReactNode;
  toolbar?: ReactNode;
  notice?: ReactNode;
  error?: unknown;
  loading?: boolean;
  empty?: boolean;
  emptyTitle?: string;
  emptyDescription?: string;
  emptyAction?: ReactNode;
  columns?: 'stack' | 2 | 'auto';
  footer?: ReactNode;
  className?: string;
  children?: ReactNode;
}) {
  const layoutClass =
    columns === 2
      ? 'rl-collection-grid-2'
      : columns === 'auto'
        ? 'rl-collection-grid-auto'
        : 'rl-collection-stack';

  return (
    <section className={['page-grid', 'rl-template-collection', className].filter(Boolean).join(' ')}>
      <PageTitle title={title} description={description} back={back} actions={actions} />
      {toolbar != null && (typeof toolbar === 'object' ? toolbar : <PageToolbar left={toolbar} />)}
      {notice}
      <DataState
        error={error}
        loading={loading}
        empty={empty}
        text={emptyTitle}
        subtext={emptyDescription}
        action={emptyAction}
      >
        <div className={layoutClass}>{children}</div>
      </DataState>
      {footer}
    </section>
  );
}
