import { useQuery } from '@tanstack/react-query';
import { ConfigService, PoliciesService, ResourcesService, SourceService } from '../bindings/relayloom/internal/desktop';
import type { Ref } from '../bindings/relayloom/internal/domain/resources/models';
import type { PickOption } from './workbench';
import { read } from './api';

export const refKey = (ref: Ref) => ref.kind + '/' + ref.id;
export const refKind: Record<string, string> = {
  node: '单个节点', source: '订阅来源', group: '代理组', builtin: '内置出口',
  rule_node: '规则集节点', rule_set: '规则集',
};

const refDescription: Record<string, string> = {
  source: '整个订阅来源（订阅刷新时自动同步全部节点）',
  node: '仅固定选中这一个节点',
  group: '嵌套引用已有代理组',
  builtin: 'DIRECT 直连 / REJECT 拦截',
};

export function useGroups() {
  return useQuery({ queryKey: ['groups'], queryFn: async () => (await read(ResourcesService.ListGroups())).items ?? [] });
}

export function useProxyChoices(owner?: string) {
  return useQuery({ queryKey: ['groups', 'candidates', owner], queryFn: async (): Promise<PickOption<Ref>[]> => {
    const result = await read(ResourcesService.GetGroupCandidates({ owner }));
    return (result.items ?? []).map((item) => ({
      key: refKey(item.ref), value: item.ref, label: item.name || item.ref.id, kind: item.ref.kind,
      description: item.ref.kind === 'builtin' ? `${item.name} · ${refDescription.builtin}` : refDescription[item.ref.kind] ?? refKind[item.ref.kind],
    }));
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
  for (const n of rules.data?.nodes ?? []) names.set(n.id, n.name);
  for (const s of rules.data?.sets ?? []) names.set(s.id, s.name);
  for (const r of routing.data ?? []) names.set(r.id, r.name);
  for (const d of dns.data ?? []) names.set(d.id, d.name);
  for (const c of configs.data ?? []) names.set(c.id, c.name);
  for (const src of sources.data ?? []) names.set(src.id, src.name);
  return names;
}
