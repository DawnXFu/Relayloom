import type { ConfigurationTree } from '../bindings/relayloom/internal/desktop/models';
import type { Configuration, Ref } from '../bindings/relayloom/internal/domain/resources/models';

type NamedRef = { id: string; name: string };
export type ReplacementOption = { value: string; label: string };

export function replacementOptions(
  config: Configuration, tree: ConfigurationTree | undefined, target: Ref,
  sets: NamedRef[] = [], excludedGroup?: string,
): ReplacementOption[] {
  let candidates: NamedRef[] = [];
  switch (target.kind) {
    case 'source':
      candidates = (tree?.sources ?? []).filter((source) => !source.missing);
      break;
    case 'node':
      candidates = (tree?.sources ?? []).filter((source) => !source.missing)
        .flatMap((source) => (source.nodes ?? []).filter((node) => !node.missing));
      break;
    case 'group':
      candidates = (config.groups ?? []).filter((group) => group.id !== excludedGroup);
      break;
    case 'rule_set':
      candidates = sets;
      break;
  }
  return candidates.filter((item) => item.id !== target.id).map(({ id, name }) => ({ value: id, label: name }));
}

export function suppressedSources(tree?: ConfigurationTree) {
  return (tree?.suppressed ?? []).filter(({ kind }) => kind === 'source' || kind === 'node');
}

export function suppressedResourceOperation(tree: ConfigurationTree, resource: Ref) {
  return (tree.restorable ?? []).some(({ kind, id }) => kind === resource.kind && id === resource.id)
    ? 'restore-management'
    : 'purge-suppressed';
}
