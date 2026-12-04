import type { ReactNode } from 'react';

export type SectionSurface = 'plain' | 'region' | 'card';

export function SectionGroup({
  title,
  description,
  actions,
  surface = 'plain',
  className,
  children,
}: {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  surface?: SectionSurface;
  className?: string;
  children: ReactNode;
}) {
  return (
    <section className={['rl-section-group', `rl-section-${surface}`, className].filter(Boolean).join(' ')}>
      <div className="rl-section-head">
        <div className="rl-section-heading-text">
          <h2 className="rl-section-title">{title}</h2>
          {description != null && <p className="rl-section-desc">{description}</p>}
        </div>
        {actions != null && <div className="rl-section-actions">{actions}</div>}
      </div>
      <div className="rl-section-body">{children}</div>
    </section>
  );
}
