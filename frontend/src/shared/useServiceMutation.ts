import { useCallback, useRef, useState } from 'react';
import { ServiceError, failureMessage, fieldIssueText } from './api';
import type { FieldIssue } from '../bindings/relayloom/internal/desktop/models';

/** One backend field violation, already translated for display. */
export interface ServiceFieldIssue {
  path: string;
  message: string;
}

export interface ServiceMutation {
  busy: boolean;
  error: string | null;
  fieldIssues: ServiceFieldIssue[];
  /**
   * Runs one service call, presenting any `ServiceError` (including the
   * authoritative `fieldIssues`) through the returned state. Resolves with the
   * call's value, or `undefined` when it failed.
   *
   * `handleError` lets a caller take over a recognized gate (for example the
   * `CONFIRMATION_REQUIRED` flow); returning `true` suppresses the inline error
   * because the gate has already presented it.
   */
  run: <T>(action: () => Promise<T>, handleError?: (error: unknown) => boolean | Promise<boolean>) => Promise<T | undefined>;
  reset: () => void;
}

/** Maps the backend's authoritative field issues onto display rows. */
export function serviceFieldIssues(error: unknown): ServiceFieldIssue[] {
  if (!(error instanceof ServiceError)) return [];
  const issues: FieldIssue[] = error.problem?.fieldIssues ?? [];
  return issues.map((issue) => ({ path: issue.path, message: fieldIssueText(issue) }));
}

/**
 * The single `[busy, error, run]` contract for service mutations.
 *
 * Components keep lightweight UI validation for instant feedback, but the
 * authoritative result of a save always comes back here: the backend's
 * `FieldIssues` are rendered verbatim instead of being re-derived in the UI.
 */
export function useServiceMutation(): ServiceMutation {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [fieldIssues, setFieldIssues] = useState<ServiceFieldIssue[]>([]);
  // A mutation that finished after unmount must not set state.
  const mounted = useRef(true);
  // React 19 StrictMode mounts twice; reset on every render keeps `mounted`
  // correct without a cleanup that would fight the second mount.
  mounted.current = true;
  const alive = () => mounted.current;

  const run = useCallback(async <T,>(
    action: () => Promise<T>,
    handleError?: (error: unknown) => boolean | Promise<boolean>,
  ): Promise<T | undefined> => {
    setBusy(true);
    setError(null);
    setFieldIssues([]);
    try {
      return await action();
    } catch (err) {
      let handled = false;
      try {
        handled = (await handleError?.(err)) === true;
      } catch {
        handled = false;
      }
      if (!handled && alive()) {
        setError(failureMessage(err));
        setFieldIssues(serviceFieldIssues(err));
      }
      return undefined;
    } finally {
      if (alive()) setBusy(false);
    }
  }, []);

  const reset = useCallback(() => {
    setError(null);
    setFieldIssues([]);
  }, []);

  return { busy, error, fieldIssues, run, reset };
}
