import type { ReactNode } from 'react';
import { DataState } from '../patterns/DataState';
import { PageTitle } from '../patterns/PageTitle';
import type { PageBackAction } from '../patterns/PageTitle';

/**
 * Page template for workspace-level object catalogs (RuleSets, RoutingPolicies,
 * DnsPolicies) combining a page title, optional back action, search/filter toolbar, and list container.
 */
export function CatalogPage({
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
  footer?: ReactNode;
  className?: string;
  children?: ReactNode;
}) {
  return (
    <section className={['page-grid', 'rl-template-catalog', className].filter(Boolean).join(' ')}>
      <PageTitle title={title} description={description} back={back} actions={actions} />
      {toolbar}
      {notice}
      <DataState
        error={error}
        loading={loading}
        empty={empty}
        text={emptyTitle}
        subtext={emptyDescription}
        action={emptyAction}
      >
        <div className="rl-catalog-list">{children}</div>
      </DataState>
      {footer}
    </section>
  );
}
