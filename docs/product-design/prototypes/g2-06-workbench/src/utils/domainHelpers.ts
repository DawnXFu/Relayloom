import type {
  ConfigItem,
  DetectStatus,
  LogicalNode,
  MockDatabase,
  OutboundBinding,
  ProxyGroup,
  ProxySource,
  RoutingPolicy,
  RuleSet,
  TargetArtifact,
} from '../types/domain';

export function getAllNodes(db: MockDatabase): LogicalNode[] {
  return db.sources.flatMap((s) => s.logicalNodes);
}

export function findNodeById(db: MockDatabase, nodeId: string): LogicalNode | undefined {
  for (const s of db.sources) {
    const found = s.logicalNodes.find((n) => n.id === nodeId);
    if (found) return found;
  }
  return undefined;
}

export function findSourceById(db: MockDatabase, sourceId: string): ProxySource | undefined {
  return db.sources.find((s) => s.id === sourceId);
}

export function findGroupById(
  db: MockDatabase,
  groupId: string,
  config?: ConfigItem
): ProxyGroup | undefined {
  const pub = db.publicGroups.find((g) => g.id === groupId);
  if (pub) return pub;
  if (config) {
    return config.privateGroups.find((g) => g.id === groupId);
  }
  for (const cfg of db.configs) {
    const priv = cfg.privateGroups.find((g) => g.id === groupId);
    if (priv) return priv;
  }
  return undefined;
}

export function getNodeDetectSummary(node: LogicalNode): {
  tcp: { status: DetectStatus; label: string };
  udp: { status: DetectStatus; label: string };
  overall: 'all_pass' | 'partial' | 'all_fail' | 'untested' | 'unconfirmed';
} {
  const defs = node.connectionDefs;
  if (defs.length === 0) {
    return {
      tcp: { status: 'untested', label: '未检测' },
      udp: { status: 'untested', label: '未检测' },
      overall: 'untested',
    };
  }

  const summarizeChannel = (statuses: DetectStatus[], latencies?: (number | undefined)[]) => {
    const passed = statuses.filter((s) => s === 'passed').length;
    const failed = statuses.filter((s) => s === 'failed').length;
    const unconfirmed = statuses.filter((s) => s === 'unconfirmed').length;
    const untested = statuses.filter((s) => s === 'untested').length;

    if (passed === statuses.length) {
      const validLat = (latencies || []).filter((l): l is number => typeof l === 'number');
      const minLat = validLat.length ? Math.min(...validLat) : undefined;
      return {
        status: 'passed' as DetectStatus,
        label: minLat !== undefined ? `通过 · ${minLat} ms` : '通过',
      };
    }
    if (passed > 0) {
      return { status: 'unconfirmed' as DetectStatus, label: `部分通过 (${passed}/${statuses.length})` };
    }
    if (unconfirmed > 0 && failed === 0) {
      return { status: 'unconfirmed' as DetectStatus, label: '无法确认' };
    }
    if (failed > 0) {
      return { status: 'failed' as DetectStatus, label: '失败' };
    }
    if (untested === statuses.length) {
      return { status: 'untested' as DetectStatus, label: '未检测' };
    }
    return { status: 'unconfirmed' as DetectStatus, label: '待确认' };
  };

  const tcp = summarizeChannel(
    defs.map((d) => d.tcpStatus),
    defs.map((d) => d.tcpLatencyMs)
  );
  const udp = summarizeChannel(defs.map((d) => d.udpStatus));

  let overall: 'all_pass' | 'partial' | 'all_fail' | 'untested' | 'unconfirmed' = 'untested';
  if (tcp.status === 'passed' && udp.status === 'passed') overall = 'all_pass';
  else if (tcp.status === 'untested' && udp.status === 'untested') overall = 'untested';
  else if (tcp.status === 'failed' && udp.status === 'failed') overall = 'all_fail';
  else if (tcp.status === 'passed' || udp.status === 'passed') overall = 'partial';
  else overall = 'unconfirmed';

  return { tcp, udp, overall };
}

export function getSourceDetectCounts(source: ProxySource) {
  let allPass = 0;
  let partial = 0;
  let allFail = 0;
  let untested = 0;
  let unconfirmed = 0;

  for (const n of source.logicalNodes) {
    const s = getNodeDetectSummary(n).overall;
    if (s === 'all_pass') allPass++;
    else if (s === 'partial') partial++;
    else if (s === 'all_fail') allFail++;
    else if (s === 'untested') untested++;
    else unconfirmed++;
  }
  return { allPass, partial, allFail, untested, unconfirmed };
}

export function countConfigNodes(db: MockDatabase, config: ConfigItem): number {
  const nodeIds = new Set<string>();
  for (const item of config.scope) {
    if (item.missing) continue;
    if (item.kind === 'dynamic_source') {
      const src = findSourceById(db, item.refId);
      src?.logicalNodes.forEach((n) => nodeIds.add(n.id));
    } else if (item.kind === 'fixed_node') {
      if (findNodeById(db, item.refId)) nodeIds.add(item.refId);
    } else if (item.kind === 'public_group') {
      const grp = findGroupById(db, item.refId, config);
      grp?.members.forEach((m) => {
        if (m.kind === 'dynamic_source') {
          findSourceById(db, m.refId)?.logicalNodes.forEach((n) => nodeIds.add(n.id));
        } else if (m.kind === 'fixed_node') {
          if (findNodeById(db, m.refId)) nodeIds.add(m.refId);
        }
      });
    }
  }
  return nodeIds.size;
}

export function isScopeItemValid(db: MockDatabase, item: { kind: string; refId: string; missing?: boolean }): boolean {
  if (item.missing) return false;
  if (item.kind === 'dynamic_source') return Boolean(findSourceById(db, item.refId));
  if (item.kind === 'fixed_node') return Boolean(findNodeById(db, item.refId));
  if (item.kind === 'public_group') {
    const grp = db.publicGroups.find((g) => g.id === item.refId);
    return Boolean(grp && grp.members.length > 0);
  }
  return false;
}

export function getBindingLabel(
  db: MockDatabase,
  config: ConfigItem,
  binding: OutboundBinding | null | undefined
): { label: string; isMissing: boolean; isUnbound: boolean } {
  if (!binding) return { label: '未绑定', isMissing: false, isUnbound: true };
  if (binding.missing) {
    return { label: `${binding.labelFallback || binding.refId}（引用缺失）`, isMissing: true, isUnbound: false };
  }
  if (binding.kind === 'builtin') {
    return { label: binding.refId, isMissing: false, isUnbound: false };
  }
  if (binding.kind === 'group') {
    const g = findGroupById(db, binding.refId, config);
    if (!g) return { label: `${binding.labelFallback || binding.refId}（引用缺失）`, isMissing: true, isUnbound: false };
    return { label: g.name, isMissing: false, isUnbound: false };
  }
  const n = findNodeById(db, binding.refId);
  if (!n) return { label: `${binding.labelFallback || binding.refId}（引用缺失）`, isMissing: true, isUnbound: false };
  return { label: n.name, isMissing: false, isUnbound: false };
}

export function getConfigCompleteness(
  db: MockDatabase,
  config: ConfigItem
): {
  isComplete: boolean;
  issues: string[];
  routeBoundCount: number;
  routeTotalCount: number;
  dnsBoundCount: number;
  dnsTotalCount: number;
} {
  const issues: string[] = [];
  if (config.scope.length === 0) {
    issues.push('未配置代理资源范围');
  }
  if (config.scope.some((s) => !isScopeItemValid(db, s))) {
    issues.push('资源范围存在缺失或空组引用');
  }

  const rp: RoutingPolicy | undefined = db.routingPolicies.find((p) => p.id === config.routingPolicyId);
  let routeBoundCount = 0;
  let routeTotalCount = 0;
  if (rp) {
    routeTotalCount = rp.categories.length;
    for (const cat of rp.categories) {
      const b = config.routeBindings[cat.id];
      const info = getBindingLabel(db, config, b);
      if (!info.isUnbound && !info.isMissing) {
        routeBoundCount++;
      } else if (info.isMissing) {
        issues.push(`分流分类「${cat.name}」出口引用缺失`);
      } else {
        issues.push(`分流分类「${cat.name}」未绑定出口`);
      }
    }
  }

  const dp = db.dnsPolicies.find((p) => p.id === config.dnsPolicyId);
  let dnsBoundCount = 0;
  let dnsTotalCount = 0;
  if (dp) {
    const needMap = new Map<string, string>();
    dp.resolvers.forEach((r) => needMap.set(r.logicalOutboundNeedId, r.logicalOutboundNeedLabel));
    dnsTotalCount = needMap.size;
    for (const [needId, needLabel] of needMap.entries()) {
      const b = config.dnsBindings[needId];
      const info = getBindingLabel(db, config, b);
      if (!info.isUnbound && !info.isMissing) {
        dnsBoundCount++;
      } else if (info.isMissing) {
        issues.push(`DNS 逻辑出口「${needLabel}」引用缺失`);
      } else {
        issues.push(`DNS 逻辑出口「${needLabel}」未绑定`);
      }
    }
  }

  return {
    isComplete: issues.length === 0,
    issues,
    routeBoundCount,
    routeTotalCount,
    dnsBoundCount,
    dnsTotalCount,
  };
}

/**
 * Recompute target generation results independently based on actual dependencies!
 * - uri (纯节点订阅): only depends on proxy resources (scope has >= 1 valid node)
 * - mihomo / singbox: depends on proxy resources + routing bindings + dns bindings
 */
export function recomputeConfigTargets(db: MockDatabase, config: ConfigItem, timeStr: string): TargetArtifact[] {
  const nodeCount = countConfigNodes(db, config);
  const comp = getConfigCompleteness(db, config);

  return config.targets.map((tgt) => {
    let failReason: string | undefined;

    if (tgt.format === 'uri') {
      if (nodeCount === 0) {
        failReason = '当前有效代理节点数为 0，无法生成节点订阅。';
      }
    } else {
      if (nodeCount === 0) {
        failReason = '缺少有效代理资源，无法生成完整配置。';
      } else if (comp.issues.length > 0) {
        failReason = `${comp.issues[0]}；${tgt.hasValidArtifact ? `保留 ${tgt.lastValidTime} 的旧产物。` : '尚无有效产物。'}`;
      }
    }

    if (failReason) {
      return {
        ...tgt,
        lastAttemptStatus: 'failed',
        lastAttemptTime: timeStr,
        lastError: failReason,
        isStale: tgt.hasValidArtifact,
      };
    }

    return {
      ...tgt,
      lastAttemptStatus: 'success',
      lastAttemptTime: timeStr,
      lastError: undefined,
      hasValidArtifact: true,
      isStale: false,
      lastValidTime: timeStr,
    };
  });
}

export function wouldGroupCycle(
  allGroups: ProxyGroup[],
  currentGroupId: string,
  candidateSubgroupId: string
): boolean {
  if (currentGroupId === candidateSubgroupId) return true;
  const visited = new Set<string>();
  const stack = [candidateSubgroupId];
  while (stack.length > 0) {
    const id = stack.pop()!;
    if (id === currentGroupId) return true;
    if (visited.has(id)) continue;
    visited.add(id);
    const g = allGroups.find((x) => x.id === id);
    if (g) {
      for (const m of g.members) {
        if (m.kind === 'subgroup') stack.push(m.refId);
      }
    }
  }
  return false;
}

export function wouldRuleSetCycle(
  allRuleSets: RuleSet[],
  currentSetId: string,
  candidateSubSetId: string
): boolean {
  if (currentSetId === candidateSubSetId) return true;
  const visited = new Set<string>();
  const stack = [candidateSubSetId];
  while (stack.length > 0) {
    const id = stack.pop()!;
    if (id === currentSetId) return true;
    if (visited.has(id)) continue;
    visited.add(id);
    const rs = allRuleSets.find((x) => x.id === id);
    if (rs) {
      for (const item of rs.items) {
        if (item.kind === 'rule_set') stack.push(item.refId);
      }
    }
  }
  return false;
}

export function nowTimeLabel(): string {
  const d = new Date();
  const hh = String(d.getHours()).padStart(2, '0');
  const mm = String(d.getMinutes()).padStart(2, '0');
  return `${hh}:${mm}`;
}

export function getPublicGroupUsageCount(db: MockDatabase, groupId: string): {
  configNames: string[];
  parentGroupNames: string[];
} {
  const configNames: string[] = [];
  for (const cfg of db.configs) {
    const inScope = cfg.scope.some((s) => s.kind === 'public_group' && s.refId === groupId);
    const inRoute = Object.values(cfg.routeBindings).some((b) => b?.kind === 'group' && b.refId === groupId);
    const inDns = Object.values(cfg.dnsBindings).some((b) => b?.kind === 'group' && b.refId === groupId);
    if (inScope || inRoute || inDns) configNames.push(cfg.name);
  }
  const parentGroupNames = db.publicGroups
    .filter((g) => g.id !== groupId && g.members.some((m) => m.kind === 'subgroup' && m.refId === groupId))
    .map((g) => g.name);
  return { configNames, parentGroupNames };
}
