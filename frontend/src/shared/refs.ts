export type RefLike = { kind: string; id: string };

export const DIRECT_REF: RefLike = { kind: 'builtin', id: 'DIRECT' };
export const REJECT_REF: RefLike = { kind: 'builtin', id: 'REJECT' };

export function refToKey(ref?: RefLike | null): string {
  if (!ref || !ref.kind || !ref.id) return '';
  return `${ref.kind}/${ref.id}`;
}

export function keyToRef(key: string): RefLike {
  const slash = key.indexOf('/');
  if (slash <= 0) return { kind: 'builtin', id: 'DIRECT' };
  return { kind: key.slice(0, slash), id: key.slice(slash + 1) };
}
