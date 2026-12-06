import { useId } from 'react';
import type { ReactNode } from 'react';
import { DownOutlined, UpOutlined } from '@ant-design/icons';
import { ResourceLink } from '../../../ui/patterns';

export type CompositionPartId = 'sources' | 'groups' | 'routing' | 'dns';

/**
 * Read-only summary card inside Configuration Detail ("配置组成").
 * Stretches evenly across grid rows when siblings are expanded, keeping
 * internal rows top-aligned and anchoring ResourceLink to the bottom-right.
 */
export function CompositionSummaryCard({
  part,
  title,
  subtitle,
  icon,
  expanded,
  onToggle,
  footerActions,
  resourceLink,
  children,
}: {
  part: CompositionPartId;
  title: string;
  subtitle: string;
  icon: ReactNode;
  expanded: boolean;
  onToggle: () => void;
  footerActions?: ReactNode;
  resourceLink: { label: string; onClick: () => void; disabled?: boolean };
  children: ReactNode;
}) {
  const bodyId = useId();

  return (
    <article
      className={['rl-comp-card', expanded ? 'rl-expanded' : ''].filter(Boolean).join(' ')}
      data-composition-part={part}
    >
      <button
        type="button"
        className="rl-comp-card-trigger"
        aria-expanded={expanded}
        aria-controls={bodyId}
        onClick={onToggle}
      >
        <span className="rl-comp-card-icon" aria-hidden="true">
          {icon}
        </span>
        <span className="rl-comp-card-heading">
          <strong className="rl-comp-card-title">{title}</strong>
          <span className="rl-comp-card-subtitle">{subtitle}</span>
        </span>
        <span className="rl-comp-card-chevron" aria-hidden="true">
          {expanded ? <UpOutlined /> : <DownOutlined />}
        </span>
      </button>

      {expanded && (
        <div id={bodyId} className="rl-comp-card-body">
          <div className="rl-comp-card-content">{children}</div>
          <div className="rl-comp-card-footer">
            {footerActions}
            <div className="rl-comp-card-footer-link">
              <ResourceLink
                label={resourceLink.label}
                disabled={resourceLink.disabled}
                align="bottom-end"
                onClick={resourceLink.onClick}
              />
            </div>
          </div>
        </div>
      )}
    </article>
  );
}
