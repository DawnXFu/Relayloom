import { Switch as AntSwitch } from 'antd';

export function Switch({
  checked,
  onChange,
  disabled,
  loading,
  label,
  ariaLabel,
  size = 'default',
  className,
}: {
  checked: boolean;
  onChange: (checked: boolean) => void;
  disabled?: boolean;
  loading?: boolean;
  label?: string;
  ariaLabel?: string;
  size?: 'small' | 'default';
  className?: string;
}) {
  const control = (
    <AntSwitch
      checked={checked}
      onChange={onChange}
      disabled={disabled}
      loading={loading}
      size={size === 'default' ? 'medium' : size}
      aria-label={ariaLabel ?? label}
      className={['rl-switch', className].filter(Boolean).join(' ')}
    />
  );

  if (!label) return control;
  return (
    <label className="rl-switch-wrap">
      {control}
      <span className="rl-switch-label">{label}</span>
    </label>
  );
}
