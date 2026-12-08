import { deepEqual, equal, ok } from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { QueryClient } from '@tanstack/react-query';
import { invalidateScopes, queryKeys, queryScope } from '../src/shared/queryKeys.ts';

test('workspace events subscribe to shared cache scopes and invalidate their nested queries', async () => {
  const shell = readFileSync(new URL('../src/AppShell.tsx', import.meta.url), 'utf8');
  ok(shell.includes('invalidateScopes(query, ...scopes)'));
  const expected = {
    DefinitionChanged: [
      'sources', 'configurations', 'artifact', 'detection', 'diagnostics', 'routingPolicies', 'dnsPolicies', 'ruleSets',
    ],
    SourceRefreshChanged: ['sources', 'configurations', 'artifact', 'detection', 'diagnostics'],
    TargetGenerationChanged: ['artifact', 'diagnostics'],
  };
  for (const [event, scopes] of Object.entries(expected)) {
    const args = shell.match(new RegExp(`Events\\.On\\(${event}, invalidate\\(([\\s\\S]*?)\\)\\)`))?.[1];
    ok(args, event);
    deepEqual(args.trim().split(/\s*,\s*/).filter(Boolean), scopes.map((scope) => `queryScope.${scope}`), event);
  }

  const queries = {
    sources: queryKeys.sourceNodes('source'),
    configurations: queryKeys.configurationTree('config'),
    artifact: queryKeys.artifact('target'),
    detection: queryKeys.detectionResults('source'),
    diagnostics: queryKeys.diagnostics('target'),
    routingPolicies: queryKeys.routingUsage('routing'),
    dnsPolicies: queryKeys.dnsUsage('dns'),
    ruleSets: queryKeys.ruleSets(),
    workspace: queryKeys.workspaceSettings(),
  };
  const cache = new QueryClient();
  for (const [event, scopes] of Object.entries(expected)) {
    for (const key of Object.values(queries)) cache.setQueryData(key, []);
    await invalidateScopes(cache, ...scopes.map((scope) => queryScope[scope]));
    for (const [scope, key] of Object.entries(queries)) {
      equal(cache.getQueryState(key)?.isInvalidated, scopes.includes(scope), `${event} / ${scope}`);
    }
  }
});
