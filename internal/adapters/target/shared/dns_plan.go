package shared

import (
	"net/url"
	"strings"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

// Resolver is one DNS endpoint with its parsed address and resolved outbound.
type Resolver struct {
	generation.Resolver
	Address *url.URL
}

// DNSPlan is the DNS layer of a target plan. It names the four distinct roles a
// target must consume instead of re-deriving:
//
//   - DefaultResolverID answers ordinary queries (the policy's default).
//   - BootstrapResolverID resolves the hostnames of other resolvers.
//   - NodeResolverID resolves proxy server hostnames; a node must never need
//     itself to resolve its own server address.
//   - DownloadResolverID is the resolver a DIRECT rule-set download uses, so a
//     direct download never depends on a proxied default resolver.
type DNSPlan struct {
	Resolvers           map[string]Resolver
	DefaultResolverID   string
	BootstrapResolverID string
	NodeResolverID      string
	DownloadResolverID  string
}

// DownloadResolverFor returns the resolver a download client must use for one
// outbound. A download that may use DIRECT must not depend on a proxied default
// resolver: that resolver's own dialing could loop back into the DNS matching
// rules, or into a node whose hostname still needs resolving.
func (d DNSPlan) DownloadResolverFor(ref resources.Ref, out Outbounds) string {
	if ref != Direct {
		return d.DefaultResolverID
	}
	definition, found := d.Resolvers[d.DefaultResolverID]
	if !found {
		return d.DefaultResolverID
	}
	if proxied := out.NeedsNodeDNS(definition.Outbound) || !mayUseDirect(out, definition.Outbound); proxied && d.NodeResolverID != "" {
		return d.NodeResolverID
	}
	return d.DefaultResolverID
}

// ResolveDNSPlan validates the DNS policy against one target and assigns the
// four resolver roles. It keeps only role assignment: target-specific wire
// restrictions (escaped paths, non-L3 proxy DNS, single bootstrap pool) stay in
// the emitting adapter.
func ResolveDNSPlan(s generation.FullSnapshot, out Outbounds, defaultUDP func(source.Connection) bool, report Report) DNSPlan {
	plan := DNSPlan{Resolvers: make(map[string]Resolver), DefaultResolverID: s.DefaultResolverID}
	if len(s.Resolvers) == 0 && s.DefaultResolverID == "" && len(s.DNSMatches) == 0 {
		return plan
	}
	for _, resolver := range s.Resolvers {
		address, invalid := resources.ParseDNSResolverAddress(resolver.DNSResolver)
		if _, exists := plan.Resolvers[resolver.ID]; !invalid.OK() || exists || resolver.ID == "" ||
			!out.CanDial(resolver.Outbound, resolver.Protocol == "udp", defaultUDP) {
			report("TARGET_DNS_INCOMPATIBLE", resolver.ID, "dnsPolicyId")
		}
		plan.Resolvers[resolver.ID] = Resolver{Resolver: resolver, Address: address}
	}
	if plan.Resolvers[s.DefaultResolverID].Address == nil {
		report("TARGET_DNS_INCOMPATIBLE", s.DefaultResolverID, "dnsPolicyId")
	}
	for _, match := range s.DNSMatches {
		if plan.Resolvers[match.ResolverID].Address == nil || len(match.Conditions) == 0 {
			report("TARGET_DNS_INCOMPATIBLE", match.ResolverID, "dnsPolicyId")
		}
	}
	plan.NodeResolverID = nodeResolverID(s, plan.Resolvers, out)
	plan.BootstrapResolverID = bootstrapResolverID(s, plan.Resolvers, plan.NodeResolverID)
	plan.DownloadResolverID = plan.DownloadResolverFor(Direct, out)
	for _, resolver := range s.Resolvers {
		if code := plan.PathIssue(resolver.ID, out); code != "" {
			report(code, resolver.ID, "dnsPolicyId")
		}
		// An IP-literal endpoint never consults a domain resolver at runtime.
		if item := plan.Resolvers[resolver.ID]; resolver.BootstrapID != "" && item.Address != nil && IPLiteral(item.Address.Hostname()) {
			report("TARGET_DNS_INCOMPATIBLE", resolver.ID, "dnsPolicyId")
		}
	}
	return plan
}

// nodeResolverID walks the default resolver's bootstrap chain and then falls
// back to a direct resolver when that chain still needs node DNS. Picking a
// proxied default resolver (for example in whitelist mode) must not make proxy
// dialing resolve its own server hostname through itself.
func nodeResolverID(s generation.FullSnapshot, resolvers map[string]Resolver, out Outbounds) string {
	id := s.DefaultResolverID
	seen := make(map[string]bool)
	for next := resolvers[id].BootstrapID; next != "" && !seen[next]; next = resolvers[next].BootstrapID {
		seen[next] = true
		id = next
	}
	if nodeResolver, found := resolvers[id]; found && out.NeedsNodeDNS(nodeResolver.Outbound) {
		best := ""
		for _, resolver := range s.Resolvers {
			item := resolvers[resolver.ID]
			if item.Address == nil || out.NeedsNodeDNS(item.Outbound) {
				continue
			}
			if IPLiteral(item.Address.Hostname()) {
				best = resolver.ID
				break
			}
			if best == "" {
				best = resolver.ID
			}
		}
		if best != "" {
			id = best
		}
	}
	return id
}

// bootstrapResolverID names the resolver that bootstraps every host-based
// resolver. A domain-based resolver's declared bootstrap wins because it is the
// only endpoint the target can reach without any DNS; otherwise the first
// IP-literal resolver is used, preferring the node resolver so node and
// bootstrap traffic share one already-trusted endpoint.
func bootstrapResolverID(s generation.FullSnapshot, resolvers map[string]Resolver, nodeResolverID string) string {
	for _, resolver := range s.Resolvers {
		item := resolvers[resolver.ID]
		if resolver.BootstrapID == "" || item.Address == nil || IPLiteral(item.Address.Hostname()) {
			continue
		}
		return resolver.BootstrapID
	}
	if item, found := resolvers[nodeResolverID]; found && item.Address != nil && IPLiteral(item.Address.Hostname()) {
		return nodeResolverID
	}
	for _, resolver := range s.Resolvers {
		if item := resolvers[resolver.ID]; item.Address != nil && IPLiteral(item.Address.Hostname()) {
			return resolver.ID
		}
	}
	return ""
}

// PathIssue reports why one resolver cannot be reached, or "" when it can.
// Walking both the explicit bootstrap edge and the implicit "my outbound needs
// node DNS" edge is what makes a bootstrap cycle visible.
func (d DNSPlan) PathIssue(id string, out Outbounds) string {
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
		if out.NeedsNodeDNS(item.Outbound) && d.NodeResolverID != "" {
			if code := visit(d.NodeResolverID); code != "" {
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

// UsesRemoteDNSMatch reports whether resolving host through matches reaches a
// remote or geo rule set before any matching literal atom.
func UsesRemoteDNSMatch(host string, matches []generation.DNSMatch) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, match := range matches {
		for _, condition := range match.Conditions {
			switch condition.Kind {
			case generation.ConditionAtom:
				atom := *condition.Atom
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
			case generation.ConditionRemote, generation.ConditionGeo:
				return true
			}
		}
	}
	return false
}
