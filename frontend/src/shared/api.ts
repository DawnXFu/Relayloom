import type { Problem, Result } from '../bindings/relayloom/internal/desktop/models';

export class ServiceError extends Error {
  constructor(readonly problem?: Problem | null) {
    super(problem?.message || '工作区请求失败。');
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
  return error instanceof ServiceError ? error.message : '无法连接工作区，请重试。';
}
