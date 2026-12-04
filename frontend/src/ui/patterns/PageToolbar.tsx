import type { ReactNode } from 'react';

export function PageToolbar({
  search,
  filters,
  actions,
  left,
  right,
  className,
}: {
  search?: ReactNode;
  filters?: ReactNode;
  actions?: ReactNode;
  left?: ReactNode;
  right?: ReactNode;
  className?: string;
}) {
  const start = left ?? (
    (search || filters) ? (
      <div className="rl-toolbar-start">
        {search}
        {filters}
      </div>
    ) : null
  );
  const end = right ?? (actions ? <div className="rl-toolbar-end">{actions}</div> : null);

  return (
    <div className={['rl-page-toolbar', className].filter(Boolean).join(' ')}>
      {start}
      {end}
    </div>
  );
}
