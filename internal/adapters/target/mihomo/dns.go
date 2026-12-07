package mihomo

import (
	"net/url"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
	"relayloom/internal/adapters/target/shared"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

func compileDNS(s generation.FullSnapshot, d shared.DNS, out shared.Outbounds, providers []shared.Provider, providerTags map[string]string, ruleProviders map[string]any, report shared.Report) map[string]any {
	endpoints := make(map[string]string, len(s.Resolvers))
	bootstrap, firstIP := "", ""
	for _, r := range s.Resolvers {
		item := d.Resolvers[r.ID]
		if item.Address == nil {
			continue
		}
		addr := item.Address
		if addr.RawPath != "" && addr.EscapedPath() != (&url.URL{Path: addr.Path}).EscapedPath() {
			report("TARGET_DNS_INCOMPATIBLE", r.ID, "dnsPolicyId")
		}
		endpoints[r.ID] = addr.String() + "#" + out.Tag(r.Outbound)
		if shared.IPLiteral(addr.Hostname()) {
			if firstIP == "" || r.ID == s.DefaultResolverID {
				firstIP = r.ID
			}
			continue
		}
		// For TCP (also used by TLS, HTTPS and truncated UDP replies),
		// Mihomo hands the host to non-L3 proxies for remote resolution.
		// That path would bypass this resolver's explicit bootstrap.
		if out.Any(r.Outbound, func(ref resources.Ref, _ source.Connection) bool { return ref.Kind == "node" }) {
			report("TARGET_DNS_BOOTSTRAP_INCOMPATIBLE", r.ID, "dnsPolicyId")
		}
		// Mihomo has one IP-literal bootstrap pool, shared by all host-based
		// servers. Using multiple servers here would race the configured edges.
		if root := d.Resolvers[r.BootstrapID]; root.Address == nil || !shared.IPLiteral(root.Address.Hostname()) ||
			bootstrap != "" && bootstrap != r.BootstrapID {
			report("TARGET_DNS_BOOTSTRAP_INCOMPATIBLE", r.ID, "dnsPolicyId")
		}
		bootstrap = r.BootstrapID
	}
	if bootstrap == "" {
		bootstrap = firstIP
	}
	resolvers := map[string]any{
		"enable": true, "enhanced-mode": "redir-host", "ipv6": true,
		"use-hosts": false, "use-system-hosts": false,
		"nameserver":              []string{endpoints[s.DefaultResolverID]},
		"default-nameserver":      []string{endpoints[bootstrap]},
		"proxy-server-nameserver": []string{endpoints[d.NodeResolver]},
	}
	if len(s.DNSMatches) > 0 {
		resolvers["nameserver-policy"] = dnsPolicy(s.DNSMatches, endpoints, providerTags, ruleProviders, report)
	}
	for _, provider := range providers {
		host := provider.Address.Hostname()
		mayUseDirect := out.Any(provider.Outbound, func(ref resources.Ref, _ source.Connection) bool { return ref == shared.Direct })
		if mayUseDirect && !shared.IPLiteral(host) && usesRemoteDNSMatch(host, s.DNSMatches) {
			report("REMOTE_RULE_BOOTSTRAP_CYCLE", provider.Set.ID, "rules")
		}
	}
	return resolvers
}

func dnsPolicy(matches []generation.DNSMatch, endpoints, providerTags map[string]string, providers map[string]any, report shared.Report) *yaml.Node {
	// Mihomo preserves policy key order, but groups adjacent literal keys into
	// a specificity-ordered trie. A rule-set key starts a new trie segment.
	policy := yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	exact, suffix := make(map[string]string), make(map[string]string)
	seenPatterns := make(map[string]bool)
	add := func(k, value string) {
		policy.Content = append(policy.Content, textNode(k), textNode(value))
	}
	addPolicyKey := func(key, endpoint string) {
		if !seenPatterns[key] {
			add(key, endpoint)
			seenPatterns[key] = true
			clear(exact)
			clear(suffix)
		}
	}
	addMatcher := func(tag, endpoint string) {
		addPolicyKey("rule-set:"+tag, endpoint)
	}
	keyword := 0
	for _, match := range matches {
		endpoint := endpoints[match.ResolverID]
		for _, atom := range match.Atoms {
			if !shared.ValidDNSAtom(atom) {
				report("TARGET_DNS_INCOMPATIBLE", match.ResolverID, "dnsPolicyId")
				continue
			}
			domain := strings.ToLower(atom.Value)
			if atom.Kind == "keyword" {
				tag := "dns-keyword-" + strconv.Itoa(keyword)
				keyword++
				providers[tag] = map[string]any{"type": "inline", "behavior": "classical", "payload": []string{"DOMAIN-KEYWORD," + domain}}
				addMatcher(tag, endpoint)
				continue
			}
			seen := atom.Kind + ":" + domain
			if seenPatterns[seen] {
				continue
			}
			seenPatterns[seen] = true
			if overlapsEarlierSuffix(domain, endpoint, suffix) {
				report("DNS_MATCH_ORDER_INCOMPATIBLE", match.ResolverID, "dnsPolicyId")
				continue
			}
			if atom.Kind == "domain" {
				if suffix[domain] == "" {
					add(domain, endpoint)
					exact[domain] = endpoint
				}
				continue
			}
			key := "+." + domain
			if exact[domain] != "" {
				// +. inserts a second exact key in the trie and would
				// overwrite the earlier apex. Use its subdomain-only form.
				key = "." + domain
			}
			add(key, endpoint)
			suffix[domain] = endpoint
		}
		for _, remote := range match.Remote {
			tag := providerTags[remote.ID]
			if tag == "" {
				report("TARGET_DNS_INCOMPATIBLE", match.ResolverID, "dnsPolicyId")
				continue
			}
			addMatcher(tag, endpoint)
		}
		for _, node := range match.Geo {
			if node.Geo == nil || node.Geo.Kind != "geosite" {
				report("TARGET_DNS_INCOMPATIBLE", node.ID, "dnsPolicyId")
				continue
			}
			addPolicyKey("geosite:"+node.Geo.Code, endpoint)
		}
	}
	return &policy
}

func overlapsEarlierSuffix(domain, endpoint string, suffixes map[string]string) bool {
	for {
		if other := suffixes[domain]; other != "" && other != endpoint {
			return true
		}
		_, rest, found := strings.Cut(domain, ".")
		if !found {
			return false
		}
		domain = rest
	}
}

func textNode(s string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s} }

func usesRemoteDNSMatch(host string, matches []generation.DNSMatch) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, match := range matches {
		for _, atom := range match.Atoms {
			v := strings.ToLower(atom.Value)
			switch atom.Kind {
			case "domain":
				if host == v {
					return false
				}
			case "suffix":
				if host == v || strings.HasSuffix(host, "."+v) {
					return false
				}
			case "keyword":
				if strings.Contains(host, v) {
					return false
				}
			}
		}
		if len(match.Remote) > 0 || len(match.Geo) > 0 {
			return true
		}
	}
	return false
}
