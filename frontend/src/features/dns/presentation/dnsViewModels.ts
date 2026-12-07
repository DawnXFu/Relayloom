import { dnsRuleSetApplicable } from '../../../shared/rulePack.ts';
import {
  moveRuleSetReference,
  reconcileRuleSetReferences,
  removeRuleSetReference,
} from '../../../shared/orderedRuleSets.ts';
import { t } from '../../../shared/i18nCore.ts';
import type { MessageKey, Params } from '../../../shared/i18nCore.ts';

/**
 * Pure presentation helpers for the workspace DNS policy catalog and detail
 * page. Shapes mirror the Wails DTOs structurally so Node tests can exercise
 * the invariants without React, TanStack Query or generated bindings.
 */

export type DnsResolverLike = {
  id: string;
  name: string;
  protocol: string;
  address: string;
  bootstrapId?: string;
  outbound?: { kind: string; id: string } | null;
  outboundReq?: string;
};

export type DnsMatchLike = {
  id?: string;
  ruleSetIds?: string[] | null;
  /** Legacy pre-release field normalized when reading old fixtures. */
  ruleSetId?: string;
  resolverId: string;
};

export function dnsMatchRuleSetIds(match: Pick<DnsMatchLike, 'ruleSetIds' | 'ruleSetId'>): string[] {
  if (Array.isArray(match.ruleSetIds)) return match.ruleSetIds;
  return match.ruleSetId ? [match.ruleSetId] : [];
}

export type DnsDefinitionLike = {
  enabled: boolean;
  resolvers?: DnsResolverLike[] | null;
  matches?: DnsMatchLike[] | null;
  defaultResolverId?: string;
};

export type DnsPolicyLike = {
  id: string;
  configId?: string;
  name: string;
  revision?: string;
  mode: string;
  localDns?: DnsDefinitionLike | null;
  subscriptionDns?: DnsDefinitionLike | null;
  origin?: { sourceConfigId?: string; originId?: string } | null;
};

export type DnsConfigLike = {
  id: string;
  name: string;
  dnsPolicyRef?: string;
};

/** Structural mirror of the Wails RuleSet DTO used by applicability checks. */
export type DnsRuleSetLike = {
  id: string;
  name: string;
  revision?: string;
  sourceKind: string;
  atoms?: { kind: string; value: string }[] | null;
  remote?: { url: string; format: string; matchKind: string } | null;
  remoteVariants?: {
    mihomo?: { url: string; format: string; matchKind: string } | null;
    singbox?: { url: string; format: string; matchKind: string } | null;
  } | null;
  geo?: { kind: string; code: string; singboxUrl?: string } | null;
  downloadOutbound?: { kind: string; id: string } | null;
  refreshSeconds?: number | null;
};

export type DnsLayer = 'local' | 'subscription';

export type DnsIdAllocator = () => string;

/** The backend byte limit for policy and resolver names. */
const nameByteLimit = 160;
const resolverLimit = 100;
const matchLimit = 1000;
const addressLimit = 2048;
const domainLimit = 253;

export function utf8ByteLength(value: string): number {
  return new TextEncoder().encode(value).length;
}

export function dnsHasOrigin(policy?: Pick<DnsPolicyLike, 'origin'> | null): boolean {
  return Boolean(policy?.origin);
}

/** Only follow mode consumes the upstream subscription definition. */
export function requiresUpstream(mode: string): boolean {
  return mode === 'follow';
}

/** follow/local labels; an unknown mode reads as "not set". */
export function dnsModeLabel(mode: string, hasOrigin: boolean): string {
  switch (mode) {
    case 'follow':
      return t(hasOrigin ? 'cfg.owned.policy.follow' : 'pol.dns.followNoOrigin');
    case 'local':
      return t('cfg.owned.policy.localDns');
    default:
      return t('pol.dns.modeUnset');
  }
}

function normalizeDefinition(def?: DnsDefinitionLike | null): DnsDefinitionLike {
  return {
    enabled: Boolean(def?.enabled),
    resolvers: [...(def?.resolvers ?? [])],
    matches: [...(def?.matches ?? [])],
    defaultResolverId: def?.defaultResolverId ?? '',
  };
}

export function emptyDnsDefinition(enabled = false): DnsDefinitionLike {
  return { enabled, resolvers: [], matches: [], defaultResolverId: '' };
}

/** follow: origin present, subscription enabled, resolvers present, valid default. */
export function dnsUpstreamMissing(policy?: DnsPolicyLike | null): boolean {
  if (!policy) return false;
  if (!requiresUpstream(policy.mode)) return false;
  const subscription = normalizeDefinition(policy.subscriptionDns);
  const resolvers = subscription.resolvers ?? [];
  return !policy.origin
    || !subscription.enabled
    || resolvers.length === 0
    || !subscription.defaultResolverId
    || !resolvers.some((resolver) => resolver.id === subscription.defaultResolverId);
}

export type DnsProjection = {
  definition: DnsDefinitionLike;
  layer: DnsLayer;
  editable: boolean;
  readonly: boolean;
};

/** Projects the definition the policy actually uses; follow is read-only. */
export function projectDnsDefinition(policy?: DnsPolicyLike | null): DnsProjection {
  if (!policy) {
    return { definition: emptyDnsDefinition(), layer: 'local', editable: false, readonly: true };
  }
  const layer: DnsLayer = policy.mode === 'follow' ? 'subscription' : 'local';
  return {
    definition: normalizeDefinition(layer === 'subscription' ? policy.subscriptionDns : policy.localDns),
    layer,
    editable: layer === 'local',
    readonly: layer !== 'local',
  };
}

export type DnsCatalogItem = {
  id: string;
  name: string;
  mode: string;
  modeLabel: string;
  hasOrigin: boolean;
  upstreamMissing: boolean;
  referenceCount: number;
  defaultResolverName: string;
  defaultResolverMissing: boolean;
  resolverCount: number;
  matchCount: number;
  missingRuleSetCount: number;
};

export function countDnsReferences(
  policyId: string,
  configurations: readonly Pick<DnsConfigLike, 'dnsPolicyRef'>[],
): number {
  return configurations.filter((config) => config.dnsPolicyRef === policyId).length;
}

export function buildDnsCatalogItem(
  policy: DnsPolicyLike,
  referenceCount = 0,
  knownRuleSetIds?: ReadonlySet<string>,
): DnsCatalogItem {
  const projection = projectDnsDefinition(policy);
  const definition = projection.definition;
  const resolvers = definition.resolvers ?? [];
  const matches = definition.matches ?? [];
  const defaultId = definition.defaultResolverId ?? '';
  const defaultResolver = resolvers.find((resolver) => resolver.id === defaultId);
  const defaultResolverMissing = Boolean(defaultId) && !defaultResolver;

  let missingRuleSetCount = 0;
  if (knownRuleSetIds) {
    const missing = new Set<string>();
    for (const match of matches) {
      for (const rsId of dnsMatchRuleSetIds(match)) {
        if (rsId && !knownRuleSetIds.has(rsId)) missing.add(rsId);
      }
    }
    missingRuleSetCount = missing.size;
  }

  return {
    id: policy.id,
    name: policy.name,
    mode: policy.mode,
    modeLabel: dnsModeLabel(policy.mode, dnsHasOrigin(policy)),
    hasOrigin: dnsHasOrigin(policy),
    upstreamMissing: dnsUpstreamMissing(policy),
    referenceCount,
    defaultResolverName: defaultId
      ? (defaultResolver
        ? (defaultResolver.name?.trim() || t('pol.value.unnamedResolver'))
        : t('pol.common.missingReference'))
      : t('pol.value.unset'),
    defaultResolverMissing,
    resolverCount: resolvers.length,
    matchCount: matches.length,
    missingRuleSetCount,
  };
}

export function filterDnsCatalogItems(
  items: readonly DnsCatalogItem[],
  query: string,
): DnsCatalogItem[] {
  const q = query.trim().toLocaleLowerCase();
  if (!q) return [...items];
  return items.filter((item) => (
    item.name.toLocaleLowerCase().includes(q)
    || item.mode.toLocaleLowerCase().includes(q)
    || item.modeLabel.toLocaleLowerCase().includes(q)
    || item.defaultResolverName.toLocaleLowerCase().includes(q)
  ));
}

export type DnsIssueCode =
  | 'name_required'
  | 'name_too_long'
  | 'copy_name_invalid'
  | 'invalid_mode'
  | 'resolver_limit'
  | 'match_limit'
  | 'resolver_id_required'
  | 'duplicate_resolver_id'
  | 'resolver_name_required'
  | 'resolver_name_too_long'
  | 'unsupported_protocol'
  | 'address_required'
  | 'address_too_long'
  | 'address_invalid'
  | 'address_userinfo_not_allowed'
  | 'address_fragment_not_allowed'
  | 'address_query_not_allowed'
  | 'address_port_invalid'
  | 'address_zone_not_allowed'
  | 'address_path_required'
  | 'address_path_not_allowed'
  | 'address_domain_invalid'
  | 'bootstrap_required'
  | 'bootstrap_not_allowed'
  | 'bootstrap_missing'
  | 'bootstrap_cycle'
  | 'outbound_requirement_invalid'
  | 'default_resolver_required'
  | 'default_resolver_missing'
  | 'match_resolver_missing'
  | 'rule_set_missing'
  | 'rule_set_inapplicable'
  | 'upstream_required'
  | 'local_disabled';

export type DnsIssue = {
  code: DnsIssueCode;
  key: MessageKey;
  params?: Params;
};

export type DnsValidationOptions = {
  /**
   * When omitted (query still loading) rule-set existence/applicability is
   * skipped. When supplied — even as an empty list — it is authoritative.
   */
  ruleSets?: readonly DnsRuleSetLike[] | null;
  /**
   * Persisted policy the draft derives from. Mirrors the backend's
   * `prevMatches` tolerance: an unchanged match whose rule set has since
   * disappeared is allowed, while newly missing references still fail.
   */
  prior?: DnsPolicyLike | null;
};

/** Mirrors the service trimming the policy name before `validRuleName`. */
export function validateDnsName(value: string): DnsIssue[] {
  if (!value.trim()) {
    return [{ code: 'name_required', key: 'pol.validation.nameRequired' }];
  }
  if (utf8ByteLength(value.trim()) > nameByteLimit) {
    return [{
      code: 'name_too_long',
      key: 'pol.validation.nameTooLong',
      params: { max: nameByteLimit },
    }];
  }
  return [];
}

/** The copy endpoint trims and rejects "://" and control characters. */
export function validateDnsCopyName(value: string): DnsIssue[] {
  const trimmed = value.trim();
  const nameIssues = validateDnsName(trimmed);
  if (nameIssues.length > 0) return nameIssues;
  if (trimmed.includes('://') || /\p{Cc}/u.test(trimmed)) {
    return [{ code: 'copy_name_invalid', key: 'pol.validation.copyNameInvalid' }];
  }
  return [];
}

const protocols = new Set(['udp', 'tcp', 'tls', 'https']);
const ipv4Pattern = /^\d{1,3}(?:\.\d{1,3}){3}$/;
const domainLabelPattern = /^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?$/;

/** Strict textual IPv4: `netip` rejects leading zeros, so those are domains. */
function isIPv4(value: string): boolean {
  if (!ipv4Pattern.test(value)) return false;
  return value.split('.').every((part) => (
    (part.length === 1 || part[0] !== '0') && Number(part) <= 255
  ));
}

function isIPv6(value: string): boolean {
  if (!value.includes(':')) return false;
  // `netip` accepts an IPv4 tail (e.g. `::ffff:192.168.1.1`). Validate the
  // dotted quad strictly, then check the remaining text as normal IPv6.
  let candidate = value;
  const lastColon = value.lastIndexOf(':');
  const tail = value.slice(lastColon + 1);
  if (tail.includes('.')) {
    if (!isIPv4(tail)) return false;
    // The tail is 32 bits, i.e. two 16-bit groups.
    candidate = `${value.slice(0, lastColon + 1)}0:0`;
  }
  if (!/^[0-9a-fA-F:]+$/.test(candidate)) return false;
  const parts = candidate.split(':');
  if (parts.length < 3) return false;
  if (!candidate.includes('::') && parts.length !== 8) return false;
  return parts.filter((part) => part !== '').every((part) => part.length <= 4);
}

/**
 * Mirrors `ValidRuleAtom` for a domain: ASCII letters, digits, `-` and `.`,
 * 1..253 bytes total, and non-empty 1..63 byte labels without leading or
 * trailing hyphens. A trailing dot is therefore invalid.
 */
function isBasicDomain(value: string): boolean {
  if (!value || utf8ByteLength(value) > domainLimit) return false;
  return value.split('.').every((label) => (
    utf8ByteLength(label) >= 1
    && utf8ByteLength(label) <= 63
    && domainLabelPattern.test(label)
  ));
}

/**
 * Authority as written in the address, before WHATWG URL normalization. Only
 * this segment is inspected so a percent-escape in the path is allowed.
 */
function rawAddressAuthority(address: string): string {
  const slash = address.indexOf('/');
  return slash >= 0 ? address.slice(0, slash) : address;
}

/**
 * Host as written in the address. Keeping the raw spelling matters because
 * WHATWG URL punycodes Unicode and normalizes special-scheme IPv4 hosts.
 */
function rawAddressHost(address: string): string {
  const authority = rawAddressAuthority(address);
  if (authority.startsWith('[')) {
    const end = authority.indexOf(']');
    return end > 1 ? authority.slice(1, end) : '';
  }
  const at = authority.lastIndexOf('@');
  const hostPort = at >= 0 ? authority.slice(at + 1) : authority;
  const colon = hostPort.lastIndexOf(':');
  return colon >= 0 ? hostPort.slice(0, colon) : hostPort;
}

/**
 * Address validation mirrored from `ParseDNSResolverAddress`: host required,
 * no credentials/query/fragment/zone, port 1..65535, https requires a path and
 * the other protocols forbid one, and domain hosts need a bootstrap resolver.
 */
export function validateDnsAddress(
  protocol: string,
  address: string,
  bootstrapId = '',
): DnsIssueCode | '' {
  if (!protocols.has(protocol)) return 'unsupported_protocol';
  if (!address) return 'address_required';
  // The backend measures bytes, not UTF-16 code units.
  if (utf8ByteLength(address) > addressLimit) return 'address_too_long';
  if (address.includes('?')) return 'address_query_not_allowed';
  if (address.includes('#')) return 'address_fragment_not_allowed';

  // Inspect the raw authority first: WHATWG URL punycodes Unicode hosts,
  // normalizes special-scheme IPv4, and rejects bracketed IPv6 zones.
  const authority = rawAddressAuthority(address);
  // `url.User != nil` rejects even an empty userinfo such as `@host`.
  if (authority.includes('@')) return 'address_userinfo_not_allowed';
  const rawHost = rawAddressHost(address);
  if (!rawHost) return 'address_invalid';
  if (rawHost.includes('%')) return 'address_zone_not_allowed';

  let parsed: URL;
  try {
    parsed = new URL(`${protocol}://${address}`);
  } catch {
    return 'address_invalid';
  }
  if (!parsed.hostname) return 'address_invalid';
  if (parsed.username || parsed.password) return 'address_userinfo_not_allowed';

  const port = parsed.port;
  if (port !== '') {
    const numeric = Number(port);
    if (!Number.isInteger(numeric) || numeric < 1 || numeric > 65535) {
      return 'address_port_invalid';
    }
  }

  const isIp = isIPv4(rawHost) || isIPv6(rawHost);
  if (!isIp && !isBasicDomain(rawHost)) return 'address_domain_invalid';

  const hasPath = address.includes('/');
  if (protocol === 'https' && !hasPath) return 'address_path_required';
  if (protocol !== 'https' && hasPath) return 'address_path_not_allowed';

  if (!isIp && !bootstrapId) return 'bootstrap_required';
  return '';
}

export function dnsAddressNeedsBootstrap(address: string): boolean {
  const rawHost = rawAddressHost(address.trim());
  if (!rawHost) return false;
  return !(isIPv4(rawHost) || isIPv6(rawHost));
}

export function dnsOutboundRequirementLabel(value?: string | null): string {
  switch (value ?? '') {
    case '':
      return t('pol.dns.outboundNone');
    case 'required':
      return t('pol.dns.outboundRequired');
    case 'builtin:DIRECT':
      return t('pol.dns.outboundDirect');
    default:
      return value ?? '';
  }
}

function addressIssue(
  issues: DnsIssue[],
  code: DnsIssueCode,
  index: number,
): void {
  const keyByCode: Record<string, MessageKey> = {
    unsupported_protocol: 'pol.dns.validation.unsupportedProtocol',
    address_required: 'pol.dns.validation.addressRequired',
    address_too_long: 'pol.dns.validation.addressTooLong',
    address_invalid: 'pol.dns.validation.addressInvalid',
    address_userinfo_not_allowed: 'pol.dns.validation.addressUserinfo',
    address_fragment_not_allowed: 'pol.dns.validation.addressFragment',
    address_query_not_allowed: 'pol.dns.validation.addressQuery',
    address_port_invalid: 'pol.dns.validation.addressPort',
    address_zone_not_allowed: 'pol.dns.validation.addressZone',
    address_path_required: 'pol.dns.validation.addressPathRequired',
    address_path_not_allowed: 'pol.dns.validation.addressPathNotAllowed',
    address_domain_invalid: 'pol.dns.validation.addressDomain',
    bootstrap_required: 'pol.dns.validation.bootstrapRequired',
  };
  const key = keyByCode[code];
  if (!key) return;
  issues.push({
    code,
    key,
    params: code === 'address_too_long' ? { index, max: addressLimit } : { index },
  });
}

function validateLayer(
  issues: DnsIssue[],
  definition: DnsDefinitionLike,
  requireDefault: boolean,
  ruleSets?: readonly DnsRuleSetLike[] | null,
  previous?: DnsDefinitionLike | null,
): void {
  const resolvers = definition.resolvers ?? [];
  const matches = definition.matches ?? [];

  if (resolvers.length > resolverLimit) {
    issues.push({
      code: 'resolver_limit',
      key: 'pol.dns.validation.resolverLimit',
      params: { max: resolverLimit },
    });
  }
  if (matches.length > matchLimit) {
    issues.push({
      code: 'match_limit',
      key: 'pol.dns.validation.matchLimit',
      params: { max: matchLimit },
    });
  }

  const byId = new Map<string, DnsResolverLike>();
  const seenIds = new Set<string>();
  resolvers.forEach((resolver, index) => {
    const position = index + 1;
    if (!resolver.id) {
      issues.push({
        code: 'resolver_id_required',
        key: 'pol.dns.validation.resolverIdRequired',
        params: { index: position },
      });
    } else if (seenIds.has(resolver.id)) {
      issues.push({
        code: 'duplicate_resolver_id',
        key: 'pol.dns.validation.duplicateResolverId',
        params: { id: resolver.id },
      });
    } else {
      seenIds.add(resolver.id);
      byId.set(resolver.id, resolver);
    }

    if (!resolver.name.trim()) {
      issues.push({
        code: 'resolver_name_required',
        key: 'pol.dns.validation.resolverNameRequired',
        params: { index: position },
      });
    } else if (utf8ByteLength(resolver.name) > nameByteLimit) {
      // The service does not trim resolver names before `validRuleName`, so
      // the backend counts the raw byte length here.
      issues.push({
        code: 'resolver_name_too_long',
        key: 'pol.dns.validation.resolverNameTooLong',
        params: { index: position, max: nameByteLimit },
      });
    }

    const addressCode = validateDnsAddress(
      resolver.protocol,
      resolver.address,
      resolver.bootstrapId ?? '',
    );
    if (addressCode) addressIssue(issues, addressCode, position);

    if (!validOutboundRequirement(resolver.outboundReq)) {
      issues.push({
        code: 'outbound_requirement_invalid',
        key: 'pol.dns.validation.outboundInvalid',
        params: { index: position },
      });
    }
  });

  const defaultId = definition.defaultResolverId ?? '';
  if (requireDefault) {
    if (!defaultId) {
      issues.push({
        code: 'default_resolver_required',
        key: 'pol.dns.validation.defaultRequired',
      });
    } else if (!byId.has(defaultId)) {
      issues.push({
        code: 'default_resolver_missing',
        key: 'pol.dns.validation.defaultMissing',
      });
    }
  } else if (defaultId && !byId.has(defaultId)) {
    issues.push({
      code: 'default_resolver_missing',
      key: 'pol.dns.validation.defaultMissing',
    });
  }

  // Every bootstrap reference must exist, IP literals cannot carry a bootstrap,
  // and every chain must terminate without revisiting a resolver.
  for (const resolver of resolvers) {
    const bootstrapId = resolver.bootstrapId ?? '';
    if (!bootstrapId) continue;
    const seen = new Set<string>([resolver.id]);
    let next = bootstrapId;
    let hasCycleOrMissing = false;
    while (next) {
      if (seen.has(next)) {
        issues.push({
          code: 'bootstrap_cycle',
          key: 'pol.dns.validation.bootstrapCycle',
          params: { name: resolver.name.trim() || t('pol.value.unnamedResolver') },
        });
        hasCycleOrMissing = true;
        break;
      }
      const target = byId.get(next);
      if (!target) {
        issues.push({
          code: 'bootstrap_missing',
          key: 'pol.dns.validation.bootstrapMissing',
          params: {
            index: resolvers.indexOf(resolver) + 1,
            id: next,
          },
        });
        hasCycleOrMissing = true;
        break;
      }
      seen.add(next);
      next = target.bootstrapId ?? '';
    }
    if (!hasCycleOrMissing && resolver.address.trim() && !dnsAddressNeedsBootstrap(resolver.address)) {
      issues.push({
        code: 'bootstrap_not_allowed',
        key: 'pol.dns.validation.bootstrapNotAllowed',
      });
    }
  }

  const knownRuleSets = ruleSets ? new Map(ruleSets.map((set) => [set.id, set])) : undefined;
  // The backend allows a match whose rule set no longer exists only when the
  // exact {RuleSetID, ResolverID} pair was already persisted on this layer.
  const priorMatchKeys = new Set<string>();
  for (const prev of previous?.matches ?? []) {
    for (const rsId of dnsMatchRuleSetIds(prev)) {
      priorMatchKeys.add(JSON.stringify([rsId, prev.resolverId]));
    }
  }
  matches.forEach((match, index) => {
    if (!byId.has(match.resolverId)) {
      issues.push({
        code: 'match_resolver_missing',
        key: 'pol.dns.validation.matchResolverMissing',
        params: { index: index + 1 },
      });
    }
    const ids = dnsMatchRuleSetIds(match);
    if (ids.length === 0) {
      issues.push({
        code: 'rule_set_missing',
        key: 'pol.dns.validation.ruleSetMissing',
        params: { index: index + 1 },
      });
      return;
    }
    if (!knownRuleSets) return;
    for (const rsId of ids) {
      const set = knownRuleSets.get(rsId);
      if (!set) {
        if (priorMatchKeys.has(JSON.stringify([rsId, match.resolverId]))) continue;
        issues.push({
          code: 'rule_set_missing',
          key: 'pol.dns.validation.ruleSetMissing',
          params: { index: index + 1 },
        });
      } else if (!dnsRuleSetApplicable(set)) {
        issues.push({
          code: 'rule_set_inapplicable',
          key: 'pol.dns.validation.ruleSetInapplicable',
          params: { index: index + 1 },
        });
      }
    }
  });
}

function validOutboundRequirement(value?: string | null): boolean {
  switch (value ?? '') {
    case '':
    case 'required':
    case 'builtin:DIRECT':
      return true;
    default:
      return false;
  }
}

function layerNonEmpty(definition: DnsDefinitionLike): boolean {
  return Boolean(
    definition.enabled
    || (definition.resolvers ?? []).length > 0
    || (definition.matches ?? []).length > 0,
  );
}

/** The backend only inspects a local-mode subscription layer when it has resolvers. */
function subscriptionLayerNonEmpty(definition: DnsDefinitionLike): boolean {
  return Boolean(definition.enabled || (definition.resolvers ?? []).length > 0);
}

/**
 * Local structural validation aligned with `ValidateDnsPolicy` /
 * `validateDNSLayer`. The backend remains authoritative for everything else.
 */
export function validateDnsDraft(
  policy: DnsPolicyLike,
  options: DnsValidationOptions = {},
): DnsIssue[] {
  const issues: DnsIssue[] = [...validateDnsName(policy.name)];
  if (policy.mode !== 'follow' && policy.mode !== 'local') {
    issues.push({ code: 'invalid_mode', key: 'pol.dns.validation.invalidMode' });
  }

  const local = normalizeDefinition(policy.localDns);
  const subscription = normalizeDefinition(policy.subscriptionDns);
  const priorLocal = options.prior ? normalizeDefinition(options.prior.localDns) : undefined;
  const priorSubscription = options.prior
    ? normalizeDefinition(options.prior.subscriptionDns)
    : undefined;

  const localIds = new Set(
    (local.resolvers ?? []).map((resolver) => resolver.id).filter(Boolean),
  );
  for (const resolver of subscription.resolvers ?? []) {
    if (resolver.id && localIds.has(resolver.id)) {
      issues.push({
        code: 'duplicate_resolver_id',
        key: 'pol.dns.validation.duplicateResolverId',
        params: { id: resolver.id },
      });
    }
  }

  switch (policy.mode) {
    case 'follow':
      if (dnsUpstreamMissing(policy)) {
        issues.push({ code: 'upstream_required', key: 'pol.dns.validation.upstreamRequired' });
      }
      validateLayer(issues, subscription, true, options.ruleSets, priorSubscription);
      // The dormant local layer is still structurally checked when present,
      // but without demanding a default resolver.
      if (layerNonEmpty(local)) {
        validateLayer(issues, local, false, options.ruleSets, priorLocal);
      }
      break;
    case 'local':
      if (!local.enabled) {
        issues.push({ code: 'local_disabled', key: 'pol.dns.validation.localDisabled' });
      }
      validateLayer(issues, local, true, options.ruleSets, priorLocal);
      if (subscriptionLayerNonEmpty(subscription)) {
        validateLayer(issues, subscription, false, options.ruleSets, priorSubscription);
      }
      break;
    default:
      validateLayer(issues, local, false, options.ruleSets, priorLocal);
      validateLayer(issues, subscription, false, options.ruleSets, priorSubscription);
      break;
  }

  return issues;
}

export function formatDnsIssues(issues: readonly DnsIssue[]): string[] {
  return issues.map((issue) => t(issue.key, issue.params));
}

/** Switching modes only flips the mode; the other layer is never cloned. */
export function switchDnsMode<T extends DnsPolicyLike>(policy: T, nextMode: string): T {
  if (policy.mode === nextMode) return policy;
  return { ...policy, mode: nextMode } as T;
}

/**
 * Mirrors `CloneDNSDefinitionWithNewIDs`: every resolver gets a fresh ID and
 * the default, bootstrap and match references are remapped. The source
 * definition is left untouched.
 */
export function cloneDnsDefinitionWithNewIDs(
  definition: DnsDefinitionLike,
  allocate: DnsIdAllocator,
): { definition: DnsDefinitionLike; idMap: Record<string, string> } {
  const resolvers = definition.resolvers ?? [];
  const idMap: Record<string, string> = {};
  for (const resolver of resolvers) {
    if (!resolver.id) continue;
    idMap[resolver.id] = allocate();
  }
  const clonedResolvers = resolvers.map((resolver) => ({
    ...resolver,
    id: resolver.id ? (idMap[resolver.id] ?? resolver.id) : resolver.id,
    ...(resolver.bootstrapId
      ? { bootstrapId: idMap[resolver.bootstrapId] ?? resolver.bootstrapId }
      : {}),
  }));
  const clonedMatches = (definition.matches ?? []).map((match) => {
    const ids = [...dnsMatchRuleSetIds(match)];
    return {
      ...match,
      ruleSetIds: ids,
      resolverId: idMap[match.resolverId] ?? match.resolverId,
    };
  });
  return {
    definition: {
      enabled: definition.enabled,
      resolvers: clonedResolvers,
      matches: clonedMatches,
      defaultResolverId: idMap[definition.defaultResolverId ?? ''] ?? '',
    },
    idMap,
  };
}

export function makeDnsResolver(
  allocate: DnsIdAllocator,
  overrides: Partial<DnsResolverLike> = {},
): DnsResolverLike {
  return {
    id: allocate(),
    name: '',
    protocol: 'udp',
    address: '',
    bootstrapId: '',
    outboundReq: '',
    ...overrides,
  };
}

export function makeDnsMatch(overrides: Partial<DnsMatchLike> = {}): DnsMatchLike {
  return { id: '', ruleSetIds: [], resolverId: '', ...overrides };
}

export function insertDnsResolver(
  definition: DnsDefinitionLike,
  resolver: DnsResolverLike,
): DnsDefinitionLike {
  return { ...normalizeDefinition(definition), resolvers: [...(definition.resolvers ?? []), resolver] };
}

/**
 * Deleting a resolver drops every reference to it: bootstrap links are
 * cleared, a default pointing at it is unset, and matches using it are
 * removed. Keeping these dangling would make the draft unsaveable.
 */
export function removeDnsResolver(
  definition: DnsDefinitionLike,
  resolverId: string,
): DnsDefinitionLike {
  const resolvers = (definition.resolvers ?? [])
    .filter((resolver) => resolver.id !== resolverId)
    .map((resolver) => (
      resolver.bootstrapId === resolverId ? { ...resolver, bootstrapId: '' } : resolver
    ));
  return {
    ...normalizeDefinition(definition),
    resolvers,
    matches: (definition.matches ?? []).filter((match) => match.resolverId !== resolverId),
    defaultResolverId: definition.defaultResolverId === resolverId
      ? ''
      : (definition.defaultResolverId ?? ''),
  };
}

export function moveDnsResolver(
  definition: DnsDefinitionLike,
  from: number,
  to: number,
): DnsDefinitionLike {
  return { ...normalizeDefinition(definition), resolvers: moved(definition.resolvers ?? [], from, to) };
}

export function updateDnsResolver(
  definition: DnsDefinitionLike,
  resolverId: string,
  patch: Partial<DnsResolverLike>,
): DnsDefinitionLike {
  return {
    ...normalizeDefinition(definition),
    resolvers: (definition.resolvers ?? []).map((resolver) => {
      if (resolver.id !== resolverId) return resolver;
      const next = { ...resolver, ...patch };
      if (patch.address !== undefined && !dnsAddressNeedsBootstrap(next.address)) {
        next.bootstrapId = '';
      }
      return next;
    }),
  };
}

export function setDnsDefaultResolver(
  definition: DnsDefinitionLike,
  resolverId: string,
): DnsDefinitionLike {
  return { ...normalizeDefinition(definition), defaultResolverId: resolverId };
}

export function insertDnsMatch(
  definition: DnsDefinitionLike,
  match: DnsMatchLike,
  at?: number,
): DnsDefinitionLike {
  const matches = [...(definition.matches ?? [])];
  const index = at == null ? matches.length : Math.max(0, Math.min(at, matches.length));
  matches.splice(index, 0, match);
  return { ...normalizeDefinition(definition), matches };
}

export function removeDnsMatch(
  definition: DnsDefinitionLike,
  index: number,
): DnsDefinitionLike {
  return {
    ...normalizeDefinition(definition),
    matches: (definition.matches ?? []).filter((_, position) => position !== index),
  };
}

export function moveDnsMatch(
  definition: DnsDefinitionLike,
  from: number,
  to: number,
): DnsDefinitionLike {
  return { ...normalizeDefinition(definition), matches: moved(definition.matches ?? [], from, to) };
}

export function updateDnsMatch(
  definition: DnsDefinitionLike,
  index: number,
  patch: Partial<DnsMatchLike>,
): DnsDefinitionLike {
  return {
    ...normalizeDefinition(definition),
    matches: (definition.matches ?? []).map((match, position) => (
      position === index ? { ...match, ...patch } : match
    )),
  };
}

export function addDnsMatchRuleSets(
  definition: DnsDefinitionLike,
  index: number,
  ids: readonly string[],
): DnsDefinitionLike {
  return {
    ...normalizeDefinition(definition),
    matches: (definition.matches ?? []).map((match, position) => {
      if (position !== index) return match;
      const current = dnsMatchRuleSetIds(match);
      return {
        ...match,
        ruleSetIds: reconcileRuleSetReferences(current, [...current, ...ids]),
      };
    }),
  };
}

export function moveDnsMatchRuleSet(
  definition: DnsDefinitionLike,
  index: number,
  from: number,
  to: number,
): DnsDefinitionLike {
  return {
    ...normalizeDefinition(definition),
    matches: (definition.matches ?? []).map((match, position) => (
      position === index
        ? { ...match, ruleSetIds: moveRuleSetReference(dnsMatchRuleSetIds(match), from, to) }
        : match
    )),
  };
}

export function removeDnsMatchRuleSet(
  definition: DnsDefinitionLike,
  index: number,
  ruleSetId: string,
): DnsDefinitionLike {
  return {
    ...normalizeDefinition(definition),
    matches: (definition.matches ?? []).map((match, position) => (
      position === index
        ? { ...match, ruleSetIds: removeRuleSetReference(dnsMatchRuleSetIds(match), ruleSetId) }
        : match
    )),
  };
}

function moved<T>(items: readonly T[], from: number, to: number): T[] {
  const next = [...items];
  if (from < 0 || from >= next.length || to < 0 || to >= next.length || from === to) return next;
  const [moving] = next.splice(from, 1);
  next.splice(to, 0, moving);
  return next;
}

/**
 * Bootstrap options for one resolver: exclude itself and any resolver whose
 * own bootstrap chain already leads back to it (which would create a cycle).
 */
export function bootstrapCandidates(
  resolvers: readonly DnsResolverLike[],
  resolverId: string,
): DnsResolverLike[] {
  const byId = new Map(resolvers.map((resolver) => [resolver.id, resolver]));
  return resolvers.filter((candidate) => {
    if (candidate.id === resolverId || !candidate.id) return false;
    const seen = new Set<string>([candidate.id]);
    let next = candidate.bootstrapId ?? '';
    while (next) {
      if (next === resolverId) return false;
      if (seen.has(next)) break;
      seen.add(next);
      next = byId.get(next)?.bootstrapId ?? '';
    }
    return true;
  });
}

export type DnsScopeResolution =
  | { state: 'bound'; config: DnsConfigLike; policy: DnsPolicyLike }
  | { state: 'unbound'; config: DnsConfigLike }
  | { state: 'missing'; config: DnsConfigLike; ref: string };

/** Resolves the `configScopeId` entry: bound policy, unbound, or missing ref. */
export function resolveDnsScope(
  config: DnsConfigLike | undefined,
  policies: readonly DnsPolicyLike[],
): DnsScopeResolution | undefined {
  if (!config) return undefined;
  const ref = config.dnsPolicyRef?.trim();
  if (!ref) return { state: 'unbound', config };
  const policy = policies.find((item) => item.id === ref);
  return policy
    ? { state: 'bound', config, policy }
    : { state: 'missing', config, ref };
}
