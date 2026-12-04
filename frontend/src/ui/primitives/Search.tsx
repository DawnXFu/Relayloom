import { Input } from 'antd';
import { t } from '../../shared/i18nCore';

export function Search({
  value,
  onChange,
  placeholder = t('common.search'),
  ariaLabel,
  allowClear = true,
  size = 'middle',
  className,
}: {
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  ariaLabel?: string;
  allowClear?: boolean;
  size?: 'small' | 'middle' | 'large';
  className?: string;
}) {
  return (
    <Input.Search
      className={['rl-search', 'search-box', className].filter(Boolean).join(' ')}
      aria-label={ariaLabel ?? placeholder}
      placeholder={placeholder}
      allowClear={allowClear}
      size={size}
      value={value}
      onChange={(event) => onChange(event.target.value)}
    />
  );
}
