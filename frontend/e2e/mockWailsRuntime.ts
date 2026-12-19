import type { BrokenReferenceLocation } from '../src/bindings/relayloom/internal/application/configurations/models';
import type {
  ConfigDraft, ConfigurationChange, ConfigurationResourceImport, ImportDraft, ManualDefinitionDraft, RefreshState,
  RepairReferencesRequest, RoutingChangeDraft, RulePackCommitRequest, RulePackExportRequest, SettingsUpdate, SourceImpactRequest,
} from '../src/bindings/relayloom/internal/desktop/models';
import type { Configuration, DnsPolicy, Ref, RoutingPolicy, RulePack, RuleSet } from '../src/bindings/relayloom/internal/domain/resources/models';
import {
  configurations, definitions, dnsPolicies, emptyConfig, local, ref, refKey, repairSource,
  routingPolicies, rulesets, settings, standaloneNodes, standaloneSources, timestamp, upstream,
} from './fixtures';

const marker = '[Relayloom virtual Wails]';
const listeners = new Map<string, Set<(event: unknown) => void>>();
export const Create = { Events: {} };
export const Events = {
  On(name: string, callback: (event: unknown) => void) {
    const subscribers = listeners.get(name) ?? new Set();
    listeners.set(name, subscribers);
    subscribers.add(callback);
    return () => { subscribers.delete(callback); };
  },
};
function emit(name: string) {
  for (const callback of listeners.get(name) ?? []) callback({ name, data: {} });
}

const configs = structuredClone(configurations);
const sources = structuredClone(standaloneSources);
const nodes = structuredClone(standaloneNodes);
const defs = structuredClone(definitions);
const owned = new Map([['cfg-prod', structuredClone([upstream, local])], ['cfg-broken', structuredClone([repairSource])]]);
const routes = structuredClone(routingPolicies);
const dns = structuredClone(dnsPolicies);
const sets = structuredClone(rulesets);
const routingUpstream = {
  configId: 'cfg-broken', name: '失效引用测试配置', originId: 'virtual-routing-origin', revision: '1',
  rules: [{ id: 'virtual-upstream-final', name: '上游兜底测试', ruleSetIds: [], isFinal: true, outbound: ref('builtin', 'REJECT') }],
};
const prefs = structuredClone(settings);
const held = ref('source', 'src-held');
const ghost = ref('source', 'RetiredFeed');
const suppressed = [held, ghost];
const deletedNames = new Map([['node/retired-node', '已退役线路'], ['node/inline-stale', '失效行内节点']]);
const subscriptions = new Set(['target-mihomo', 'target-singbox', 'target-uri']);
// The mock gateway mirrors the real scope fields so the settings toggle, the tray
// hint and the LAN NIC switcher render their external-access states in dev mode.
let externalAccess = false;
const mockInterfaces = [
  { name: 'WLAN', address: '192.168.1.10' },
  { name: 'Tailscale', address: '100.64.0.2' },
  { name: 'vEthernet (WSL)', address: '172.27.179.150' },
];
let externalHost = mockInterfaces[0].address;
const desktopIntegration = { autoStart: false };
const serverStatus = () => ({
  state: 'enabled',
  port: prefs.subscriptionPort,
  configuredPort: prefs.subscriptionPort,
  desiredScope: externalAccess ? 'interface' : 'loopback',
  actualScope: externalAccess ? 'interface' : 'loopback',
  desiredHost: externalHost,
  actualHost: externalAccess ? externalHost : '127.0.0.1',
  interfaces: mockInterfaces,
});
const kernel = {
  id: 'sing-box', name: 'sing-box', license: 'GPL-3.0', officialVersion: '1.12.0',
  officialSha256: '0'.repeat(64), installed: true, active: true, installedVersion: '1.12.0',
  supportedProtocols: ['vless', 'vmess', 'trojan', 'shadowsocks', 'hysteria2'],
};
const logs = [
  { id: 'log-generation', time: timestamp, level: 'info', category: 'generation', title: '生产配置已生成', detail: 'Mihomo 与 sing-box 产物已更新' },
  { id: 'log-source', time: timestamp, level: 'warn', category: 'source', title: '订阅记录已抑制', detail: '上游记录已从可用来源中移除' },
];
const tasks = [{
  id: 'task-probe', kind: 'detection', scope: 'source', subjectId: 'src-public',
  state: 'succeeded', progress: 2, total: 2, startedAt: timestamp, finishedAt: timestamp, diagnostics: [],
}];
const probes = defs.map((definition, index) => ({
  definitionId: definition.id, endpointId: 'default', fingerprint: definition.id, tcpState: 'pass',
  udpState: index % 3 === 0 ? 'fail' : 'pass', latencyMs: 45 + index * 17, checkedAt: timestamp,
  exitIp: `192.0.2.${index + 1}`, geo: ['HK', 'JP', 'SG', 'DE', 'US'][index % 5],
}));
const credentialRevisions = new Map<string, string>();
const confirmations = new Map<string, () => unknown>();
const sourceURLs = new Map([['entry-src-public', 'https://subscription.example.test/nodes']]);
const examplePack: RulePack = {
  schemaVersion: 1,
  pack: { id: 'virtual-rules', name: '虚拟规则包', description: '浏览器演示规则' },
  ruleSets: rulesets.map(({ id, name, category, atoms }) => ({ key: id, name, category, atoms })),
};
let revision = 1;
const nextRevision = () => String(++revision);
const same = (left: Ref | null | undefined, right: Ref) => left?.kind === right.kind && left.id === right.id;
const config = (id: string) => required(configs.find((item) => item.id === id), id);
const ownedFor = (id: string) => owned.get(id) ?? [];
const sourceNodes = (id: string) => [...nodes, ...[...owned.values()].flat()].find((item) => item.id === id)?.nodes ?? [];
const resultNodes = (id: string) => sourceNodes(id).map((n) => ({
  id: n.id, name: n.name, definitions: defs.filter((d) => d.nodeId === n.id),
}));
const bump = <T extends { revision?: string }>(item: T) => Object.assign(item, { revision: nextRevision() });
const sort = <T extends { id: string }>(items: T[], order: string[]) => {
  const ranks = new Map(order.map((id, index) => [id, index]));
  items.sort((a, b) => (ranks.get(a.id) ?? Infinity) - (ranks.get(b.id) ?? Infinity));
  return items;
};
class MockProblem extends Error {
  constructor(readonly code: string, message: string) { super(message); }
}
function required<T>(item: T | undefined, id: string): T {
  if (item === undefined) throw new MockProblem('NOT_FOUND', `Virtual resource not found: ${id}`);
  return item;
}
function checkRevision(expected: string | undefined, actual: string | undefined) {
  if (expected && expected !== actual) throw new MockProblem('REVISION_CONFLICT', 'Virtual resource revision changed.');
}
function remove<T>(items: T[], predicate: (item: T) => boolean) {
  for (let index = items.length - 1; index >= 0; index--) if (predicate(items[index])) items.splice(index, 1);
}

function candidates(cfg: Configuration) {
  return [
    ...ownedFor(cfg.id).flatMap((s) => [ref('source', s.id), ...(s.nodes ?? []).map((n) => ref('node', n.id))]),
    ...(cfg.groups ?? []).map((g) => ref('group', g.id)),
    ...sets.map((s) => ref('rule_set', s.id)),
  ];
}

function referenceLocations(cfg: Configuration) {
  const entries: { target: Ref; location: BrokenReferenceLocation; update: (replacement?: Ref) => void }[] = [];
  function add(target: Ref | null | undefined, kind: string, owner: { id: string; name: string },
    itemId: string, safeToRemove: boolean, update: (replacement?: Ref) => void) {
    if (target) entries.push({ target, location: { kind, ownerId: owner.id, ownerName: owner.name, itemId, safeToRemove }, update });
  }
  for (const g of cfg.groups ?? []) {
    for (const member of g.members ?? []) {
      add(member, 'group_member', g, '', (g.members?.length ?? 0) > 1 && !same(g.selected, member), (replacement) => {
        g.members = (g.members ?? []).flatMap((value) => same(value, member) ? (replacement ? [replacement] : []) : [value]);
      });
    }
    add(g.selected, 'group_fixed', g, '', false, (replacement) => { g.selected = replacement; });
  }
  for (const policy of routes.filter((item) => item.id === cfg.routingPolicyRef)) {
    for (const rule of [...policy.localRules ?? [], ...policy.subscriptionRules ?? []]) {
      add(rule.outbound, 'routing_outbound', policy, rule.id, false, (replacement) => {
        if (replacement) { rule.outbound = replacement; bump(policy); }
      });
    }
  }
  for (const policy of dns.filter((item) => item.id === cfg.dnsPolicyRef)) {
    const definition = policy.mode === 'follow' ? policy.subscriptionDns : policy.localDns;
    for (const resolver of definition.resolvers ?? []) {
      add(resolver.outbound, 'dns_outbound', policy, resolver.id, false, (replacement) => {
        if (replacement) { resolver.outbound = replacement; bump(policy); }
      });
    }
  }
  return entries;
}

function brokenReferences(cfg: Configuration) {
  const valid = new Set(candidates(cfg).map(refKey));
  const groups = new Map<string, { target: Ref; label: string; count: number; locations: BrokenReferenceLocation[] }>();
  for (const { target, location } of referenceLocations(cfg)) {
    const key = refKey(target);
    if (valid.has(key) || target.kind === 'builtin') continue;
    const group = groups.get(key) ?? { target, label: deletedNames.get(key) ?? target.id, count: 0, locations: [] };
    group.count++;
    group.locations.push(location);
    groups.set(key, group);
  }
  return { revision: cfg.revision, groups: [...groups.values()] };
}

function repair(cfg: Configuration, target: Ref, mode: string, replacement?: Ref | null,
  locations?: BrokenReferenceLocation[] | null) {
  const skipped: BrokenReferenceLocation[] = [];
  const matches = referenceLocations(cfg).filter((entry) => same(entry.target, target) && (!locations?.length
    || locations.some((loc) => loc.kind === entry.location.kind && loc.ownerId === entry.location.ownerId && loc.itemId === entry.location.itemId)));
  for (const { location, update } of matches) {
    if (mode === 'replace' && replacement) update(replacement);
    else if (mode === 'remove' && location.safeToRemove) update();
    else skipped.push(location);
  }
  return skipped;
}

function tree(id: string) {
  const cfg = config(id);
  const isProd = id === 'cfg-prod';
  const route = routes.find((item) => item.id === cfg.routingPolicyRef);
  const policy = dns.find((item) => item.id === cfg.dnsPolicyRef);
  const missing = new Set(brokenReferences(cfg).groups.map(({ target }) => refKey(target)));
  return {
    revision: cfg.revision, remote: isProd, hasOrigin: isProd, sources: ownedFor(id),
    routingPolicyRef: route?.id, routingMode: route?.mode, localRouting: route?.localRules ?? [],
    dnsPolicyRef: policy?.id, dnsMode: policy?.mode, localDns: policy?.localDns,
    managedGroups: isProd ? ['latency'] : [], managedRuleSets: [],
    suppressed: isProd ? suppressed : [],
    suppressedLabels: { [refKey(held)]: '可恢复的上游来源', [refKey(ghost)]: 'RetiredFeed' },
    restorable: isProd ? suppressed.filter((item) => same(item, held)) : [],
    members: (cfg.groups ?? []).flatMap((g) => (g.members ?? []).map((target, position) => ({
      id: `${g.id}-${position}`, groupId: g.id, target, position,
      invalidatedAt: missing.has(refKey(target)) ? timestamp : undefined,
    }))),
  };
}

function applyChange(request: ConfigurationChange) {
  const cfg = config(request.configId);
  const { resource, kind } = request;
  checkRevision(request.expectedRevision, cfg.revision);
  switch (kind) {
    case 'purge-suppressed':
      if (!request.confirmed || same(resource, held)) throw new MockProblem('INVALID_REFERENCE', 'Cannot purge this item.');
      remove(suppressed, (item) => same(item, resource));
      break;
    case 'restore-management':
      if (same(held, resource) && suppressed.some((item) => same(item, held))) {
        remove(suppressed, (item) => same(item, held));
        ownedFor(cfg.id).push({ ...upstream, id: held.id, name: '可恢复的上游来源', nodes: [] });
      }
      break;
    case 'take-over': {
      const source = ownedFor(cfg.id).find((item) => item.id === resource.id);
      if (source) source.managed = false;
      for (const source of ownedFor(cfg.id)) {
        const node = source.nodes?.find((n) => n.id === resource.id);
        if (node) node.managed = false;
      }
      break;
    }
    case 'delete-resource': {
      if (!request.confirmed) throw new MockProblem('INVALID_REFERENCE', 'Confirm virtual deletion first.');
      if (request.afterDeleteMode === 'replace' || request.afterDeleteMode === 'remove-safe') {
        repair(cfg, resource, request.afterDeleteMode === 'replace' ? 'replace' : 'remove', request.replacement);
      }
      if (resource.kind === 'group') remove(cfg.groups ?? [], (item) => item.id === resource.id);
      if (resource.kind === 'source') remove(ownedFor(cfg.id), (item) => item.id === resource.id);
      if (resource.kind === 'node') for (const item of ownedFor(cfg.id)) remove(item.nodes ?? [], (n) => n.id === resource.id);
      if (resource.kind === 'rule_set') remove(sets, (item) => item.id === resource.id);
      remove(cfg.scope ?? [], (item) => same(item, resource));
      break;
    }
    case 'set-members': {
      cfg.groups ??= [];
      const group = cfg.groups.find((item) => item.id === resource.id);
      const next = { id: group?.id ?? `group-${nextRevision()}`, name: request.groupName ?? group?.name ?? '',
        mode: request.groupMode ?? group?.mode ?? 'select', members: request.members ?? [], selected: request.fixed };
      if (group) Object.assign(group, next);
      else cfg.groups.push(next);
      break;
    }
    case 'set-scope':
      cfg.scope = request.scope ?? [];
      sort(ownedFor(cfg.id), cfg.scope.map((item) => item.id));
      break;
    case 'set-targets': cfg.targets = request.targets ?? []; break;
    case 'reorder-groups': sort(cfg.groups ?? [], request.groupIds ?? []); break;
    case 'set-routing-policy': cfg.routingPolicyRef = request.routingPolicyRef; break;
    case 'clear-routing-policy': delete cfg.routingPolicyRef; break;
    case 'set-dns-policy': cfg.dnsPolicyRef = request.dnsPolicyRef; break;
    case 'clear-dns-policy': delete cfg.dnsPolicyRef; break;
    default: throw new Error(`Unhandled configuration change: ${kind}`);
  }
  emit('definition.changed');
  return bump(cfg);
}

function repairReferences(request: RepairReferencesRequest) {
  const cfg = config(request.configId);
  checkRevision(request.expectedRevision, cfg.revision);
  if (request.mode === 'replace' && (!request.replacement || same(request.target, request.replacement)
    || !candidates(cfg).some((candidate) => same(candidate, request.replacement!)))) {
    throw new MockProblem('INVALID_REFERENCE', 'Choose a live replacement.');
  }
  const skipped = repair(cfg, request.target, request.mode, request.replacement, request.locations);
  const updated = bump(cfg);
  emit('definition.changed');
  return { revision: updated.revision, skipped };
}

function save<T extends { id: string; revision?: string }>(items: T[], definition: T, expected?: string) {
  const existing = items.find((item) => item.id === definition.id);
  if (existing) {
    checkRevision(expected, existing.revision);
    Object.assign(existing, definition);
    return bump(existing);
  }
  const created = bump({ ...definition, id: definition.id || `virtual-${nextRevision()}` });
  items.push(created);
  return created;
}

function routingChange(id: string, draft: RoutingChangeDraft, commit: boolean) {
  const cfg = required(configs.find((item) => item.id === id), id);
  const prior = required(routes.find((item) => item.id === cfg.routingPolicyRef), id);
  checkRevision(draft.configRevision, cfg.revision);
  checkRevision(draft.policyRevision, prior.revision);
  checkRevision(draft.sourceRevision, routingUpstream.revision);
  const policy = {
    ...prior,
    mode: draft.mode,
    localRules: draft.localRules,
    subscriptionRules: routingUpstream.rules,
    origin: { sourceConfigId: routingUpstream.configId, originId: routingUpstream.originId },
    explicitUpstream: true,
    upstreamRevision: routingUpstream.revision,
    upstreamOutbounds: draft.upstreamOutbounds ?? [],
  };
  return {
    configRevision: cfg.revision,
    policy: commit ? save(routes, policy, prior.revision) : policy,
    effectiveRules: draft.mode === 'overlay' ? [...(draft.localRules ?? []), ...routingUpstream.rules] : routingUpstream.rules,
  };
}

function confirmation(action: () => unknown) {
  const token = `virtual-confirmation-${nextRevision()}`;
  confirmations.set(token, action);
  return token;
}
function confirm({ token }: { token: string }) {
  const action = required(confirmations.get(token), token);
  confirmations.delete(token);
  return action();
}
const fileCancelled = () => ({ cancelled: true });
const catalogDraft = <T extends { id: string; revision?: string }>(items: T[]) =>
  ({ definition, expectedRevision }: { definition: T; expectedRevision?: string }) => save(items, definition, expectedRevision);
const catalogDelete = <T extends { id: string; revision?: string }>(items: T[]) =>
  ({ id, expectedRevision, confirmed }: { id: string; expectedRevision: string; confirmed: boolean }) => {
    if (!confirmed) throw new MockProblem('INVALID_REFERENCE', 'Confirm virtual deletion first.');
    checkRevision(expectedRevision, required(items.find((item) => item.id === id), id).revision);
    remove(items, (item) => item.id === id);
    return nextRevision();
  };
function usage(id: string) {
  return configs.filter((item) => item.routingPolicyRef === id || item.dnsPolicyRef === id)
    .map((item) => ({ configId: item.id, configName: item.name, bindingState: 'ok',
      targetSummary: (item.targets ?? []).map(({ format }) => format) }));
}
function impact(items: { id: string; revision?: string }[], { id, expectedRevision }: { id: string; expectedRevision: string }) {
  const item = required(items.find((entry) => entry.id === id), id);
  checkRevision(expectedRevision, item.revision);
  const referenced = usage(id);
  const routingPolicyIds = routes.filter(({ localRules, subscriptionRules }) => [...localRules ?? [], ...subscriptionRules ?? []]
    .some((rule) => rule.ruleSetIds?.includes(id))).map((entry) => entry.id);
  const dnsPolicyIds = dns.filter(({ localDns, subscriptionDns }) => [...localDns.matches ?? [], ...subscriptionDns.matches ?? []]
    .some((match) => match.ruleSetIds?.includes(id))).map((entry) => entry.id);
  return { revision: item.revision, token: `impact-${id}-${item.revision}`, expiresAt: new Date(Date.now() + 60000).toISOString(),
    usage: referenced, referencingIds: referenced.map(({ configId }) => configId),
    routingPolicyIds, dnsPolicyIds, configurationIds: referenced.map(({ configId }) => configId),
    targetIds: referenced.flatMap(({ configId }) => (config(configId).targets ?? []).map((target) => target.id)) };
}

function previewPack(raw: string) {
  let pack: RulePack;
  try { pack = JSON.parse(raw); } catch { throw new MockProblem('INVALID_INPUT', 'Invalid JSON rule pack.'); }
  if (!pack?.pack || !Array.isArray(pack.ruleSets)) throw new MockProblem('INVALID_INPUT', 'Invalid rule pack.');
  return { cancelled: false, pack };
}
function importPack(request: RulePackCommitRequest) {
  const pack = required(request.builtinPackId === examplePack.pack.id ? examplePack : request.pack ?? undefined, 'rule pack');
  const duplicates: string[] = [];
  const setIds: string[] = [];
  for (const entry of pack.ruleSets ?? []) {
    if (request.selectedSetKeys && !request.selectedSetKeys.includes(entry.key)) continue;
    const existing = sets.find(({ name }) => name === entry.name);
    if (existing) {
      duplicates.push(entry.name);
      if (request.duplicateMode === 'skip') continue;
    }
    const { name, category, atoms, remote, remoteVariants, geo } = entry;
    setIds.push(save(sets, { id: existing && request.duplicateMode === 'replace' ? existing.id : '',
      name, category, atoms, remote, remoteVariants, geo,
      sourceKind: geo ? 'geo' : remote || remoteVariants ? 'remote' : 'inline' }).id);
  }
  return { setIds, duplicateNames: duplicates };
}
function exportPack({ packMeta, ruleSetIds }: RulePackExportRequest) {
  const ruleSets = sets.filter(({ id }) => ruleSetIds?.includes(id)).map(({ id, name, category, atoms, remote, remoteVariants, geo }) => ({
    key: id, name, category, atoms, remote, remoteVariants, geo,
  }));
  return { cancelled: false, json: JSON.stringify({ schemaVersion: 1, pack: packMeta, ruleSets }, null, 2) };
}

function addSource(name: string, kind: string, url?: string) {
  const id = `source-${nextRevision()}`;
  const entryId = `entry-${id}`;
  const source = { ...standaloneSources[0], id, entryId, name, kind, manual: kind === 'manual', nodeCount: 0 };
  sources.push(bump(source));
  nodes.push({ id, name, managed: false, remote: kind === 'url', missing: false, nodes: [] });
  if (url) sourceURLs.set(entryId, url);
  return { sourceId: id, entryId, changeSeq: String(revision) };
}
function saveDefinition({ definitionId, sourceId = 'src-manual', name, uri, expectedRevision }: ManualDefinitionDraft) {
  const existing = defs.find((item) => item.id === definitionId);
  const source = [...nodes, ...[...owned.values()].flat()].find((item) => item.id === sourceId);
  required(source, sourceId);
  const protocol = uri ? uri.split('://')[0] : existing?.protocol;
  if (!protocol || (uri && !uri.includes('://'))) throw new MockProblem('INVALID_INPUT', 'Use a node URI in the virtual source.');
  const id = existing?.nodeId ?? `node-${nextRevision()}`;
  const definition = save(defs, { id: definitionId ?? `def-${id}`, nodeId: id, revision: '1',
    sourceId, name, protocol, manual: true, tls: protocol !== 'shadowsocks', udp: true,
    recordIndex: existing?.recordIndex ?? sourceNodes(sourceId).length }, expectedRevision);
  if (existing) {
    const previous = sourceNodes(sourceId).find((node) => node.id === id);
    if (previous) previous.name = name;
  } else {
    sourceNodes(sourceId).push({ id, definitionId: definition.id, name, managed: false, missing: false });
  }
  const summary = sources.find((item) => item.id === sourceId);
  if (summary) bump(Object.assign(summary, { nodeCount: sourceNodes(sourceId).length }));
  return definition;
}
function manualPage(sourceId = 'src-manual') {
  return { sourceId, revision: sources.find((item) => item.id === sourceId)?.revision ?? String(revision),
    items: defs.filter((item) => item.sourceId === sourceId) };
}
function importDefinitions(sourceId: string, text: string, replace = false) {
  const uris = text.split(/\r?\n/).map((item) => item.trim()).filter(Boolean);
  const issues = uris.flatMap((uri, index) => uri.includes('://') ? [] : [{ line: index + 1, code: 'INVALID_INPUT', message: 'Invalid virtual node URI.' }]);
  if (replace && issues.length === 0) {
    remove(defs, (item) => item.sourceId === sourceId);
    sourceNodes(sourceId).length = 0;
  }
  const added = replace && issues.length ? [] : uris.filter((uri) => uri.includes('://'))
    .map((uri, index) => saveDefinition({ sourceId, uri, name: uri.split('#')[1] || `虚拟节点 ${index + 1}` }));
  return { ...manualPage(sourceId), added, issues, nodeCount: sourceNodes(sourceId).length };
}
function importOwned(request: ConfigurationResourceImport, kind: 'source' | 'rules') {
  const cfg = config(request.configId);
  checkRevision(request.expectedRevision, cfg.revision);
  const id = `owned-${nextRevision()}`;
  if (kind === 'source') {
    if (!owned.has(cfg.id)) owned.set(cfg.id, []);
    ownedFor(cfg.id).push({ id, name: request.name, nodes: [], managed: false, remote: Boolean(request.url), missing: false });
    if (request.text) importDefinitions(id, request.text);
    (cfg.scope ??= []).push(ref('source', id));
  } else {
    const atoms = (request.text ?? '').split(/\r?\n/).filter(Boolean).map((value) => ({ kind: 'domain', value }));
    save(sets, { id, name: request.name, sourceKind: 'inline', atoms });
  }
  return { id, revision: bump(cfg).revision };
}

function refreshState(source: typeof sources[number]): RefreshState {
  return {
    state: source.refreshState, lastSuccess: source.lastSuccess, added: source.added, removed: source.removed,
    changed: source.changed, conflicts: source.conflicts, metadataChanged: source.metadataChanged,
  };
}

const handlers = {
  'ConfigService.List': () => configs,
  'ConfigService.GetConfigurationTree': ({ configId }: { configId: string }) => tree(configId),
  'ConfigService.GetBrokenReferences': ({ configId }: { configId: string }) => brokenReferences(config(configId)),
  'ConfigService.RepairReferences': repairReferences,
  'ConfigService.ApplyConfigurationChange': applyChange,
  'ConfigService.GetDeleteImpact': ({ configId, resource }: { configId: string; resource: Ref }) => {
    const cfg = config(configId);
    const dependents = referenceLocations(cfg).filter(({ target }) => same(target, resource)).map(({ location }) => (
      ref(location.kind.startsWith('group_') ? 'group' : 'configuration', location.ownerId)
    ));
    return { revision: cfg.revision, dependents, targetIds: (cfg.targets ?? []).map(({ id }) => id) };
  },
  'ConfigService.GetEffectiveScope': ({ id }: { id: string }) => {
    const cfg = config(id);
    return { Sources: ownedFor(id).map((item) => item.id), Nodes: ownedFor(id).flatMap((item) => (item.nodes ?? []).map((n) => n.id)),
      Groups: (cfg.groups ?? []).map((g) => g.id), Missing: brokenReferences(cfg).groups.map(({ target }) => target), Empty: [] };
  },
  'ConfigService.ListBindingCandidates': ({ id }: { id: string }) => candidates(config(id)),
  'ConfigService.PreviewBindingCandidates': ({ configId }: { configId: string }) => candidates(config(configId)),
  'ConfigService.Create': ({ definition }: { definition: Configuration }) => save(configs, definition),
  'ConfigService.PreviewImpact': ({ definition, expectedRevision }: ConfigDraft) => {
    const current = config(definition.id);
    checkRevision(expectedRevision, current.revision);
    const removedTargets = (current.targets ?? []).filter((item) => !definition.targets?.some((target) => target.id === item.id))
      .map(({ id }) => id);
    return { token: confirmation(() => save(configs, definition, expectedRevision)), removedTargets, missingBindings: [], dependents: [] };
  },
  'ConfigService.ConfirmImpact': confirm,
  'ConfigService.ImportConfiguration': ({ name, url }: { name: string; url?: string }) => {
    const imported = save(configs, emptyConfig('', name));
    const { id } = importOwned({ configId: imported.id, expectedRevision: imported.revision, name: '导入来源', url,
      text: url ? undefined : 'vless://virtual.example.test#示例节点' }, 'source');
    return { configuration: imported, sourceCount: 1, nodeCount: sourceNodes(id).length, issues: [] };
  },
  'ConfigService.ImportNodeLinks': (request: ConfigurationResourceImport) => importOwned(request, 'source'),
  'ConfigService.ImportRuleSet': (request: ConfigurationResourceImport) => importOwned(request, 'rules'),
  'ConfigService.Update': ({ definition, expectedRevision }: { definition: Configuration; expectedRevision: string }) =>
    save(configs, definition, expectedRevision),
  'ConfigService.Copy': ({ id, name }: { id: string; name: string }) => {
    const copy = save(configs, { ...structuredClone(config(id)), id: '', name });
    owned.set(copy.id, structuredClone(ownedFor(id)));
    return copy;
  },
  'ConfigService.DeleteConfiguration': ({ configId, expectedRevision }: { configId: string; expectedRevision: string }) => {
    checkRevision(expectedRevision, config(configId).revision);
    remove(configs, (item) => item.id === configId);
    owned.delete(configId);
    return nextRevision();
  },
  'ConfigService.GetArtifactStatus': () => ({ state: 'current', digest: 'virtual-artifact', lastSuccess: timestamp, diagnostics: [], desiredEpoch: '1', appliedEpoch: '1' }),
  'ConfigService.ListDiagnostics': () => [],
  'ConfigService.GetSubscriptionServerStatus': serverStatus,
  'ConfigService.RebindSubscriptionServer': serverStatus,
  'ConfigService.GetSubscriptionStatus': ({ id }: { id: string }) => ({
    ...serverStatus(), state: subscriptions.has(id) ? 'enabled' : 'disabled',
  }),
  'ConfigService.GetSubscriptionURL': ({ id }: { id: string }) =>
    `http://127.0.0.1:${prefs.subscriptionPort}/virtual/${id}/${credentialRevisions.get(id) ?? '1'}`,
  'ConfigService.GetSubscriptionLANURL': ({ id }: { id: string }) => {
    if (!externalAccess || !externalHost) throw new MockProblem('DELIVERY_UNAVAILABLE', 'External access is off.');
    return `http://${externalHost}:${prefs.subscriptionPort}/s/${id}-${credentialRevisions.get(id) ?? '1'}`;
  },
  'ConfigService.GetSubscriptionPath': ({ id }: { id: string }) =>
    `/s/${id}-${credentialRevisions.get(id) ?? '1'}`,
  'ConfigService.SetSubscriptionExternalAccess': (enabled: boolean) => {
    externalAccess = enabled;
    if (enabled && !externalHost) externalHost = mockInterfaces[0].address;
    emit('delivery.changed');
    return serverStatus();
  },
  'ConfigService.SetSubscriptionExternalHost': (host: string) => {
    externalHost = host;
    externalAccess = true;
    emit('delivery.changed');
    return serverStatus();
  },
  'ConfigService.ResetSubscriptionCredential': ({ id }: { id: string }) => {
    credentialRevisions.set(id, nextRevision());
    return true;
  },
  'ConfigService.SetSubscriptionEnabled': ({ id, enabled }: { id: string; enabled: boolean }) => {
    if (enabled) subscriptions.add(id);
    else subscriptions.delete(id);
    return true;
  },
  'ConfigService.PickConfigurationFile': () => ({ cancelled: true }),
  'ConfigService.ExportArtifact': () => ({ cancelled: true }),
  'ConfigService.RefreshConfiguration': ({ configId }: { configId: string }) => bump(config(configId)),
  'ConfigService.RefreshSource': ({ configId }: { configId: string }) => bump(config(configId)),

  'SourceService.List': () => ({ items: sources, snapshotSeq: String(revision) }),
  'SourceService.ListNodes': ({ sourceId }: { sourceId: string }) => resultNodes(sourceId),
  'SourceService.GetNode': ({ id }: { id: string }) => required(
    [...nodes, ...[...owned.values()].flat()].flatMap((source) => resultNodes(source.id)).find((item) => item.id === id), id),
  'SourceService.ListEntries': ({ sourceId }: { sourceId: string }) => sources.filter((item) => item.id === sourceId).map((s) => ({
    id: s.entryId, kind: s.kind, manual: s.manual, status: { revision: s.entryRevision, refresh: refreshState(s) },
  })),
  'SourceService.ListRawRecords': ({ entryId }: { entryId: string }) => ({
    items: defs.filter((item) => `entry-${item.sourceId}` === entryId).map((item) => ({
      index: item.recordIndex, nodeId: item.nodeId, definitionId: item.id, protocol: item.protocol, state: 'complete',
    })), snapshotSeq: String(revision),
  }),
  'SourceService.ListManualDefinitions': () => manualPage(),
  'SourceService.ListEditableDefinitions': ({ sourceId }: { sourceId: string }) => manualPage(sourceId),
  'SourceService.ReorderSources': ({ ids }: { ids: string[] }) => { sort(sources, ids); nextRevision(); return sources.map(({ id }) => id); },
  'SourceService.ReorderSourceNodes': ({ sourceId, nodeIds }: { sourceId: string; nodeIds: string[] }) => {
    sort(sourceNodes(sourceId), nodeIds);
    nextRevision();
    return resultNodes(sourceId);
  },
  'SourceService.ReorderManualDefinitions': ({ sourceId = 'src-manual', definitionIds }: { sourceId?: string; definitionIds: string[] }) => {
    sort(defs, definitionIds);
    sort(sourceNodes(sourceId), defs.filter((item) => item.sourceId === sourceId).map(({ nodeId }) => nodeId));
    const summary = sources.find((item) => item.id === sourceId);
    if (summary) bump(summary);
    return { ...manualPage(sourceId), added: [], issues: [], nodeCount: sourceNodes(sourceId).length };
  },
  'SourceService.UpdateManualDefinition': saveDefinition,
  'SourceService.BatchImportManualDefinitions': ({ sourceId = 'src-manual', text }: { sourceId?: string; text: string }) =>
    importDefinitions(sourceId, text),
  'SourceService.ReplaceManualDefinitions': ({ sourceId = 'src-manual', text }: { sourceId?: string; text: string }) =>
    importDefinitions(sourceId, text, true),
  'SourceService.PreviewImport': ({ name, kind, url, text }: ImportDraft) => {
    const token = confirmation(() => {
      const source = addSource(name, kind, url);
      if (text) importDefinitions(source.sourceId, text);
      else if (url) saveDefinition({ sourceId: source.sourceId, name: '订阅示例节点', uri: 'trojan://virtual.example.test' });
      return source;
    });
    return { token, format: kind, completeCount: text ? text.trim().split(/\r?\n/).length : 1, issueCount: 0, otherCount: 0 };
  },
  'SourceService.CommitImport': confirm,
  'SourceService.PreviewDelete': ({ id, expectedRevision }: SourceImpactRequest) => {
    const source = required(sources.find((item) => item.id === id), id);
    checkRevision(expectedRevision, source.revision);
    const token = confirmation(() => {
      checkRevision(expectedRevision, source.revision);
      remove(sources, (item) => item.id === id);
      remove(nodes, (item) => item.id === id);
      remove(defs, (item) => item.sourceId === id);
      return nextRevision();
    });
    return { token, nodeCount: source.nodeCount, entryCount: 1, groupIds: [], configurationIds: [] };
  },
  'SourceService.Delete': confirm,
  'SourceService.PreviewDeleteManualDefinition': ({ id, expectedRevision }: SourceImpactRequest) => {
    const definition = required(defs.find((item) => item.id === id), id);
    checkRevision(expectedRevision, definition.revision);
    const token = confirmation(() => {
      remove(defs, (item) => item.id === id);
      const remaining = sourceNodes(definition.sourceId);
      remove(remaining, (item) => item.id === definition.nodeId);
      const source = sources.find((item) => item.id === definition.sourceId);
      if (source) bump(Object.assign(source, { nodeCount: remaining.length }));
      return { sourceId: definition.sourceId, entryId: source?.entryId ?? '', changeSeq: String(revision) };
    });
    return { token, missingNodes: 1, dependents: [] };
  },
  'SourceService.DeleteManualDefinition': confirm,
  'SourceService.UpdateEntry': ({ entryId, url, expectedRevision }: { entryId: string; url: string; expectedRevision: string }) => {
    const source = required(sources.find((item) => item.entryId === entryId), entryId);
    checkRevision(expectedRevision, source.entryRevision);
    sourceURLs.set(entryId, url);
    source.entryRevision = nextRevision();
    return { refresh: refreshState(source), revision: source.entryRevision };
  },
  'SourceService.Update': ({ id, name, expectedRevision }: { id: string; name: string; expectedRevision: string }) => {
    const source = required(sources.find((item) => item.id === id), id);
    checkRevision(expectedRevision, source.revision);
    source.name = name;
    source.entryRevision = bump(source).revision;
    return source;
  },
  'SourceService.PickImportFile': () => ({ cancelled: true }),
  'SourceService.RefreshSource': ({ sourceId }: { sourceId: string }) => {
    const source = required(sources.find((item) => item.id === sourceId), sourceId);
    if (source.kind === 'url' && !sourceURLs.has(source.entryId)) throw new MockProblem('INVALID_INPUT', 'Virtual URL source has no address.');
    source.lastSuccess = new Date().toISOString();
    emit('source.refresh.changed');
    return { entries: [{ entryId: source.entryId, changeSeq: nextRevision(), result: refreshState(source) }] };
  },

  'PolicyService.ListRuleSets': () => sets,
  'PolicyService.ListRoutingPolicies': () => routes,
  'PolicyService.ListRoutingUpstreams': () => [routingUpstream],
  'PolicyService.PreviewRoutingChange': (id: string, draft: RoutingChangeDraft) => routingChange(id, draft, false),
  'PolicyService.SaveRoutingChange': (id: string, draft: RoutingChangeDraft) => routingChange(id, draft, true),
  'PolicyService.ListDnsPolicies': () => dns,
  'PolicyService.GetRuleSet': (id: string) => required(sets.find((item) => item.id === id), id),
  'PolicyService.GetRoutingPolicy': (id: string) => required(routes.find((item) => item.id === id), id),
  'PolicyService.GetDnsPolicy': (id: string) => required(dns.find((item) => item.id === id), id),
  'PolicyService.GetPolicyUsage': ({ id }: { id: string }) => usage(id),
  'PolicyService.CreateRuleSet': catalogDraft<RuleSet>(sets),
  'PolicyService.UpdateRuleSet': catalogDraft<RuleSet>(sets),
  'PolicyService.CreateRoutingPolicy': catalogDraft<RoutingPolicy>(routes),
  'PolicyService.UpdateRoutingPolicy': catalogDraft<RoutingPolicy>(routes),
  'PolicyService.CreateDnsPolicy': catalogDraft<DnsPolicy>(dns),
  'PolicyService.UpdateDnsPolicy': catalogDraft<DnsPolicy>(dns),
  'PolicyService.CopyRuleSet': ({ id, name }: { id: string; name: string }) =>
    save(sets, { ...required(sets.find((item) => item.id === id), id), id: '', name }),
  'PolicyService.GetRuleSetDeleteImpact': (request: { id: string; expectedRevision: string }) => impact(sets, request),
  'PolicyService.GetRoutingPolicyDeleteImpact': (request: { id: string; expectedRevision: string }) => impact(routes, request),
  'PolicyService.GetDnsPolicyDeleteImpact': (request: { id: string; expectedRevision: string }) => impact(dns, request),
  'PolicyService.DeleteRuleSet': catalogDelete(sets),
  'PolicyService.DeleteRoutingPolicy': catalogDelete(routes),
  'PolicyService.DeleteDnsPolicy': catalogDelete(dns),
  'PolicyService.ReorderRuleSets': ({ ids }: { ids: string[] }) => { nextRevision(); return sort(sets, ids); },
  'PolicyService.SetRuleSetCategory': ({ ruleSetIds, category }: { ruleSetIds: string[]; category: string }) => {
    const selected = sets.filter((item) => ruleSetIds.includes(item.id));
    for (const set of selected) bump(Object.assign(set, { category }));
    return selected.length;
  },
  'PolicyService.ListBuiltinPacks': () => [examplePack],
  'PolicyService.ListBuiltinDnsPacks': () => [{
    schemaVersion: 1,
    pack: { id: 'builtin-dns-cn', name: '常用 DNS 预置（中国大陆）', description: '纯 IP 加密与直连预置', region: 'CN' },
    presets: [
      { key: 'alidns-doh', name: '阿里 DoH', category: '国内直连', protocol: 'https', address: '223.5.5.5/dns-query', outboundHint: 'direct' },
      { key: 'cloudflare-doh', name: 'Cloudflare DoH', category: '海外加密', protocol: 'https', address: '1.1.1.1/dns-query', outboundHint: 'proxy' },
    ],
  }],
  'ConfigService.ListBuiltinPacks': () => [examplePack],
  'PolicyService.PickImportPackFile': fileCancelled,
  'PolicyService.PreviewImportPackFile': fileCancelled,
  'PolicyService.PreviewImportPackJSON': previewPack,
  'PolicyService.ImportRulePack': importPack,
  'PolicyService.ExportRulePack': exportPack,

  'TasksService.List': ({ state }: { state?: string }) => tasks.filter((item) => !state || item.state === state),
  'TasksService.ListDetectionResults': ({ scope, subjectId }: { scope: string; subjectId?: string }) => probes.filter((item) => (
    scope === 'all' || (scope === 'definition' && item.definitionId === subjectId) ||
    defs.some((definition) => definition.id === item.definitionId && definition.sourceId === subjectId)
  )),
  'TasksService.GetDetectionSummary': () => ({ allPass: 6, partialPass: 4, allFail: 0, notTested: 0, indeterminate: 0 }),
  'TasksService.StartDetection': ({ scope, subjectId }: { scope: string; subjectId?: string }) => {
    const task = { ...tasks[0], id: `task-${nextRevision()}`, scope, subjectId: subjectId ?? '', state: 'running', progress: 0 };
    tasks.push(task);
    emit('task.changed');
    return task;
  },
  'TasksService.Cancel': ({ id }: { id: string }) => {
    const task = required(tasks.find((item) => item.id === id), id);
    task.state = 'cancelled';
    emit('task.changed');
    return task;
  },

  'WorkspaceService.GetSettings': () => prefs,
  'WorkspaceService.UpdateSettings': ({ expectedRevision, ...update }: SettingsUpdate) => {
    checkRevision(expectedRevision, prefs.revision);
    for (const [key, value] of Object.entries(update)) if (value != null) Object.assign(prefs, { [key]: value });
    prefs.effectiveLanguage = prefs.language === 'en-US' ? 'en-US' : 'zh-CN';
    return bump(prefs);
  },
  'WorkspaceService.ListLogs': ({ category, level }: { category?: string; level?: string }) => logs.filter((item) => (
    (!category || category === 'all' || item.category === category) && (!level || level === 'all' || item.level === level)
  )),
  'WorkspaceService.ClearLogs': () => { logs.length = 0; emit('activity.logged'); return true; },
  'WorkspaceService.ListKernelAdapters': () => [kernel],
  'WorkspaceService.GetLicenseSummary': () => 'Virtual workspace · third-party licenses are available in the desktop client.',
  'WorkspaceService.GetDesktopIntegration': () => ({ ...desktopIntegration }),
  'WorkspaceService.SetAutoStart': (enabled: boolean) => {
    desktopIntegration.autoStart = Boolean(enabled);
    return { ...desktopIntegration };
  },
  'WorkspaceService.CleanupSystemTraces': () => {
    desktopIntegration.autoStart = false;
    return { ...desktopIntegration };
  },
  'WorkspaceService.OpenDataDir': () => true,
  'WorkspaceService.Backup': () => ({ cancelled: true }),
  'WorkspaceService.RestorePreview': () => ({ cancelled: true }),
  'WorkspaceService.PickLocalKernel': () => ({ cancelled: true }),
  'WorkspaceService.InstallOfficialKernel': () => Object.assign(kernel, { installed: true, installedVersion: kernel.officialVersion }),
  'WorkspaceService.TrustLocalKernel': () => Object.assign(kernel, { installed: true, trustedLocal: true }),
  'WorkspaceService.UninstallKernel': () => {
    prefs.activeKernelAdapter = '';
    return Object.assign(kernel, { installed: false, active: false, installedVersion: undefined });
  },
  'WorkspaceService.SetActiveKernel': (id: string) => {
    kernel.active = id === kernel.id;
    prefs.activeKernelAdapter = id;
    return bump(prefs);
  },
  'WorkspaceService.CancelKernelInstall': () => true,
  'WorkspaceService.RestoreConfirm': () => ({ state: 'ready', changeSeq: nextRevision() }),
  'WorkspaceService.RequestQuit': () => true,
};

type Handler = (...args: never[]) => unknown;
const rpc: Record<string, Handler> = Object.assign(Object.create(null), handlers);

export const Call = {
  ByName(name: string, ...args: never[]) {
    return Promise.resolve().then(() => {
      try {
        const key = name.replace(/^relayloom\/internal\/desktop\./, '');
        if (key === 'WorkspaceService.CloseToTray') return true;
        const method = rpc[key];
        if (!method) throw new Error(`Unhandled RPC: ${name}`);
        return { ok: true, data: structuredClone(method(...args)) };
      } catch (error) {
        if (error instanceof MockProblem) return {
          ok: false, error: { code: error.code, message: error.message, fieldIssues: [], diagnosticIds: [], retryable: false },
        };
        console.error(marker, error);
        throw error;
      }
    });
  },
};
