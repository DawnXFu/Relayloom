import { useQuery } from '@tanstack/react-query';
import { ConfigService } from '../bindings/relayloom/internal/desktop';
import { read } from './api';
import { queryKeys } from './queryKeys';

/** Diagnostics attached to a configuration (or the whole workspace). */
export function useDiagnostics(subjectId?: string) {
  return useQuery({
    queryKey: queryKeys.diagnostics(subjectId),
    queryFn: async () => (await read(ConfigService.ListDiagnostics({ subjectId }))) ?? [],
  });
}
