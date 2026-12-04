import type { ReactNode } from 'react';

export function Field({
  label,
  hint,
  error,
  required,
  className,
  children,
}: {
  label: ReactNode;
  hint?: ReactNode;
  error?: ReactNode;
  required?: boolean;
  className?: string;
  children: ReactNode;
}) {
  return (
    <label className={['field', 'rl-field', className].filter(Boolean).join(' ')}>
      <span className="rl-field-label">
        {label}
        {required && <span className="rl-field-required" aria-hidden="true">*</span>}
      </span>
      {children}
      {error != null && <span className="rl-field-error">{error}</span>}
      {hint != null && error == null && <span className="rl-field-hint">{hint}</span>}
    </label>
  );
}
