import type {
  ConfigGroupLike,
  ConfigRefLike,
  ConfigTreeMemberLike,
} from '../../configurations/presentation/configurationViewModels.ts';

export type GroupDiagnosticSummary = {
  id: string;
  empty: boolean;
  hasCycle: boolean;
  missingRefCount: number;
  fixedMissing: boolean;
  hasWarning: boolean;
};

function refKey(ref?: ConfigRefLike | null): string {
  if (!ref || !ref.kind || !ref.id) return '';
  return `${ref.kind}/${ref.id}`;
}

function detectCycles(groups: readonly ConfigGroupLike[]): Set<string> {
  const byId = new Map(groups.map((group) => [group.id, group]));
  const cyclic = new Set<string>();
  const state = new Map<string, 'visiting' | 'done'>();

  function dfs(groupId: string, stack: string[]) {
    const currentState = state.get(groupId);
    if (currentState === 'visiting') {
      const start = stack.indexOf(groupId);
      if (start >= 0) {
        for (const id of stack.slice(start)) cyclic.add(id);
      }
      return;
    }
    if (currentState === 'done') return;

    state.set(groupId, 'visiting');
    stack.push(groupId);
    const group = byId.get(groupId);
    for (const member of group?.members ?? []) {
      if (member.kind === 'group' && byId.has(member.id)) {
        dfs(member.id, stack);
      }
    }
    stack.pop();
    state.set(groupId, 'done');
  }

  for (const group of groups) {
    if (!state.has(group.id)) dfs(group.id, []);
  }
  return cyclic;
}

/**
 * Computes pure per-group health diagnostics for a configuration's private proxy groups:
 * empty group, cycle in group references, unavailable/invalidated members, and invalid fixed outbound.
 */
export function analyzeConfigGroups(
  groups: readonly ConfigGroupLike[],
  availableSourceIds: ReadonlySet<string>,
  availableNodeIds: ReadonlySet<string>,
  invalidatedEdges: readonly ConfigTreeMemberLike[] = [],
): Map<string, GroupDiagnosticSummary> {
  const allGroupIds = new Set(groups.map((group) => group.id));
  const cyclicGroupIds = detectCycles(groups);
  const invalidEdgeKeys = new Set(
    invalidatedEdges
      .filter((edge) => Boolean(edge.invalidatedAt))
      .map((edge) => `${edge.groupId}:${refKey(edge.target)}`),
  );

  function isRefAvailable(ref: ConfigRefLike): boolean {
    if (ref.kind === 'builtin') return ref.id === 'DIRECT' || ref.id === 'REJECT';
    if (ref.kind === 'source') return availableSourceIds.has(ref.id);
    if (ref.kind === 'node') return availableNodeIds.has(ref.id);
    if (ref.kind === 'group') return allGroupIds.has(ref.id);
    return false;
  }

  const result = new Map<string, GroupDiagnosticSummary>();
  for (const group of groups) {
    const members = group.members ?? [];
    const empty = members.length === 0;
    const hasCycle = cyclicGroupIds.has(group.id);

    let missingRefCount = 0;
    for (const member of members) {
      const invalidated = invalidEdgeKeys.has(`${group.id}:${refKey(member)}`);
      if (invalidated || !isRefAvailable(member)) {
        missingRefCount += 1;
      }
    }

    const selectedKey = refKey(group.selected);
    const fixedMissing = group.mode === 'fixed' && (
      !selectedKey
      || !members.some((member) => refKey(member) === selectedKey)
      || !isRefAvailable(group.selected!)
      || invalidEdgeKeys.has(`${group.id}:${selectedKey}`)
    );

    result.set(group.id, {
      id: group.id,
      empty,
      hasCycle,
      missingRefCount,
      fixedMissing,
      hasWarning: empty || hasCycle || missingRefCount > 0 || fixedMissing,
    });
  }
  return result;
}

export function filterConfigGroups<T extends ConfigGroupLike>(groups: readonly T[], query: string): T[] {
  const q = query.trim().toLocaleLowerCase();
  if (!q) return [...groups];
  return groups.filter((group) =>
    group.name.toLocaleLowerCase().includes(q)
    || group.mode.toLocaleLowerCase().includes(q),
  );
}
