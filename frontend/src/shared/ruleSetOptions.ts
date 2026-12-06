import { t } from './i18nCore.ts';

export type RuleSetOptionItem = { id: string; name: string; category?: string };
export type RuleSetSelectOption = { value: string; label: string };
export type RuleSetSelectGroup = { label: string; options: RuleSetSelectOption[] };

/** Builds searchable picker options, grouping categorized rule sets when present. */
export function buildRuleSetSelectOptions(
  ruleSets: readonly RuleSetOptionItem[],
  extraOptions: readonly RuleSetSelectOption[] = [],
): (RuleSetSelectOption | RuleSetSelectGroup)[] {
  const hasCategories = ruleSets.some((set) => Boolean(set.category?.trim()));
  if (!hasCategories) {
    return [
      ...ruleSets.map((set) => ({ value: set.id, label: set.name })),
      ...extraOptions,
    ];
  }

  const buckets = new Map<string, RuleSetSelectOption[]>();
  const uncategorized: RuleSetSelectOption[] = [];
  for (const set of ruleSets) {
    const option = { value: set.id, label: set.name };
    const category = set.category?.trim() ?? '';
    if (!category) {
      uncategorized.push(option);
      continue;
    }
    const list = buckets.get(category) ?? [];
    list.push(option);
    buckets.set(category, list);
  }

  const groups: (RuleSetSelectOption | RuleSetSelectGroup)[] = [...buckets.keys()]
    .sort((left, right) => left.localeCompare(right))
    .map((category) => ({ label: category, options: buckets.get(category) ?? [] }));
  if (uncategorized.length > 0) {
    groups.push({ label: t('rs.category.uncategorized'), options: uncategorized });
  }
  groups.push(...extraOptions);
  return groups;
}
