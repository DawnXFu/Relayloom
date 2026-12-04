import type { ReactNode } from 'react';
import { DataState } from '../patterns/DataState';
import { PageTitle } from '../patterns/PageTitle';
import type { PageBackAction } from '../patterns/PageTitle';

/**
 * Page template for centered single-column configuration/settings screens.
 */
export function SettingsPage({
  title,
  description,
  back,
  actions,
  notice,
  error,
  loading,
  className,
  children,
}: {
  title: ReactNode;
  description?: ReactNode;
  back?: PageBackAction;
  actions?: ReactNode;
  notice?: ReactNode;
  error?: unknown;
  loading?: boolean;
  className?: string;
  children?: ReactNode;
}) {
  return (
    <section className={['page-grid', 'settings-page', 'rl-template-settings', className].filter(Boolean).join(' ')}>
      <PageTitle title={title} description={description} back={back} actions={actions} />
      {notice}
      <DataState error={error} loading={loading}>
        <div className="settings-grid rl-settings-stack">{children}</div>
      </DataState>
    </section>
  );
}
