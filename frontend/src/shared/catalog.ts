import { useQuery } from '@tanstack/react-query';
import { ConfigService, SourceService } from '../bindings/relayloom/internal/desktop';
import type { Ref } from '../bindings/relayloom/internal/domain/resources/models';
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
    case 'routing_rule': return t('catalog.refKind.routingRule');
    case 'dns_resolver': return t('catalog.refKind.dnsResolver');
    default: return kind;
  }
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
  const configs = useConfigurations();
  const sources = useSources();
  const names = new Map<string, string>();
  for (const c of configs.data ?? []) {
    names.set(c.id, c.name);
    for (const g of c.groups ?? []) names.set(g.id, g.name);
    for (const r of c.ruleSets ?? []) names.set(r.id, r.name);
  }
  for (const src of sources.data ?? []) names.set(src.id, src.name);
  return names;
}
