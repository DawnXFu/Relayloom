import type { MouseEvent, ReactNode } from 'react';
import { Button, Tooltip } from 'antd';

/**
 * Compact icon-only action button with mandatory accessible label + tooltip.
 * Stops click propagation by default so embedding inside clickable cards
 * never accidentally toggles or opens the parent container.
 */
export function IconButton({
  title,
  icon,
  onClick,
  danger,
  disabled,
  loading,
  stopPropagation = true,
  size = 'small',
  className,
}: {
  title: string;
  icon: ReactNode;
  onClick: () => void;
  danger?: boolean;
  disabled?: boolean;
  loading?: boolean;
  stopPropagation?: boolean;
  size?: 'small' | 'middle';
  className?: string;
}) {
  function handleClick(event: MouseEvent<HTMLElement>) {
    if (stopPropagation) event.stopPropagation();
    onClick();
  }

  return (
    <Tooltip title={title} placement="top" mouseEnterDelay={0.2}>
      <Button
        type="text"
        size={size}
        danger={danger}
        disabled={disabled}
        loading={loading}
        aria-label={title}
        icon={icon}
        className={['rl-icon-btn', className].filter(Boolean).join(' ')}
        onClick={handleClick}
      />
    </Tooltip>
  );
}
