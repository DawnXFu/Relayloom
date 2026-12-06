import { Select } from 'antd';
import { keyToRef, refToKey } from './refs';
import type { RefLike } from './refs';

export type OutboundOption = { value: string; label: string };

export type OutboundSelectProps = {
  value?: RefLike | null;
  options: readonly OutboundOption[];
  labelForRef: (ref?: RefLike | null) => string;
  disabled?: boolean;
  allowClear?: boolean;
  placeholder?: string;
  onChange: (ref: RefLike | null) => void;
};

/** Outbound picker that round-trips references and retains deleted selections. */
export function OutboundSelect({
  value,
  options,
  labelForRef,
  disabled,
  allowClear,
  placeholder,
  onChange,
}: OutboundSelectProps) {
  const currentKey = refToKey(value);
  const hasCurrentOption = options.some((option) => option.value === currentKey);
  const selectOptions = currentKey && !hasCurrentOption
    ? [...options, { value: currentKey, label: labelForRef(value) }]
    : [...options];

  return (
    <Select
      allowClear={allowClear}
      value={currentKey || undefined}
      disabled={disabled}
      placeholder={placeholder}
      options={selectOptions}
      onChange={(key?: string) => onChange(key ? keyToRef(key) : null)}
    />
  );
}
