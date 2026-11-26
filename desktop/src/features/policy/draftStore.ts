/**
 * The policy draft store — where an *unsaved* policy draft survives outside the
 * React tree.
 *
 * Why it exists: the workbench keeps each route mounted, so switching to
 * 设备与节点 and back (and hiding the window to the tray) cannot lose a draft by
 * construction. A renderer reload or a new app process is a different story —
 * every component's memory is gone. The requirement is that an unsaved policy
 * draft survives that too unless the user explicitly discards it, and the
 * frozen bridge has **no** operation for persisting renderer state (and must not
 * grow one), so the draft is kept in the renderer's own `localStorage`.
 *
 * Two properties this file has to keep honest:
 *
 *  - it never throws into the editor: storage can be unavailable (a disabled
 *    quota, a non-persistent partition) and a policy editor that cannot write a
 *    scratch copy must still work;
 *  - it stores the *wire* document plus the revision it was edited from, so the
 *    boot path can tell "nothing changed while you were away" from "someone
 *    else saved a newer revision" without guessing.
 *
 * The stored draft carries no secret: a policy document is the shared business
 * document, the same one the backend serves over `policy.getCurrent`.
 */

import type { PolicyDoc } from './model';

/** Versioned key: a shape change must not be read as a valid old draft. */
const KEY = 'pc.policy.draft.v1';

export interface StoredPolicyDraft {
  /** The policy revision this draft was edited from. */
  baseRevision: number;
  /** The assembled wire document (exactly what validate/save would send). */
  document: PolicyDoc;
  /** The draft's version name — the human-readable marker of this draft. */
  version: string;
  savedAt: string;
}

let cached: Storage | null | undefined;

/** localStorage when it is really usable, else null (probed once). */
function storage(): Storage | null {
  if (cached !== undefined) return cached;
  cached = null;
  try {
    const candidate = window.localStorage;
    const probe = `${KEY}.probe`;
    candidate.setItem(probe, '1');
    candidate.removeItem(probe);
    cached = candidate;
  } catch {
    cached = null;
  }
  return cached;
}

export function readStoredDraft(): StoredPolicyDraft | null {
  const store = storage();
  if (!store) return null;
  try {
    const raw = store.getItem(KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as StoredPolicyDraft;
    if (
      typeof parsed?.baseRevision !== 'number' ||
      typeof parsed.version !== 'string' ||
      parsed.document === null ||
      typeof parsed.document !== 'object'
    ) {
      return null;
    }
    return parsed;
  } catch {
    return null;
  }
}

/** Write (or, with `null`, clear) the draft. Never throws into the editor. */
export function writeStoredDraft(draft: StoredPolicyDraft | null): void {
  const store = storage();
  if (!store) return;
  try {
    if (draft) store.setItem(KEY, JSON.stringify(draft));
    else store.removeItem(KEY);
  } catch {
    /* a full quota or a read-only partition must not break editing */
  }
}

/** True when the persisted draft is byte-identical to `document`. */
export function isSameDocument(draft: StoredPolicyDraft, document: PolicyDoc): boolean {
  try {
    return JSON.stringify(draft.document) === JSON.stringify(document);
  } catch {
    return false;
  }
}
