import type { ReactNode } from 'react';

/**
 * Low-elevation surface region using background tint + padding.
 * Avoids adding extra border-in-border boxes.
 */
export function InsetRegion({
  title,
  actions,
  className,
  children,
}: {
  title?: ReactNode;
  actions?: ReactNode;
  className?: string;
  children: ReactNode;
}) {
  return (
    <div className={['rl-inset-region', className].filter(Boolean).join(' ')}>
      {(title != null || actions != null) && (
        <div className="rl-inset-head">
          {title != null && <span className="rl-inset-title">{title}</span>}
          {actions != null && <div className="rl-inset-actions">{actions}</div>}
        </div>
      )}
      <div className="rl-inset-body">{children}</div>
    </div>
  );
}
