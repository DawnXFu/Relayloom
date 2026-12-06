import { useCallback, useRef, useState } from 'react';
import { ServiceError, failureMessage } from './api';
import { draftEquals } from './presentation';
import { serviceFieldIssues, type ServiceFieldIssue } from './useServiceMutation';
import { useDraftGuard } from './workbench';

/** The backend refused the write because the object changed underneath us. */
export function isRevisionConflict(error: unknown): boolean {
  return error instanceof ServiceError && error.problem?.code === 'REVISION_CONFLICT';
}

export interface VersionedDraftOptions<T> {
  /** Dirty check; defaults to a structural comparison. */
  equals?: (baseline: T, draft: T) => boolean;
  /** Local gate: returning `false` cancels the save (e.g. advisory validation). */
  beforeSave?: (draft: T, baseline: T) => boolean;
  /**
   * Persists the draft and resolves with the authoritative saved object (the
   * new baseline). Resolve with `undefined` when the caller re-reads elsewhere.
   */
  save?: (draft: T, baseline: T) => Promise<T | void>;
  /** A conflicting revision arrived; the caller usually refetches. */
  onConflict?: () => void;
  /** Discard callback for the navigation guard; defaults to `reset`. */
  discard?: () => void;
}

export interface VersionedDraft<T> {
  /** Last known server revision. */
  baseline: T;
  /** What the form is editing. */
  draft: T;
  dirty: boolean;
  saving: boolean;
  error: string | null;
  fieldIssues: ServiceFieldIssue[];
  conflict: boolean;
  setDraft: (next: T | ((current: T) => T)) => void;
  /** Adopts a fresh server revision while the form is clean. */
  adopt: (next: T) => boolean;
  /** Replaces both baseline and draft (e.g. after a create). */
  replace: (next: T) => void;
  /** Drops local edits and returns to the server revision. */
  reset: () => void;
  /** Persists the draft; resolves `true` when the baseline moved. */
  save: (force?: boolean) => Promise<boolean>;
  clearConflict: () => void;
  /** Dismisses the inline error without touching the draft. */
  clearError: () => void;
}

/**
 * One versioned form draft: baseline, draft, dirty check, external revision
 * adoption, `REVISION_CONFLICT` recovery, and navigation-guard registration.
 *
 * Callers render the server's authoritative `fieldIssues` instead of
 * re-deriving validation; anything the backend rejects lands here.
 */
export function useVersionedDraft<T>(initial: T, options: VersionedDraftOptions<T> = {}): VersionedDraft<T> {
  const [baseline, setBaseline] = useState<T>(initial);
  const [draft, setDraftState] = useState<T>(initial);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [fieldIssues, setFieldIssues] = useState<ServiceFieldIssue[]>([]);
  const [conflict, setConflict] = useState(false);

  // Refs keep the registered guard pointed at the newest callbacks without
  // re-registering mid-edit.
  const current = useRef({ options, equals: options.equals ?? draftEquals, draft, baseline });
  current.current = {
    options,
    equals: options.equals ?? draftEquals,
    draft,
    baseline,
  };
  const equals = current.current.equals;
  const dirty = !equals(baseline, draft);

  const setDraft = useCallback((next: T | ((currentValue: T) => T)) => {
    setDraftState((currentValue) =>
      typeof next === 'function' ? (next as (value: T) => T)(currentValue) : next,
    );
  }, []);

  const adopt = useCallback(
    (next: T) => {
      // Never clobber unsaved edits; the caller surfaces a revision notice.
      if (current.current.equals(current.current.baseline, current.current.draft)) {
        setBaseline(next);
        setDraftState(next);
        return true;
      }
      return false;
    },
    [],
  );

  const replace = useCallback((next: T) => {
    setBaseline(next);
    setDraftState(next);
    setError(null);
    setFieldIssues([]);
    setConflict(false);
  }, []);

  const reset = useCallback(() => {
    setDraftState(baseline);
    setError(null);
    setFieldIssues([]);
  }, [baseline]);

  const clearConflict = useCallback(() => setConflict(false), []);
  const clearError = useCallback(() => {
    setError(null);
    setFieldIssues([]);
  }, []);

  // Latest values via refs so the guard is not re-registered mid-edit.
  const save = useCallback(async (force = false): Promise<boolean> => {
    const { options: opts, equals: eq } = current.current;
    if (!opts.save) return false;
    if (!force && eq(current.current.baseline, current.current.draft)) return true;
    if (opts.beforeSave && !opts.beforeSave(current.current.draft, current.current.baseline)) {
      return false;
    }
    setSaving(true);
    setError(null);
    setFieldIssues([]);
    setConflict(false);
    try {
      const saved = await opts.save(current.current.draft, current.current.baseline);
      if (saved !== undefined) {
        setBaseline(saved);
        setDraftState(saved);
      } else {
        setBaseline(current.current.draft);
      }
      return true;
    } catch (err) {
      if (isRevisionConflict(err)) {
        setConflict(true);
        opts.onConflict?.();
      } else {
        setError(failureMessage(err));
        setFieldIssues(serviceFieldIssues(err));
      }
      return false;
    } finally {
      setSaving(false);
    }
  }, []);

  const discard = options.discard ?? reset;
  useDraftGuard(dirty, save, discard);

  return {
    baseline,
    draft,
    dirty,
    saving,
    error,
    fieldIssues,
    conflict,
    setDraft,
    adopt,
    replace,
    reset,
    save,
    clearConflict,
    clearError,
  };
}
