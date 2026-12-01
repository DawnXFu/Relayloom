import { useRuleLibrary } from '../../shared/catalog';

export function usePolicyRules(owner?: string) {
  const library = useRuleLibrary();
  const sets = (library.data?.sets ?? []).filter((set) => !set.owner || set.owner === owner);
  return {
    ruleSets: sets.map(({ id, name }) => ({ id, name })),
    ruleOptions: sets.map((set) => ({ value: set.id, label: set.name + (set.owner ? '（私有）' : '') })),
  };
}

export function withMissing(values: string[], options: { value: string; label: string }[]) {
  return [...options, ...values.filter((id) => id && !options.some((item) => item.value === id)).map((id) => ({ value: id, label: '已缺失 · ' + id }))];
}
