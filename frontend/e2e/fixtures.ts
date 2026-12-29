import type { ConfigurationTreeSource, DefinitionSummary, SourceSummary, WorkspaceSettings } from '../src/bindings/relayloom/internal/desktop/models';
import type { Configuration, DNSDefinition, DnsPolicy, Group, Ref, RoutingPolicy, RuleSet } from '../src/bindings/relayloom/internal/domain/resources/models';

export const timestamp = '2026-12-01T08:15:00Z';
export const ref = (kind: string, id: string): Ref => ({ kind, id });
export const refKey = ({ kind, id }: Ref) => `${kind}/${id}`;
const node = (id: string) => ref('node', id);
const group = (id: string) => ref('group', id);
const missing = node('retired-node');
const makeGroup = (id: string, name: string, mode: string, members: Ref[], selected?: Ref): Group => ({
  id, name, mode, members, selected,
});

const ownedSource = (id: string, name: string, managed: boolean, nodes: [string, string][]): ConfigurationTreeSource => ({
  id, name, managed, remote: managed, missing: false,
  nodes: nodes.map(([id, name]) => ({ id, name, managed, missing: false, definitionId: `def-${id}` })),
});

export const upstream = ownedSource('src-upstream', '亚太订阅', true, [
  ['hk', '香港 VLESS'], ['jp', '东京 VMess'], ['sg', '新加坡 Trojan'],
]);
export const local = ownedSource('src-local', '手动补充', false, [
  ['eu', '法兰克福 Shadowsocks'], ['us', '洛杉矶 Hysteria2'],
]);
export const repairSource = ownedSource('src-repair', '备用节点来源', false, [
  ['backup', '备用节点'], ['reserve', '应急节点'],
]);
export const standaloneNodes = [
  ownedSource('src-public', '独立 URL 来源', true, [['tw', '台北 VLESS'], ['se', '斯德哥尔摩 Trojan']]),
  ownedSource('src-manual', '独立手动来源', false, [['au', '悉尼 Shadowsocks']]),
];

const protocols = ['vless', 'vmess', 'trojan', 'shadowsocks', 'hysteria2'];
const definition = (source: ConfigurationTreeSource, index: number, protocol: string): DefinitionSummary => {
  const n = source.nodes![index];
  return {
    id: n.definitionId, nodeId: n.id, sourceId: source.id, name: n.name,
    protocol, transport: protocol === 'vless' ? 'ws' : 'tcp', tls: protocol !== 'shadowsocks',
    udp: true, manual: !source.managed, revision: '1', recordIndex: index,
  };
};
export const definitions = [upstream, local, repairSource, ...standaloneNodes].flatMap((source) => (
  source.nodes!.map((_, i) => definition(source, i, protocols[(i + (source === local ? 3 : 0)) % protocols.length]))
));

export const standaloneSources: SourceSummary[] = standaloneNodes.map((source) => ({
  id: source.id, name: source.name, entryId: `entry-${source.id}`, revision: '1', entryRevision: '1',
  kind: source.remote ? 'url' : 'manual', manual: !source.remote, importedAt: timestamp,
  lastSuccess: timestamp, refreshState: 'updated', nodeCount: source.nodes!.length,
  added: source.nodes!.length, removed: 0, changed: 0, conflicts: 0, metadataChanged: false, issueCount: 0,
}));

export const emptyConfig = (id: string, name: string): Configuration => ({
  id, name, revision: '1', scope: [], groups: [], connectionPreferences: [], targets: [],
});
export const configurations: Configuration[] = [
  {
    ...emptyConfig('cfg-prod', '生产全量配置'),
    scope: [ref('source', upstream.id), ref('source', local.id)],
    groups: [
      makeGroup('selector', '主选择组', 'select', [group('latency'), group('asia'), group('europe')]),
      makeGroup('latency', '自动测速', 'urltest', [node('hk'), node('jp'), node('sg')]),
      makeGroup('asia', '亚太地区', 'select', [node('hk'), node('sg')]),
      makeGroup('europe', '欧美地区', 'select', [node('eu'), node('us')]),
    ],
    routingPolicyRef: 'route-prod', dnsPolicyRef: 'dns-prod',
    targets: [
      { id: 'target-mihomo', format: 'mihomo' },
      { id: 'target-singbox', format: 'singbox' },
      { id: 'target-uri', format: 'uri_base64' },
    ],
  },
  {
    ...emptyConfig('cfg-broken', '失效引用测试配置'),
    scope: [ref('source', repairSource.id)],
    groups: [
      makeGroup('broken-selector', '含失效成员的代理组', 'select', [missing, node('reserve')]),
      makeGroup('broken-fixed', '固定失效节点组', 'fixed', [missing, node('backup')], missing),
      makeGroup('inline-selector', '行内修复代理组', 'select', [node('inline-stale'), node('reserve')]),
    ],
    routingPolicyRef: 'route-broken', dnsPolicyRef: 'dns-broken',
  },
  emptyConfig('cfg-empty', '空白草稿配置'),
];

export const rulesets: RuleSet[] = [
  ['rules-media', '流媒体服务', '应用规则', 'video.example.test'],
  ['rules-work', '办公服务', '应用规则', 'work.example.test'],
  ['rules-private', '内网域名', '网络环境', 'internal.example.test'],
].map(([id, name, category, value]) => ({
  id, name, category, revision: '1', sourceKind: 'inline', atoms: [{ kind: 'suffix', value }],
}));
rulesets.push(
  { id: 'rules-game-downloads', builtinKey: 'category-game-platforms-download', name: '游戏下载 CDN', category: '游戏',
    sourceKind: 'geo', geo: { kind: 'geosite', code: 'category-game-platforms-download' } },
  { id: 'rules-game-platforms', builtinKey: 'category-games', name: '游戏平台', category: '游戏',
    sourceKind: 'geo', geo: { kind: 'geosite', code: 'category-games' } },
);

const finalRule = { id: 'route-final', name: '兜底出口', ruleSetIds: [], outbound: ref('builtin', 'DIRECT'), isFinal: true };
export const routingPolicies: RoutingPolicy[] = [
  { id: 'route-prod', configId: 'cfg-prod', name: '生产分流', revision: '1', mode: 'overlay',
    localRules: [{ id: 'route-media', name: '媒体流量', ruleSetIds: ['rules-media'], outbound: group('selector'), isFinal: false }],
    subscriptionRules: [{ id: 'route-work', name: '办公流量', ruleSetIds: ['rules-work'], outbound: group('asia'), isFinal: false }, finalRule],
    updatedAt: timestamp },
  { id: 'route-broken', configId: 'cfg-broken', name: '失效分流', revision: '1', mode: 'replace',
    localRules: [{ id: 'route-retired', name: '旧线路分流', ruleSetIds: ['rules-private'], outbound: missing, isFinal: false }, finalRule],
    subscriptionRules: [], updatedAt: timestamp },
];

const dns = (outbound?: Ref): DNSDefinition => ({
  enabled: true, defaultResolverId: 'resolver', matches: [],
  resolvers: [{ id: 'resolver', name: '安全 DNS', protocol: 'https', address: 'https://dns.example.test/query', outbound }],
});
export const dnsPolicies: DnsPolicy[] = [
  { id: 'dns-prod', configId: 'cfg-prod', name: '生产 DNS', revision: '1', mode: 'local',
    localDns: dns(group('selector')), subscriptionDns: dns(), updatedAt: timestamp },
  { id: 'dns-broken', configId: 'cfg-broken', name: '失效 DNS', revision: '1', mode: 'local',
    localDns: dns(missing), subscriptionDns: dns(), updatedAt: timestamp },
  { id: 'dns-follow', configId: 'cfg-empty', name: '跟随订阅 DNS', revision: '1', mode: 'follow',
    localDns: dns(), subscriptionDns: dns(), updatedAt: timestamp },
];

export const settings: WorkspaceSettings = {
  revision: '1', language: 'zh-CN', effectiveLanguage: 'zh-CN', refreshMinutes: 60, subscriptionPort: 17891,
  closeBehavior: 'tray', activeKernelAdapter: 'sing-box', activeDetectionTargetId: 'default',
  detectionUrl: 'https://probe.example.test/generate_204',
  detectionTargets: [{ id: 'default', name: '默认延迟地址', url: 'https://probe.example.test/generate_204' }],
  geo: {
    mihomoGeoAutoUpdate: false, mihomoGeoUpdateInterval: 24, mihomoGeoIpUrl: '', mihomoGeoSiteUrl: '',
    mihomoMmdbUrl: '', mihomoAsnUrl: '', singboxGeoIpTemplate: '', singboxGeoSiteTemplate: '',
  },
};
