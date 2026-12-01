import { useQuery } from '@tanstack/react-query';
import { ConfigService, PoliciesService, ResourcesService, SourceService, WorkspaceService } from '../bindings/relayloom/internal/desktop';
import type { TombstoneLabel } from '../bindings/relayloom/internal/desktop/models';
import type { Ref } from '../bindings/relayloom/internal/domain/resources/models';
import type { PickOption } from './workbench';
import { read } from './api';
import { t } from './i18nCore';

export const refKey = (ref: Ref) => ref.kind + '/' + ref.id;

/** Reference-kind wording is resolved per render so it follows the locale. */
export function refKind(kind: string): string {
  switch (kind) {
    case 'node': return t('catalog.ref.node');
    case 'source': return t('catalog.ref.source');
    case 'group': return t('catalog.ref.group');
    case 'builtin': return t('catalog.ref.builtin');
    case 'rule_set': return t('catalog.refKind.ruleSet');
    default: return kind;
  }
}

function refDescription(kind: string): string | undefined {
  switch (kind) {
    case 'source': return t('catalog.refDescription.source');
    case 'node': return t('catalog.refDescription.node');
    case 'group': return t('catalog.refDescription.group');
    case 'builtin': return t('catalog.refDescription.builtin');
    default: return undefined;
  }
}

export function useGroups() {
  return useQuery({ queryKey: ['groups'], queryFn: async () => (await read(ResourcesService.ListGroups())).items ?? [] });
}

export function useProxyChoices(owner?: string) {
  return useQuery({ queryKey: ['groups', 'candidates', owner], queryFn: async (): Promise<PickOption<Ref>[]> => {
    const result = await read(ResourcesService.GetGroupCandidates({ owner }));
    return (result.items ?? []).map((item) => ({
      key: refKey(item.ref), value: item.ref, label: item.name || item.ref.id, kind: item.ref.kind,
      description: item.ref.kind === 'builtin'
        ? `${item.name} · ${refDescription('builtin')}`
        : refDescription(item.ref.kind) ?? refKind(item.ref.kind),
    }));
  } });
}

/** Names recorded when objects were deleted, keyed by object id. */
export function useMissingLabels() {
  return useQuery({ queryKey: ['tombstones'], queryFn: async (): Promise<Map<string, TombstoneLabel>> => {
    const result = await read(WorkspaceService.ListTombstoneLabels());
    return new Map((result.items ?? []).map((item) => [item.id, item]));
  } });
}

export function useRuleLibrary() {
  return useQuery({ queryKey: ['rules'], queryFn: () => read(ResourcesService.ListRules()) });
}

export function useRoutingPolicies() {
  return useQuery({ queryKey: ['routing'], queryFn: async () => (await read(PoliciesService.ListRouting())) ?? [] });
}

export function useDNSPolicies() {
  return useQuery({ queryKey: ['dns'], queryFn: async () => (await read(PoliciesService.ListDNS())) ?? [] });
}

export function useSources() {
  return useQuery({ queryKey: ['sources', 'list'], queryFn: async () => {
    let page = await read(SourceService.List({ limit: 200 }));
    const result = [...(page.items ?? [])];
    while (page.nextCursor) {
      page = await read(SourceService.List({ cursor: page.nextCursor, limit: 200 }));
      result.push(...(page.items ?? []));
    }
    return result;
  } });
}

export function useConfigurations() {
  return useQuery({ queryKey: ['configurations'], queryFn: async () => (await read(ConfigService.List())) ?? [] });
}

export function useResourceNames() {
  const groups = useGroups();
  const rules = useRuleLibrary();
  const routing = useRoutingPolicies();
  const dns = useDNSPolicies();
  const configs = useConfigurations();
  const sources = useSources();
  const names = new Map<string, string>();
  for (const g of groups.data ?? []) names.set(g.id, g.name);
  for (const s of rules.data ?? []) names.set(s.id, s.name);
  for (const r of routing.data ?? []) names.set(r.id, r.name);
  for (const d of dns.data ?? []) names.set(d.id, d.name);
  for (const c of configs.data ?? []) names.set(c.id, c.name);
  for (const src of sources.data ?? []) names.set(src.id, src.name);
  return names;
}
