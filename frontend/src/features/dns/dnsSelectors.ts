import type { DNSResolver } from '../../bindings/relayloom/internal/domain/resources/models';
import { t } from '../../shared/i18nCore';
import { bootstrapCandidates } from './presentation/dnsViewModels';

export const protocolOptions = [
  { value: 'udp', label: 'UDP' },
  { value: 'tcp', label: 'TCP' },
  { value: 'tls', label: 'DoT (TLS)' },
  { value: 'https', label: 'DoH (HTTPS)' },
];

export function newResolverId(): string {
  const random = typeof crypto !== 'undefined' && 'randomUUID' in crypto
    ? crypto.randomUUID()
    : Math.random().toString(36).slice(2);
  return `dns-${random}`;
}

export function newDnsMatchId(): string {
  const random = typeof crypto !== 'undefined' && 'randomUUID' in crypto
    ? crypto.randomUUID()
    : Math.random().toString(36).slice(2);
  return `dnsm-${random}`;
}

/** Display name for a resolver, never empty. */
export function resolverName(resolver?: DNSResolver): string {
  if (!resolver) return t('pol.common.missingReference');
  return resolver.name.trim() || resolver.address.trim() || t('pol.value.unnamedResolver');
}

/** Bootstrap select options: resolvers that can precede this one, plus a missing marker. */
export function bootstrapOptions(resolver: DNSResolver, resolvers: readonly DNSResolver[]) {
  const candidates = bootstrapCandidates(resolvers, resolver.id) as DNSResolver[];
  const known = new Set(candidates.map((candidate) => candidate.id));
  const missing = resolver.bootstrapId && !known.has(resolver.bootstrapId)
    ? [{ value: resolver.bootstrapId, label: t('pol.common.missingReference') }]
    : [];
  return [
    ...candidates.map((candidate) => ({ value: candidate.id, label: resolverName(candidate) })),
    ...missing,
  ];
}

/** Resolver picker options for the default resolver and match targets. */
export function resolverSelectOptions(resolvers: readonly DNSResolver[], currentId?: string) {
  const known = new Set(resolvers.map((resolver) => resolver.id));
  const missing = currentId && !known.has(currentId)
    ? [{ value: currentId, label: t('pol.common.missingReference') }]
    : [];
  return [
    ...resolvers.map((resolver) => ({ value: resolver.id, label: resolverName(resolver) })),
    ...missing,
  ];
}
