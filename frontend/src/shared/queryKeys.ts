import type { QueryClient, QueryKey } from '@tanstack/react-query';

/**
 * Central React Query key definitions.
 *
 * Every query and every invalidation references these factories so a key
 * written in one feature cannot silently drift from the same data defined in
 * another (for example `['settings']` vs `['workspace', 'settings']`).
 */
export const queryKeys = {
  sources: () => ['sources'] as const,
  sourceList: () => ['sources', 'list'] as const,
  sourceNodes: (id: string) => ['sources', id, 'nodes'] as const,
  sourceEditable: (id: string) => ['sources', id, 'editable'] as const,
  sourceRecords: (entryId: string) => ['sources', 'records', entryId] as const,
  configurations: () => ['configurations'] as const,
  configurationTree: (id: string) => ['configurations', 'tree', id] as const,
  brokenReferences: (id: string) => ['configurations', 'brokenReferences', id] as const,
  configurationBindings: (id: string) => ['configurations', 'bindings', id] as const,
  ruleSets: () => ['ruleSets'] as const,
  routingPolicies: () => ['routingPolicies'] as const,
  routingUsage: (id?: string) => ['routingPolicies', 'usage', id] as const,
  dnsPolicies: () => ['dnsPolicies'] as const,
  dnsUsage: (id?: string) => ['dnsPolicies', 'usage', id] as const,
  artifact: (id: string) => ['artifact', id] as const,
  subscription: (id: string) => ['subscription', id] as const,
  subscriptionURL: (id: string) => ['subscription', 'url', id] as const,
  subscriptionLANURL: (id: string) => ['subscription', 'lanUrl', id] as const,
  subscriptionServer: () => ['subscription', 'server'] as const,
  diagnostics: (subjectId?: string) => ['diagnostics', subjectId] as const,
  workspaceSettings: () => ['workspace', 'settings'] as const,
  workspaceKernels: () => ['workspace', 'kernels'] as const,
  desktopIntegration: () => ['workspace', 'desktopIntegration'] as const,
  activityLogs: () => ['logs'] as const,
  tasks: () => ['tasks'] as const,
  detectionResults: (sourceId: string) => ['detection', 'source', sourceId, 'results'] as const,
  builtinPacks: () => ['rule-packs', 'builtin'] as const,
  builtinDnsPacks: () => ['dns-packs', 'builtin'] as const,
} as const;

/**
 * Cache roots for prefix invalidation when one mutation touches a whole domain
 * rather than a single key. `invalidateQueries({ queryKey: queryScope.sources })`
 * invalidates `['sources']`, `['sources','list']`, `['sources',id,...]`, etc.
 */
export const queryScope = {
  sources: ['sources'] as const,
  configurations: ['configurations'] as const,
  artifact: ['artifact'] as const,
  detection: ['detection'] as const,
  diagnostics: ['diagnostics'] as const,
  routingPolicies: ['routingPolicies'] as const,
  dnsPolicies: ['dnsPolicies'] as const,
  ruleSets: ['ruleSets'] as const,
  subscription: ['subscription'] as const,
  workspace: ['workspace'] as const,
  tasks: ['tasks'] as const,
  logs: ['logs'] as const,
} as const;

export const configurationRepairScopes = [
  queryScope.configurations, queryScope.sources, queryScope.routingPolicies,
  queryScope.dnsPolicies, queryScope.ruleSets, queryScope.artifact, queryScope.diagnostics,
];

/** Invalidate several domain scopes at once instead of the whole cache. */
export async function invalidateScopes(client: QueryClient, ...scopes: QueryKey[]) {
  await Promise.all(scopes.map((queryKey) => client.invalidateQueries({ queryKey })));
}
