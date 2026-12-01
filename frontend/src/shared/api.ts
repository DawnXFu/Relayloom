import type { FieldIssue, Problem, Result } from '../bindings/relayloom/internal/desktop/models';
import { t, tk } from './i18nCore';
import type { Params } from './i18nCore';

/** The generated model allows undefined values; the dictionary does not. */
function problemParams(source?: { [key: string]: string | undefined } | null): Params | undefined {
  if (!source) return undefined;
  const params: Params = {};
  for (const [name, value] of Object.entries(source)) if (value !== undefined) params[name] = value;
  return Object.keys(params).length ? params : undefined;
}

/**
 * Translates one structured problem. The backend always fills `message` in the
 * locale that was active when the call ran, so it is the last resort; a
 * `messageKey` lets the same failure re-render after a language switch without
 * repeating the request.
 */
export function problemText(problem?: Problem | null): string {
  if (!problem) return '';
  const params = problemParams(problem.params);
  if (problem.messageKey) {
    const translated = tk(problem.messageKey, params, '');
    if (translated) return translated;
  }
  if (problem.code) {
    const translated = tk('err.code.' + problem.code, params, '');
    if (translated) return translated;
  }
  return problem.message || '';
}

/** Translates one field-level validation message the same way. */
export function fieldIssueText(issue: FieldIssue): string {
  const params = problemParams(issue.params);
  if (issue.messageKey) {
    const translated = tk(issue.messageKey, params, '');
    if (translated) return translated;
  }
  return issue.message;
}

export class ServiceError extends Error {
  constructor(readonly problem?: Problem | null) {
    super(problemText(problem) || t('app.unavailable'));
  }
}

export function unwrap<T>(result: Result<T>): T {
  if (!result.ok) throw new ServiceError(result.error);
  return result.data as T;
}

export async function read<T>(request: PromiseLike<Result<T>>): Promise<T> {
  return unwrap(await request);
}

export function failureMessage(error: unknown): string {
  if (error instanceof ServiceError) return problemText(error.problem) || t('app.unavailable');
  return t('app.disconnected');
}
