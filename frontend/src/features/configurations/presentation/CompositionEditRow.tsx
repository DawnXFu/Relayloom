import type { ReactNode } from 'react';

/**
 * Single-row centralized binding/composition editor field inside "更改配置组成".
 * Enforces a non-wrapping 3-column grid (label+status | selector | action) on desktop (>= 1024px)
 * and stacks gracefully on narrow viewports.
 */
export function CompositionEditRow({
  label,
  status,
  htmlFor,
  control,
  action,
}: {
  label: string;
  status?: ReactNode;
  htmlFor?: string;
  control: ReactNode;
  action?: ReactNode;
}) {
  return (
    <div className="rl-comp-edit-row">
      <div className="rl-comp-edit-label">
        {htmlFor ? <label htmlFor={htmlFor}>{label}</label> : <span>{label}</span>}
        {status != null && <span className="rl-comp-edit-status">{status}</span>}
      </div>
      <div className="rl-comp-edit-control">{control}</div>
      <div className="rl-comp-edit-action">{action}</div>
    </div>
  );
}
