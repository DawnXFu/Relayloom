/**
 * Structured-editor model for PolicyDocument.
 *
 * The contract document uses plain arrays and no stable ids, so the UI
 * works on a draft shape with per-row `key`s (needed for dnd-kit and
 * React keys) and string-typed numeric fields (so an empty input is a
 * state, not NaN). `draftToDoc` assembles the exact wire object that
 * validate/save already post; `docToDraft` maps back on load/template
 * apply. Fields outside the contract schema are dropped on load —
 * the document round-trips through the backend validator anyway.
 */

import type { paths } from "../../api/generated/openapi-types";

export type PolicyDoc =
  paths["/api/v1/policies/current"]["get"]["responses"]["200"]["content"]["application/json"]["data"]["document"];
export type PolicyGroup = PolicyDoc["groups"][number];
export type OrderedRule = PolicyDoc["ordered_rules"][number];
export type RuleSource = PolicyDoc["rule_sources"][number];
export type DnsIntent = PolicyDoc["dns_intent"];

/** Targets that exist without any user-defined group (policy.py). */
export const BUILTIN_TARGETS = [
  "DIRECT",
  "REJECT",
  "REJECT-DROP",
  "PASS",
] as const;

/** Placeholder member for nodes from the configuration's selected sources. */
export const SOURCE_NODES = "source_nodes";

export const RULE_TYPES = [
  "domain",
  "domain_suffix",
  "domain_keyword",
  "process_name",
  "ip_cidr",
  "ip_cidr6",
  "geoip",
  "rule_set",
  "match",
] as const;

export const RULE_TYPE_LABELS: Record<string, string> = {
  domain: "域名",
  domain_suffix: "域名后缀",
  domain_keyword: "域名关键字",
  process_name: "进程名称",
  ip_cidr: "IPv4 CIDR",
  ip_cidr6: "IPv6 CIDR",
  geoip: "地区（GeoIP）",
  rule_set: "规则集",
  match: "兜底 match",
};

export const GROUP_TYPE_LABELS: Record<string, string> = {
  select: "手动选择",
  url_test: "延迟测速",
};

/**
 * Group name → Chinese purpose, shown directly on the policy page's group
 * cards. The unified scheme's groups are purpose groups (one plain group plus
 * its `-AUTO` url-test child); the two base groups carry their own meaning.
 * Any name the map does not know (a user-created group) falls back to
 * GROUP_PURPOSE_FALLBACK, never to `undefined`.
 */
export const GROUP_PURPOSE_LABELS: Record<string, string> = {
  PROXY: "默认出口",
  AUTO: "自动测速",
  AI: "AI",
  "AI-AUTO": "AI · 自动测速",
  STREAMING: "流媒体",
  "STREAMING-AUTO": "流媒体 · 自动测速",
  SOCIAL: "社交",
  "SOCIAL-AUTO": "社交 · 自动测速",
  DEV: "开发",
  "DEV-AUTO": "开发 · 自动测速",
  GAME: "游戏",
  "GAME-AUTO": "游戏 · 自动测速",
};

/** Purpose text for a group the panel does not know. */
export const GROUP_PURPOSE_FALLBACK = "自定义组";

export function groupPurpose(name: string): string {
  return GROUP_PURPOSE_LABELS[name.trim()] ?? GROUP_PURPOSE_FALLBACK;
}

/**
 * #34: every generated group carries `empty-fallback: REJECT`, so a group with
 * no usable node drops the flow instead of leaking it to DIRECT. The panel says
 * so on every card, because the user cannot see the rendered YAML.
 */
export const GROUP_EMPTY_FALLBACK_LABEL = "无可用节点时：拒绝（不回退直连）";

/** Exit text for a group whose member list is empty (it can only reject). */
export const GROUP_EMPTY_EXIT_LABEL = "拒绝（无可用节点，不回退直连）";

export const BEHAVIOR_LABELS: Record<string, string> = {
  classical: "classical",
  domain: "domain",
  ipcidr: "ipcidr",
};

export const RESOLUTION_LABELS: Record<string, string> = {
  client_supported_proxy: "由代理代理解析",
  client_default: "客户端默认",
};

export const IP_RULE_TYPES: ReadonlySet<string> = new Set([
  "ip_cidr",
  "ip_cidr6",
]);

// ---------------------------------------------------------------------------
// Draft shape
// ---------------------------------------------------------------------------

export interface MemberDraft {
  key: string;
  value: string;
}

export interface GroupDraft {
  key: string;
  name: string;
  type: "select" | "url_test";
  members: MemberDraft[];
  /** "" = unset → emitted as null. */
  default_member: string;
  test_url: string;
  interval_seconds: string;
  tolerance: string;
  timeout: string;
  max_failed_times: string;
}

export interface RuleDraft {
  key: string;
  type: OrderedRule["type"];
  value: string;
  target: string;
  no_resolve: boolean;
}

export interface SourceDraft {
  key: string;
  id: string;
  behavior: RuleSource["behavior"];
  mihomo_url: string;
  shadowrocket_url: string;
  singbox_url: string;
  update_seconds: string;
  source_ref: string;
}

export interface DnsDraft {
  resolvers: MemberDraft[];
  private_domains: MemberDraft[];
  proxy_resolution: DnsIntent["proxy_resolution"];
  ipv6: boolean;
}

export interface DocDraft {
  version: string;
  groups: GroupDraft[];
  rules: RuleDraft[];
  sources: SourceDraft[];
  dns: DnsDraft;
  /** Opt-in ad blocking: off unless the saved document says otherwise. */
  ad_block: boolean;
}

let keySeq = 0;
export function nextKey(): string {
  return `k${++keySeq}`;
}

const str = (v: unknown): string =>
  v === undefined || v === null ? "" : String(v);
const num = (v: unknown): string =>
  v === undefined || v === null ? "" : String(v);

export function docToDraft(doc: PolicyDoc): DocDraft {
  return {
    version: str(doc.version),
    groups: (doc.groups ?? []).map((g) => ({
      key: nextKey(),
      name: g.name,
      type: g.type,
      members: (g.members ?? []).map((m) => ({
        key: nextKey(),
        value: m,
      })),
      default_member: str(g.default_member),
      test_url: str(g.test_url),
      interval_seconds: num(g.interval_seconds),
      tolerance: num(g.tolerance),
      timeout: num(g.timeout),
      max_failed_times: num(g.max_failed_times),
    })),
    rules: (doc.ordered_rules ?? []).map((r) => ({
      key: nextKey(),
      type: r.type,
      value: str(r.value),
      target: r.target,
      no_resolve: r.no_resolve === true,
    })),
    sources: (doc.rule_sources ?? []).map((s) => ({
      key: nextKey(),
      id: s.id,
      behavior: s.behavior,
      mihomo_url: str(s.mihomo_url),
      shadowrocket_url: str(s.shadowrocket_url),
      singbox_url: str(s.singbox_url),
      update_seconds: num(s.update_seconds),
      source_ref: str(s.source_ref),
    })),
    dns: {
      resolvers: (doc.dns_intent?.default_resolvers ?? []).map((v) => ({
        key: nextKey(),
        value: v,
      })),
      private_domains: (doc.dns_intent?.private_domains ?? []).map((v) => ({
        key: nextKey(),
        value: v,
      })),
      proxy_resolution:
        doc.dns_intent?.proxy_resolution ?? "client_default",
      ipv6: doc.dns_intent?.ipv6 === true,
    },
    // Documents saved before #36 carry no field; they mean "off".
    ad_block: doc.ad_block === true,
  };
}

function intOrUndefined(v: string): number | undefined {
  const t = v.trim();
  if (t === "") return undefined;
  const n = Number(t);
  return Number.isFinite(n) ? Math.trunc(n) : undefined;
}

/**
 * Assemble the contract PolicyDocument. Numeric fields that are empty or
 * unparsable are omitted so the backend validator (not the editor) reports
 * the problem against the wire shape, matching the JSON path's behaviour.
 */
export function draftToDoc(d: DocDraft): PolicyDoc {
  const groups = d.groups.map((g) => {
    const out: Record<string, unknown> = {
      name: g.name.trim(),
      type: g.type,
      members: g.members.map((m) => m.value.trim()).filter(Boolean),
    };
    const def = g.default_member.trim();
    out.default_member = def === "" ? null : def;
    if (g.type === "url_test") {
      const url = g.test_url.trim();
      if (url) out.test_url = url;
      const sec = intOrUndefined(g.interval_seconds);
      if (sec !== undefined) out.interval_seconds = sec;
      const tol = intOrUndefined(g.tolerance);
      if (tol !== undefined) out.tolerance = tol;
      const tmo = intOrUndefined(g.timeout);
      if (tmo !== undefined) out.timeout = tmo;
      const fail = intOrUndefined(g.max_failed_times);
      if (fail !== undefined) out.max_failed_times = fail;
    }
    return out as unknown as PolicyGroup;
  });

  const ordered_rules = d.rules.map((r) => {
    const out: Record<string, unknown> = {
      type: r.type,
      target: r.target.trim(),
    };
    if (r.type !== "match") out.value = r.value.trim();
    if (r.no_resolve) out.no_resolve = true;
    return out as unknown as OrderedRule;
  });

  const rule_sources = d.sources.map((s) => {
    const out: Record<string, unknown> = {
      id: s.id.trim(),
      behavior: s.behavior,
      source_ref: s.source_ref.trim(),
    };
    const m = s.mihomo_url.trim();
    if (m) out.mihomo_url = m;
    const sr = s.shadowrocket_url.trim();
    if (sr) out.shadowrocket_url = sr;
    const sb = s.singbox_url.trim();
    if (sb) out.singbox_url = sb;
    const sec = intOrUndefined(s.update_seconds);
    // update_seconds is required by the contract; an empty/invalid draft
    // field should surface as a backend diagnostic, not a silent default.
    out.update_seconds = sec ?? s.update_seconds.trim();
    return out as unknown as RuleSource;
  });

  return {
    version: d.version.trim(),
    groups,
    ordered_rules,
    dns_intent: {
      default_resolvers: d.dns.resolvers
        .map((r) => r.value.trim())
        .filter(Boolean),
      private_domains: d.dns.private_domains
        .map((r) => r.value.trim())
        .filter(Boolean),
      proxy_resolution: d.dns.proxy_resolution,
      ipv6: d.dns.ipv6,
    },
    rule_sources,
    ad_block: d.ad_block,
  } as PolicyDoc;
}

// ---------------------------------------------------------------------------
// Pre-flight warnings (backend /policies/validate stays the authority —
// these only flag obviously dangling references while editing).
// ---------------------------------------------------------------------------

export interface DraftWarnings {
  /** groupKey → messages */
  groups: Map<string, string[]>;
  /** member key → invalid reference */
  badMembers: Set<string>;
  /** ruleKey → messages */
  rules: Map<string, string[]>;
  /** sourceKey → messages */
  sources: Map<string, string[]>;
  /** document-level problems (match rule placement etc.) */
  global: string[];
}

export function collectWarnings(d: DocDraft): DraftWarnings {
  const w: DraftWarnings = {
    groups: new Map(),
    badMembers: new Set(),
    rules: new Map(),
    sources: new Map(),
    global: [],
  };
  const push = (m: Map<string, string[]>, k: string, msg: string) => {
    const list = m.get(k) ?? [];
    list.push(msg);
    m.set(k, list);
  };

  const groupNames = new Set<string>();
  const builtins: ReadonlySet<string> = new Set(BUILTIN_TARGETS);
  for (const g of d.groups) {
    const name = g.name.trim();
    if (!name) push(w.groups, g.key, "名称为空");
    else if (groupNames.has(name)) push(w.groups, g.key, "名称重复");
    else if (builtins.has(name) || name === SOURCE_NODES)
      push(w.groups, g.key, "名称与内置保留字冲突");
    groupNames.add(name);
    const seen = new Set<string>();
    const memberValues = g.members.map((m) => m.value.trim());
    for (const m of g.members) {
      const v = m.value.trim();
      if (!v) continue;
      if (
        !builtins.has(v) &&
        v !== SOURCE_NODES &&
        !d.groups.some((o) => o !== g && o.name.trim() === v)
      ) {
        w.badMembers.add(m.key);
      }
      if (seen.has(v)) push(w.groups, g.key, `成员 ${v} 重复`);
      seen.add(v);
    }
    if (
      g.default_member.trim() &&
      !memberValues.includes(g.default_member.trim())
    ) {
      push(w.groups, g.key, "默认成员不在成员列表中");
    }
    if (g.type === "url_test") {
      if (!g.test_url.trim())
        push(w.groups, g.key, "url_test 组缺少 test_url");
      const sec = intOrUndefined(g.interval_seconds);
      if (sec === undefined || sec < 0)
        push(w.groups, g.key, "interval_seconds 无效");
      const tol = intOrUndefined(g.tolerance);
      if (tol !== undefined && tol < 0)
        push(w.groups, g.key, "tolerance 无效");
      const tmo = intOrUndefined(g.timeout);
      if (tmo !== undefined && tmo < 0)
        push(w.groups, g.key, "timeout 无效");
      const fail = intOrUndefined(g.max_failed_times);
      if (fail !== undefined && fail < 0)
        push(w.groups, g.key, "max_failed_times 无效");
    }
  }

  const sourceIds = new Set<string>();
  for (const s of d.sources) {
    const id = s.id.trim();
    if (!id) push(w.sources, s.key, "id 为空");
    else if (sourceIds.has(id)) push(w.sources, s.key, "id 重复");
    sourceIds.add(id);
  }

  let matchCount = 0;
  d.rules.forEach((r, i) => {
    if (r.type === "match") {
      matchCount++;
      if (i !== d.rules.length - 1)
        push(w.rules, r.key, "match 必须是最后一条规则");
    } else if (!r.value.trim()) {
      push(w.rules, r.key, "缺少匹配值");
    }
    const t = r.target.trim();
    if (!t) push(w.rules, r.key, "缺少目标");
    else if (!builtins.has(t) && !groupNames.has(t))
      push(w.rules, r.key, `目标 ${t} 不存在`);
    if (r.type === "rule_set" && r.value.trim() && !sourceIds.has(r.value.trim()))
      push(w.rules, r.key, `规则集 ${r.value.trim()} 未在「规则集」中定义`);
  });
  if (matchCount === 0) w.global.push("缺少兜底 match 规则");
  if (matchCount > 1) w.global.push("match 规则只能有一条");

  return w;
}
