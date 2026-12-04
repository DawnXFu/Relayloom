import type { ReactNode } from 'react';
import { ArrowRightOutlined } from '@ant-design/icons';

/**
 * Distinct cross-resource navigation trigger with right arrow.
 * Designed to sit inline or bottom-right inside summary cards.
 */
export function ResourceLink({
  label,
  onClick,
  disabled,
  title,
  align = 'inline',
  className,
}: {
  label: ReactNode;
  onClick: () => void;
  disabled?: boolean;
  title?: string;
  align?: 'inline' | 'bottom-end';
  className?: string;
}) {
  return (
    <button
      type="button"
      className={[
        'rl-resource-link',
        align === 'bottom-end' ? 'rl-resource-link-end' : '',
        className,
      ].filter(Boolean).join(' ')}
      onClick={onClick}
      disabled={disabled}
      title={title}
    >
      <span className="rl-resource-link-label">{label}</span>
      <ArrowRightOutlined className="rl-resource-link-arrow" aria-hidden="true" />
    </button>
  );
}
