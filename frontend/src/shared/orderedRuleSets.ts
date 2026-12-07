/**
 * Pure ordered rule-set list helpers shared by routing rules and DNS matches.
 * The saved order is the runtime matching priority across both compilers.
 */

/**
 * Reconciles a saved rule-set order with a picker selection.
 * Existing entries keep their positions, removed entries disappear, and newly
 * picked entries append at the end in selection order.
 */
export function reconcileRuleSetReferences(
  current: readonly string[],
  selection: readonly string[],
): string[] {
  const selected = new Set(selection);
  const result = current.filter((id) => selected.has(id));
  const kept = new Set(result);
  for (const id of selection) {
    if (!kept.has(id)) {
      kept.add(id);
      result.push(id);
    }
  }
  return result;
}

/** Moves one saved rule-set reference without touching the others. */
export function moveRuleSetReference(
  ids: readonly string[],
  from: number,
  to: number,
): string[] {
  const next = [...ids];
  if (from < 0 || from >= next.length || to < 0 || to >= next.length || from === to) return next;
  const [moving] = next.splice(from, 1);
  next.splice(to, 0, moving);
  return next;
}

/** Removes exactly the addressed reference and keeps the remaining order. */
export function removeRuleSetReference(ids: readonly string[], id: string): string[] {
  return ids.filter((item) => item !== id);
}
