import type { Configuration, Group } from '../bindings/relayloom/internal/domain/resources/models';
import type { RefLike } from './refs';

export function createGroupFromSource(
  config: Configuration,
  source: { id: string; name: string },
  mode: 'select' | 'urltest' = 'select',
): Configuration {
  const scope = [...(config.scope ?? [])];
  if (!scope.some((ref) => ref.kind === 'source' && ref.id === source.id)) {
    scope.push({ kind: 'source', id: source.id });
  }
  const existingNames = new Set((config.groups ?? []).map((group) => group.name));
  let name = source.name;
  let suffix = 2;
  while (existingNames.has(name)) {
    name = `${source.name} (${suffix++})`;
  }
  const group: Group = {
    id: `grp-${crypto.randomUUID()}`,
    name,
    mode,
    members: [{ kind: 'source', id: source.id } as RefLike],
  };
  return { ...config, scope, groups: [...(config.groups ?? []), group] };
}
