import type { ReactNode } from 'react';
import { Button as AntButton } from 'antd';
import type { ButtonProps } from 'antd';

export type UIButtonVariant = 'default' | 'primary' | 'danger' | 'ghost';
export type UIButtonSize = 'sm' | 'md' | 'lg';

const sizeMap: Record<UIButtonSize, ButtonProps['size']> = {
  sm: 'small',
  md: 'middle',
  lg: 'large',
};

export function Button({
  variant = 'default',
  size = 'md',
  type,
  danger,
  className,
  children,
  ...rest
}: Omit<ButtonProps, 'size' | 'variant'> & {
  variant?: UIButtonVariant;
  size?: UIButtonSize;
  children?: ReactNode;
}) {
  const resolvedType: ButtonProps['type'] =
    type ?? (variant === 'primary' ? 'primary' : variant === 'ghost' ? 'text' : 'default');
  const resolvedDanger = danger ?? variant === 'danger';
  const classes = ['rl-btn', `rl-btn-${variant}`, `rl-btn-${size}`, className].filter(Boolean).join(' ');
  return (
    <AntButton
      {...rest}
      type={resolvedType}
      danger={resolvedDanger}
      size={sizeMap[size]}
      className={classes}
    >
      {children}
    </AntButton>
  );
}
