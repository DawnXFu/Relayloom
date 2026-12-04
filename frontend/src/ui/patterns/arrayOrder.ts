/** Pure immutable array-element move helper used by ordered lists. */
export function moved<T>(values: T[], from: number, to: number): T[] {
  if (from < 0 || from >= values.length || to < 0 || to >= values.length || from === to) {
    return [...values];
  }
  const next = [...values];
  next.splice(to, 0, ...next.splice(from, 1));
  return next;
}
