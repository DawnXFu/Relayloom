import type { ReactNode } from 'react';

export function ObjectRow({
  leading,
  title,
  description,
  status,
  meta,
  detail,
  actions,
  onClick,
  selected,
  highlight,
  compact,
  className,
}: {
  leading?: ReactNode;
  title: ReactNode;
  description?: ReactNode;
  status?: ReactNode;
  meta?: ReactNode;
  detail?: ReactNode;
  actions?: ReactNode;
  onClick?: () => void;
  selected?: boolean;
  highlight?: boolean;
  compact?: boolean;
  className?: string;
}) {
  const clickable = Boolean(onClick);
  return (
    <div
      className={[
        'rl-object-row',
        clickable ? 'rl-clickable' : '',
        selected ? 'rl-selected' : '',
        highlight ? 'rl-highlight' : '',
        compact ? 'rl-compact' : '',
        className,
      ].filter(Boolean).join(' ')}
      role={clickable ? 'button' : undefined}
      tabIndex={clickable ? 0 : undefined}
      onClick={onClick}
      onKeyDown={clickable ? (event) => {
        if (event.key === 'Enter' || event.key === ' ') {
          event.preventDefault();
          onClick?.();
        }
      } : undefined}
    >
      {leading}
      <div className="rl-object-row-main">
        <div className="rl-object-row-line">
          <span className="rl-object-row-title">{title}</span>
          {status}
        </div>
        {description != null && <div className="rl-object-row-desc">{description}</div>}
        {meta != null && <div className="rl-object-row-meta">{meta}</div>}
      </div>
      {detail != null && <div className="rl-object-row-detail">{detail}</div>}
      {actions != null && (
        <div className="rl-object-row-actions" onClick={(event) => event.stopPropagation()}>
          {actions}
        </div>
      )}
    </div>
  );
}
