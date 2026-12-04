import type { ReactNode } from 'react';

export function ActionBar({
  primary,
  secondary,
  overflow,
  align = 'end',
  wrap = true,
  className,
  children,
}: {
  primary?: ReactNode;
  secondary?: ReactNode;
  overflow?: ReactNode;
  align?: 'start' | 'end' | 'between';
  wrap?: boolean;
  className?: string;
  children?: ReactNode;
}) {
  return (
    <div
      className={[
        'rl-action-bar',
        `rl-align-${align}`,
        wrap ? 'rl-wrap' : 'rl-nowrap',
        className,
      ].filter(Boolean).join(' ')}
    >
      {children ?? (
        <>
          {overflow != null && <div className="rl-action-bar-group">{overflow}</div>}
          {(secondary != null || primary != null) && (
            <div className="rl-action-bar-group">
              {secondary}
              {primary}
            </div>
          )}
        </>
      )}
    </div>
  );
}
