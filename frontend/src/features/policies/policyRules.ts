import type { TombstoneLabel } from '../../bindings/relayloom/internal/desktop/models';
import { useMissingLabels, useRuleLibrary } from '../../shared/catalog';
import { dnsRuleSetApplicable } from '../../shared/rulePack';
import { missingReferenceLabel } from '../../shared/presentation';

export function usePolicyRules(forDNS = false) {
  const library = useRuleLibrary();
  const tombstones = useMissingLabels();
  const all = library.data ?? [];
  const sets = forDNS ? all.filter(dnsRuleSetApplicable) : all;
  const options = sets.map((set) => ({ value: set.id, label: set.name, kind: 'rule_set' }));
  return {
    ruleSets: sets.map(({ id, name }) => ({ id, name })),
    ruleOptions: options,
    tombstones: tombstones.data,
    missingLabel: (id: string) => missingReferenceLabel('rule_set', tombstones.data?.get(id)),
    withMissing: (values: string[]) => withMissing(values, options, tombstones.data, all),
  };
}

function withMissing(
  values: string[],
  options: { value: string; label: string }[],
  tombstones: Map<string, TombstoneLabel> | undefined,
  all: { id: string; name: string }[],
) {
  return [
    ...options,
    ...values.filter((id) => id && !options.some((item) => item.value === id))
      .map((id) => ({ value: id, label: all.find((item) => item.id === id)?.name ?? missingReferenceLabel('rule_set', tombstones?.get(id)), disabled: true })),
  ];
}
