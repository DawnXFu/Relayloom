package targetconfig

import (
	"net/url"
	"slices"
	"strconv"
	"strings"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

type Resolver struct {
	generation.Resolver
	Address *url.URL
}

type DNS struct {
	Resolvers    map[string]Resolver
	NodeResolver string
}

func ResolveDNS(s generation.FullSnapshot, out Outbounds, defaultUDP func(source.Connection) bool, report Report) DNS {
	dns := DNS{Resolvers: make(map[string]Resolver), NodeResolver: s.DefaultResolverID}
	if len(s.Resolvers) == 0 && s.DefaultResolverID == "" && len(s.DNSMatches) == 0 {
		return dns
	}
	for _, resolver := range s.Resolvers {
		address, code := resources.ParseDNSResolverAddress(resolver.DNSResolver)
		if _, exists := dns.Resolvers[resolver.ID]; code != "" || exists || resolver.ID == "" ||
			!out.CanDial(resolver.Outbound, resolver.Protocol == "udp", defaultUDP) {
			report("TARGET_DNS_INCOMPATIBLE", resolver.ID, "dnsPolicyId")
		}
		dns.Resolvers[resolver.ID] = Resolver{Resolver: resolver, Address: address}
	}
	if dns.Resolvers[s.DefaultResolverID].Address == nil {
		report("TARGET_DNS_INCOMPATIBLE", s.DefaultResolverID, "dnsPolicyId")
	}
	for _, match := range s.DNSMatches {
		if dns.Resolvers[match.ResolverID].Address == nil || len(match.Atoms)+len(match.Remote) == 0 {
			report("TARGET_DNS_INCOMPATIBLE", match.ResolverID, "dnsPolicyId")
		}
	}
	// Node endpoint lookups can use the selected default's explicit bootstrap
	// chain. This avoids needing the node itself to access its own resolver.
	seen := make(map[string]bool)
	for next := dns.Resolvers[dns.NodeResolver].BootstrapID; next != "" && !seen[next]; next = dns.Resolvers[next].BootstrapID {
		seen[next] = true
		dns.NodeResolver = next
	}
	for _, resolver := range s.Resolvers {
		if code := dns.PathIssue(resolver.ID, out); code != "" {
			report(code, resolver.ID, "dnsPolicyId")
		}
		// An IP-literal endpoint never consults a domain resolver at runtime.
		if item := dns.Resolvers[resolver.ID]; resolver.BootstrapID != "" && item.Address != nil && IPLiteral(item.Address.Hostname()) {
			report("TARGET_DNS_INCOMPATIBLE", resolver.ID, "dnsPolicyId")
		}
	}
	return dns
}

func (d DNS) PathIssue(id string, out Outbounds) string {
	visited := make(map[string]uint8)
	var visit func(string) string
	visit = func(id string) string {
		if visited[id] == 1 {
			return "DNS_BOOTSTRAP_CYCLE"
		}
		if visited[id] == 2 {
			return ""
		}
		item, found := d.Resolvers[id]
		if !found {
			return "INVALID_DNS_BOOTSTRAP"
		}
		visited[id] = 1
		if item.BootstrapID != "" {
			if code := visit(item.BootstrapID); code != "" {
				return code
			}
		}
		if out.NeedsNodeDNS(item.Outbound) && d.NodeResolver != "" {
			if code := visit(d.NodeResolver); code != "" {
				return code
			}
		}
		visited[id] = 2
		if item.Address == nil {
			return "INVALID_DNS_BOOTSTRAP"
		}
		return ""
	}
	return visit(id)
}

type Provider struct {
	Node     resources.RuleNode
	Outbound resources.Ref
	Address  *url.URL
}

// ResolveProviders uses existing explicit bindings because RemoteRule has no
// independent download field. Download traffic bypasses routing rules.
func ResolveProviders(s generation.FullSnapshot, out Outbounds, dns DNS, formats map[string]string, report Report) []Provider {
	providers := make(map[string]Provider)
	var ordered []Provider
	add := func(node resources.RuleNode, ref resources.Ref) {
		if node.Remote == nil || node.ID == "" || formats[node.Remote.Format] == "" ||
			(node.Remote.MatchKind != "domain" && node.Remote.MatchKind != "ip" && node.Remote.MatchKind != "mixed") {
			report("REMOTE_RULE_INCOMPATIBLE", node.ID, "rules")
			return
		}
		raw := node.Remote.URL
		address, err := url.Parse(raw)
		if err != nil || !validHost(address.Hostname()) || address.User != nil || strings.Contains(raw, "#") ||
			(address.Scheme != "http" && address.Scheme != "https") || len(raw) > 8192 || strings.Contains(raw, "{tag}") {
			report("REMOTE_RULE_INCOMPATIBLE", node.ID, "rules")
			return
		}
		if port := address.Port(); port != "" || strings.HasSuffix(address.Host, ":") {
			if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
				report("REMOTE_RULE_INCOMPATIBLE", node.ID, "rules")
				return
			}
		}
		if old, seen := providers[node.ID]; seen {
			if *old.Node.Remote != *node.Remote {
				report("REMOTE_RULE_INCOMPATIBLE", node.ID, "rules")
			}
			return
		}
		if !out.CanDial(ref, false, nil) {
			report("REMOTE_RULE_DOWNLOAD_OUTBOUND_REQUIRED", node.ID, "rules")
			return
		}
		needsBootstrap := out.NeedsNodeDNS(ref) || !IPLiteral(address.Hostname())
		if needsBootstrap && s.DefaultResolverID != "" && dns.NodeResolver != "" {
			if dns.PathIssue(dns.NodeResolver, out) == "DNS_BOOTSTRAP_CYCLE" ||
				(!IPLiteral(address.Hostname()) && dns.PathIssue(s.DefaultResolverID, out) == "DNS_BOOTSTRAP_CYCLE") {
				report("REMOTE_RULE_BOOTSTRAP_CYCLE", node.ID, "rules")
				return
			}
		}
		provider := Provider{Node: node, Outbound: ref, Address: address}
		providers[node.ID] = provider
		ordered = append(ordered, provider)
	}
	// Prefer the first explicitly reachable routing binding, including when
	// an earlier classification uses the same rule set to reject traffic.
	for _, route := range s.Routes {
		if !out.CanDial(route.Outbound, false, nil) {
			continue
		}
		for _, remote := range route.Remote {
			add(remote, route.Outbound)
		}
	}
	for _, match := range s.DNSMatches {
		for _, remote := range match.Remote {
			if remote.Remote == nil || remote.Remote.MatchKind != "domain" {
				report("TARGET_DNS_INCOMPATIBLE", remote.ID, "dnsPolicyId")
				continue
			}
			// Reuse the download path chosen at the first routing use, if any.
			ref := dns.Resolvers[match.ResolverID].Outbound
			if existing, found := providers[remote.ID]; found {
				ref = existing.Outbound
			}
			add(remote, ref)
		}
	}
	for _, route := range s.Routes {
		if out.CanDial(route.Outbound, false, nil) {
			continue
		}
		for _, remote := range route.Remote {
			add(remote, route.Outbound)
		}
	}
	return ordered
}

func ValidRoutes(s generation.FullSnapshot, format string) bool {
	if s.Target.Format != format || len(s.Routes) == 0 {
		return false
	}
	for index, r := range s.Routes {
		if r.Final != (index == len(s.Routes)-1) || r.Final && len(r.Atoms)+len(r.Remote) > 0 {
			return false
		}
	}
	return true
}

func ValidDNSAtom(atom resources.RuleAtom) bool {
	return slices.Contains([]string{"domain", "suffix", "keyword"}, atom.Kind) && resources.ValidRuleAtom(atom)
}
