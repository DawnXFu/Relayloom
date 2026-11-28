export type NavSection =
  | 'configs'
  | 'sources'
  | 'groups'
  | 'rules'
  | 'routes'
  | 'dns'
  | 'settings';

export type ConfigTab = 'overview' | 'scope' | 'binding' | 'dnsbind' | 'targets';
export type SourceTab = 'entries' | 'nodes' | 'refresh' | 'raw';
export type RuleTab = 'nodes' | 'sets';

export type DetectStatus = 'passed' | 'failed' | 'unconfirmed' | 'untested';
export type RefreshStatus = 'updated' | 'no_change' | 'failed' | 'static';
export type TargetFormat = 'mihomo' | 'singbox' | 'uri';

export interface ConnectionDef {
  id: string;
  protocol: string;
  endpointMasked: string;
  tcpStatus: DetectStatus;
  tcpLatencyMs?: number;
  udpStatus: DetectStatus;
  exitIp?: string;
  geoRef?: string;
  detectTime?: string;
  errorReason?: string;
}

export interface LogicalNode {
  id: string;
  sourceId: string;
  name: string;
  connectionDefs: ConnectionDef[];
  lastDetectTime?: string;
}

export interface RawRecord {
  id: string;
  label: string;
  kind: 'node' | 'non_node';
  parseStatus: 'full' | 'partial' | 'ignored';
  reason?: string;
  maskedPreview: string;
}

export interface SourceEntry {
  id: string;
  label: string;
  inputType: 'url' | 'file' | 'uri_base64';
  addressMasked: string;
  refreshStatus: RefreshStatus;
  lastRefreshTime?: string;
  lastSuccessTime?: string;
  errorReason?: string;
  nodeCount: number;
  rawRecords: RawRecord[];
}

export interface RefreshChange {
  id: string;
  kind: 'added' | 'removed' | 'modified' | 'meta';
  targetName: string;
  impact: string;
}

export interface ProxySource {
  id: string;
  name: string;
  kind: 'subscription' | 'manual';
  entries: SourceEntry[];
  logicalNodes: LogicalNode[];
  refreshChanges: RefreshChange[];
}

export interface GroupMember {
  id: string;
  kind: 'dynamic_source' | 'fixed_node' | 'subgroup' | 'builtin';
  refId: string;
  labelFallback?: string;
  missing?: boolean;
}

export interface ProxyGroup {
  id: string;
  name: string;
  ownership: 'public' | 'private';
  ownerConfigId?: string;
  mode: 'urltest' | 'select' | 'fallback' | 'fixed';
  members: GroupMember[];
}

export interface RuleNode {
  id: string;
  name: string;
  originType: 'remote' | 'manual' | 'file' | 'preset';
  remoteUrl?: string;
  matchType: string;
  contentSummary: string;
  compatNote?: string;
}

export interface RuleSetItem {
  id: string;
  kind: 'rule_node' | 'rule_set';
  refId: string;
  labelFallback?: string;
  missing?: boolean;
}

export interface RuleSet {
  id: string;
  name: string;
  ownership: 'public' | 'private';
  ownerPolicyId?: string;
  items: RuleSetItem[];
}

export interface RouteCategory {
  id: string;
  name: string;
  ruleRefs: { kind: 'rule_node' | 'rule_set'; refId: string; labelFallback?: string }[];
  isFallback?: boolean;
}

export interface RoutingPolicy {
  id: string;
  name: string;
  categories: RouteCategory[];
}

export interface DnsResolver {
  id: string;
  name: string;
  protocol: 'system' | 'doh' | 'dot' | 'udp';
  address: string;
  logicalOutboundNeedId: string;
  logicalOutboundNeedLabel: string;
}

export interface DnsRule {
  id: string;
  matchLabel: string;
  resolverId: string;
  isDefault?: boolean;
}

export interface DnsPolicy {
  id: string;
  name: string;
  resolvers: DnsResolver[];
  rules: DnsRule[];
}

export interface OutboundBinding {
  kind: 'group' | 'node' | 'builtin';
  refId: string;
  labelFallback?: string;
  missing?: boolean;
}

export interface ScopeItem {
  id: string;
  kind: 'dynamic_source' | 'fixed_node' | 'public_group';
  refId: string;
  labelFallback?: string;
  missing?: boolean;
}

export interface TargetArtifact {
  id: string;
  format: TargetFormat;
  name: string;
  extLabel: string;
  lastAttemptStatus: 'success' | 'failed' | 'generating';
  lastAttemptTime: string;
  lastError?: string;
  hasValidArtifact: boolean;
  isStale: boolean;
  lastValidTime?: string;
  accessEnabled: boolean;
  tokenVersion: number;
  urlTokenMasked: string;
}

export interface ConfigItem {
  id: string;
  name: string;
  description: string;
  scope: ScopeItem[];
  privateGroups: ProxyGroup[];
  routingPolicyId?: string;
  routeBindings: Record<string, OutboundBinding | null>;
  dnsPolicyId?: string;
  dnsBindings: Record<string, OutboundBinding | null>;
  targets: TargetArtifact[];
}

export interface AppSettings {
  closeAction: 'ask' | 'tray' | 'exit';
  autoDetectOnImport: boolean;
  maskSensitive: boolean;
}

export interface MockDatabase {
  presetName: string;
  sources: ProxySource[];
  publicGroups: ProxyGroup[];
  ruleNodes: RuleNode[];
  publicRuleSets: RuleSet[];
  privateRuleSets: RuleSet[];
  routingPolicies: RoutingPolicy[];
  dnsPolicies: DnsPolicy[];
  configs: ConfigItem[];
  settings: AppSettings;
}

export type PresetKey = 'default' | 'first_fail' | 'empty' | 'long_text';
