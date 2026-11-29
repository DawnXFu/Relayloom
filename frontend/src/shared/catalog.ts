import { useQuery } from '@tanstack/react-query';
import { PoliciesService, ResourcesService, SourceService } from '../bindings/relayloom/internal/desktop';
import type { Ref } from '../bindings/relayloom/internal/domain/resources/models';
import type { PickOption } from './workbench';
import { read } from './api';

export const refKey = (ref: Ref) => ref.kind + '/' + ref.id;
export const refKind: Record<string, string> = {
  node: '固定节点', source: '动态来源', group: '代理组', builtin: '内置出口',
  rule_node: '规则集节点', rule_set: '规则集',
};

export function useGroups() {
  return useQuery({ queryKey: ['groups'], queryFn: async () => (await read(ResourcesService.ListGroups())).items ?? [] });
}

export function useProxyChoices(owner?: string) {
  return useQuery({ queryKey: ['groups', 'candidates', owner], queryFn: async (): Promise<PickOption<Ref>[]> => {
    const result = await read(ResourcesService.GetGroupCandidates({ owner }));
    return (result.items ?? []).map((item) => ({
      key: refKey(item.ref), value: item.ref, label: item.name || item.ref.id, description: refKind[item.ref.kind],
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
