import { Select } from 'antd';
import { t } from './i18nCore';
import { buildRuleSetSelectOptions } from './ruleSetOptions';
import type { RuleSetOptionItem } from './ruleSetOptions';

export type RuleSetSelectProps = {
  ruleSets: readonly RuleSetOptionItem[];
  value?: string | string[] | null;
  mode?: 'multiple';
  disabled?: boolean;
  placeholder?: string;
  missingOptionLabel?: (id: string) => string;
  onChange: (value: string | string[]) => void;
};

/** Searchable category picker that keeps selected, missing references visible. */
export function RuleSetSelect({
  ruleSets,
  value,
  mode,
  disabled,
  placeholder,
  missingOptionLabel,
  onChange,
}: RuleSetSelectProps) {
  const knownIds = new Set(ruleSets.map((ruleSet) => ruleSet.id));
  const selectedIds = Array.isArray(value) ? value : value ? [value] : [];
  const missingOptions = [...new Set(selectedIds)]
    .filter((id) => !knownIds.has(id))
    .map((id) => ({
      value: id,
      label: missingOptionLabel?.(id) ?? t('pol.common.missingReference'),
    }));

  return (
    <Select
      mode={mode}
      showSearch
      optionFilterProp="label"
      filterOption={(input, option) => (
        Boolean(option && 'value' in option)
        && String(option?.label ?? '').toLocaleLowerCase().includes(input.trim().toLocaleLowerCase())
      )}
      value={value}
      disabled={disabled}
      placeholder={placeholder}
      options={buildRuleSetSelectOptions(ruleSets, missingOptions)}
      onChange={(next) => onChange(next as string | string[])}
    />
  );
}
