import type { PolicyDoc } from "./model";

/** DNS-only preview. Backend output remains authoritative; parity is tested. */
export function dnsPreview(doc: PolicyDoc): Record<string, unknown> {
  const dns = doc.dns_intent;
  // The final rule may now be MATCH,REJECT, so the proxy-intent outbound is the
  // last rule that points at a declared group (#34) — same as _proxy_target().
  const names = new Set(doc.groups.map((group) => group.name));
  const groupTarget = [...doc.ordered_rules].reverse().find((rule) => names.has(rule.target))?.target;
  const proxy = dns.proxy_resolution === "client_supported_proxy" ? groupTarget : undefined;
  const domestic = ["https://223.5.5.5/dns-query#DIRECT", "https://1.12.12.12/dns-query#DIRECT"];
  const resolvers = dns.default_resolvers.map((url) => proxy && !url.includes("#") ? `${url}#${proxy}` : url);
  const policy: Record<string, string | string[]> = {};
  const sources = new Map(doc.rule_sources.map((source) => [source.id, source]));
  for (const rule of doc.ordered_rules) {
    if (rule.target !== "DIRECT" && rule.target !== proxy) continue;
    const upstream = rule.target === "DIRECT" ? domestic : resolvers;
    let key: string | undefined;
    if (rule.type === "domain") key = rule.value ?? undefined;
    else if (rule.type === "domain_suffix") key = `+.${rule.value}`;
    else if (rule.type === "rule_set" && sources.get(rule.value ?? "")?.behavior === "domain") key = `rule-set:${rule.value}`;
    if (key && !Object.hasOwn(policy, key)) policy[key] = upstream;
  }
  for (const domain of dns.private_domains) policy[domain] = "system";
  const result: Record<string, unknown> = {
    enable: true,
    listen: "127.0.0.1:1053",
    ipv6: dns.ipv6,
    "enhanced-mode": "fake-ip",
    "default-nameserver": ["223.5.5.5", "119.29.29.29"],
    "proxy-server-nameserver": domestic,
    "direct-nameserver": domestic,
    "direct-nameserver-follow-policy": true,
    nameserver: resolvers,
    "respect-rules": Boolean(proxy),
  };
  if (dns.private_domains.length) result["fake-ip-filter"] = dns.private_domains;
  if (Object.keys(policy).length) result["nameserver-policy"] = policy;
  return result;
}
