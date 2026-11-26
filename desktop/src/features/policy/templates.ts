/** Applying the unified scheme updates the editor draft. */
import geoSplitDoc from "./templates/geo-split.json";
import personalDoc from "./templates/personal.json";
import type { OrderedRule, PolicyDoc } from "./model";

export interface PersonalTemplate {
  version: string;
  label: string;
  rules: OrderedRule[];
}

export const PERSONAL_TEMPLATE = personalDoc as unknown as PersonalTemplate;
export const PERSONAL_RULES: OrderedRule[] = PERSONAL_TEMPLATE.rules;

export interface PolicyTemplate {
  id: string;
  label: string;
  hint: string;
  doc: PolicyDoc;
}
/** The one routing scheme. `id` stays `geo-split`: it names the document family. */
export const UNIFIED_TEMPLATE: PolicyTemplate = {
  id: "geo-split",
  label: "统一分流方案",
  hint: "MetaCube／mihomo 原生 rule-providers：GeoSite 境外／国内域名加 GeoIP 中国 IP，每日自动更新。域名集合不命中时由 cn-ip 集合现场解析补充，判定依赖 DNS；显式直连与国内域名走阿里／腾讯双 DoH，境外与未知域名走 Cloudflare／Google／Quad9（经代理）。首次使用需联网下载规则。",
  doc: geoSplitDoc as unknown as PolicyDoc,
};

/** A one-element list, not a menu: kept as a list so nothing can grow a selector again. */
export const POLICY_TEMPLATES: PolicyTemplate[] = [UNIFIED_TEMPLATE];

// ---------------------------------------------------------------------------
// Private preamble detection (mirrors core/policy.py `_is_private_literal`,
// plus the shipped `lan`/`local` suffixes, so the personal layer lands after
// the localhost/private block and before every family rule).
// ---------------------------------------------------------------------------

const PRIVATE_HOSTS = new Set(["localhost", "lan", "local"]);
const PRIVATE_CIDRS = [
  "127.0.0.0/8",
  "10.0.0.0/8",
  "172.16.0.0/12",
  "192.168.0.0/16",
  "169.254.0.0/16",
  "100.64.0.0/10",
  "198.18.0.0/15",
  "::1/128",
  "fc00::/7",
  "fe80::/10",
];

function ipv4(addr: string): number | null {
  const parts = addr.split(".");
  if (parts.length !== 4) return null;
  let value = 0;
  for (const part of parts) {
    const octet = Number(part);
    if (!/^\d{1,3}$/.test(part) || octet > 255) return null;
    value = value * 256 + octet;
  }
  return value;
}

function ipv6(addr: string): bigint | null {
  const halves = addr.split("::");
  if (halves.length > 2) return null;
  const head = halves[0] ? halves[0].split(":") : [];
  const tail = halves.length === 2 && halves[1] ? halves[1].split(":") : [];
  const fill = 8 - head.length - tail.length;
  if (fill < 0) return null;
  const groups = [...head, ...Array(halves.length === 2 ? fill : 0).fill("0"), ...tail];
  if (groups.length !== 8) return null;
  let value = 0n;
  for (const group of groups) {
    if (!/^[0-9a-fA-F]{1,4}$/.test(group)) return null;
    value = (value << 16n) | BigInt(parseInt(group, 16));
  }
  return value;
}

function isPrivateCidr(value: string): boolean {
  const [addr, lenText, ...rest] = value.split("/");
  if (rest.length > 0) return false;
  const v4 = ipv4(addr);
  const v6 = v4 === null ? ipv6(addr) : null;
  if (v4 === null && v6 === null) return false;
  const bits = v4 === null ? 128 : 32;
  const base = v4 === null ? (v6 as bigint) : BigInt(v4);
  const len = Number(lenText);
  if (!Number.isInteger(len) || len < 0 || len > bits) return false;
  return PRIVATE_CIDRS.some((cidr) => {
    const [paddr, plenText] = cidr.split("/");
    const pv4 = ipv4(paddr);
    const pv6 = pv4 === null ? ipv6(paddr) : null;
    if ((pv4 === null) !== (v4 === null)) return false;
    const pbits = pv4 === null ? 128 : 32;
    if (pbits !== bits) return false;
    const plen = Number(plenText);
    if (len < plen) return false;
    const shift = BigInt(bits - len);
    const pshift = BigInt(bits - plen);
    const pbase = pv4 === null ? (pv6 as bigint) : BigInt(pv4);
    return base >> shift === pbase >> pshift;
  });
}

function isPrivateRule(rule: OrderedRule): boolean {
  const value = (rule.value ?? "").toLowerCase().replace(/\.$/, "");
  if (rule.type === "domain" || rule.type === "domain_suffix") {
    return PRIVATE_HOSTS.has(value);
  }
  if (rule.type === "ip_cidr" || rule.type === "ip_cidr6") {
    return isPrivateCidr(value);
  }
  return false;
}

/**
 * Where the personal layer lands: after the fixed template's own
 * localhost/lan/local + private-CIDR preamble, before its first family rule.
 * The backend validator requires private literals to stay ahead of opaque
 * rules, and the personal suffixes must precede any `domain_suffix` that would
 * otherwise shadow them (e.g. ACL4SSR's `edu.cn`).
 */
function anchorIndex(rules: OrderedRule[]): number {
  let at = 0;
  while (at < rules.length && isPrivateRule(rules[at])) at += 1;
  return at;
}

/** Splice the personal layer into a fixed template, dropping duplicates. */
export function composePolicy(
  base: PolicyDoc,
  personal: OrderedRule[] = PERSONAL_RULES,
): PolicyDoc {
  const key = (r: OrderedRule) => `${r.type}:${r.value ?? ""}`;
  const personalKeys = new Set(personal.map(key));
  const suffixes = personal
    .filter((r) => r.type === "domain_suffix" && r.value)
    .map((r) => (r.value as string).toLowerCase());
  const covered = (value: string) => {
    const v = value.toLowerCase();
    return suffixes.some((s) => v === s || v.endsWith(`.${s}`));
  };
  // A personal suffix wins regardless, so the family's own literal for that
  // host can never match and would be flagged as shadowed by the validator.
  const rules: OrderedRule[] = base.ordered_rules
    .filter(
      (r) =>
        !personalKeys.has(key(r)) &&
        !(
          (r.type === "domain" || r.type === "domain_suffix") &&
          r.value &&
          covered(r.value as string)
        ),
    )
    .map((r) => ({ ...r }));
  const seen = new Set(rules.map(key));
  const extra = personal
    .filter((r) => !seen.has(key(r)))
    .map((r) => ({ ...r }));
  if (extra.length === 0) return { ...base, ordered_rules: rules };
  const at = anchorIndex(rules);
  rules.splice(at, 0, ...extra);
  return { ...base, ordered_rules: rules };
}
