package shared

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
		address, invalid := resources.ParseDNSResolverAddress(resolver.DNSResolver)
		if _, exists := dns.Resolvers[resolver.ID]; !invalid.OK() || exists || resolver.ID == "" ||
			!out.CanDial(resolver.Outbound, resolver.Protocol == "udp", defaultUDP) {
			report("TARGET_DNS_INCOMPATIBLE", resolver.ID, "dnsPolicyId")
		}
		dns.Resolvers[resolver.ID] = Resolver{Resolver: resolver, Address: address}
	}
	if dns.Resolvers[s.DefaultResolverID].Address == nil {
		report("TARGET_DNS_INCOMPATIBLE", s.DefaultResolverID, "dnsPolicyId")
	}
	for _, match := range s.DNSMatches {
		if dns.Resolvers[match.ResolverID].Address == nil || len(match.Conditions) == 0 {
			report("TARGET_DNS_INCOMPATIBLE", match.ResolverID, "dnsPolicyId")
		}
	}
	// NodeResolver resolves proxy server hostnames (Mihomo proxy-server-nameserver /
	// sing-box default_domain_resolver). Start from the default resolver's
	// bootstrap chain; if that still depends on node DNS (for example when the
	// user picks a proxied default resolver in whitelist mode), fall back to a
	// direct resolver in the same policy so proxy dialing does not self-loop.
	seen := make(map[string]bool)
	for next := dns.Resolvers[dns.NodeResolver].BootstrapID; next != "" && !seen[next]; next = dns.Resolvers[next].BootstrapID {
		seen[next] = true
		dns.NodeResolver = next
	}
	if nodeRes, ok := dns.Resolvers[dns.NodeResolver]; ok && out.NeedsNodeDNS(nodeRes.Outbound) {
		bestID := ""
		for _, r := range s.Resolvers {
			item := dns.Resolvers[r.ID]
			if item.Address == nil || out.NeedsNodeDNS(item.Outbound) {
				continue
			}
			if IPLiteral(item.Address.Hostname()) {
				bestID = r.ID
				break
			}
			if bestID == "" {
				bestID = r.ID
			}
		}
		if bestID != "" {
			dns.NodeResolver = bestID
		}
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
	Set      resources.RuleSet
	Rule     *RemoteRule
	Geo      *resources.GeoRule
	Outbound resources.Ref
	Address  *url.URL
}

type RemoteRule = resources.RemoteRule

// ResolveProviders uses existing explicit bindings because remote rule payloads
// have no independent download field. Download traffic bypasses routing rules.
// Geo entries only exist for sing-box, which materializes them as .srs sets.
func ResolveProviders(s generation.FullSnapshot, out Outbounds, dns DNS, target string, formats map[string]string, report Report) []Provider {
	providers := make(map[string]Provider)
	var ordered []Provider
	mayUseDirect := func(ref resources.Ref) bool {
		return out.Any(ref, func(item resources.Ref, _ source.Connection) bool { return item == Direct })
	}
	proxyDownloadOutbound := func() (resources.Ref, bool) {
		usable := func(ref resources.Ref) bool {
			return out.CanDial(ref, false, nil) && !mayUseDirect(ref)
		}
		for i := len(s.Routes) - 1; i >= 0; i-- {
			if s.Routes[i].Final && usable(s.Routes[i].Outbound) {
				return s.Routes[i].Outbound, true
			}
		}
		for _, route := range s.Routes {
			if usable(route.Outbound) {
				return route.Outbound, true
			}
		}
		for _, resolver := range s.Resolvers {
			if usable(resolver.Outbound) {
				return resolver.Outbound, true
			}
		}
		for _, group := range s.Groups {
			ref := resources.Ref{Kind: "group", ID: group.ID}
			if usable(ref) {
				return ref, true
			}
		}
		for _, node := range s.Nodes {
			ref := resources.Ref{Kind: "node", ID: node.NodeID}
			if usable(ref) {
				return ref, true
			}
		}
		return resources.Ref{}, false
	}
	add := func(set resources.RuleSet, ref resources.Ref, forDNS bool) {
		explicitDownload := set.DownloadOutbound != nil
		if explicitDownload {
			ref = *set.DownloadOutbound
		}
		var rule *RemoteRule
		var geo *resources.GeoRule
		raw := ""
		code := "REMOTE_RULE_INCOMPATIBLE"
		if set.Geo != nil {
			if target != "singbox" {
				return
			}
			geo = set.Geo
			raw = s.Geo.SingboxGeoURL(geo)
			code = "TARGET_RULE_INCOMPATIBLE"
			if forDNS {
				code = "TARGET_DNS_INCOMPATIBLE"
			}
			if raw == "" || !validGeoDownloadURL(raw) {
				report(code, set.ID, "rules")
				return
			}
		} else {
			rule = set.RemoteFor(target)
			if rule == nil || set.ID == "" || formats[rule.Format] == "" ||
				(rule.MatchKind != "domain" && rule.MatchKind != "ip" && rule.MatchKind != "mixed") {
				report(code, set.ID, "rules")
				return
			}
			raw = rule.URL
			if rule.Format == "mihomo_mrs" && rule.MatchKind == "mixed" {
				report(code, set.ID, "rules")
				return
			}
			if !validRemoteDownloadURL(raw) {
				report(code, set.ID, "rules")
				return
			}
		}
		address, err := url.Parse(raw)
		if err != nil {
			report(code, set.ID, "rules")
			return
		}
		if port := address.Port(); port != "" || strings.HasSuffix(address.Host, ":") {
			if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
				report(code, set.ID, "rules")
				return
			}
		}
		if old, seen := providers[set.ID]; seen {
			if (old.Rule == nil) != (rule == nil) || (rule != nil && *old.Rule != *rule) ||
				(old.Geo == nil) != (geo == nil) || (geo != nil && *old.Geo != *geo) {
				report(code, set.ID, "rules")
			}
			return
		}
		if !explicitDownload && mayUseDirect(ref) && !IPLiteral(address.Hostname()) && UsesRemoteDNSMatch(address.Hostname(), s.DNSMatches) {
			if proxyRef, ok := proxyDownloadOutbound(); ok {
				ref = proxyRef
			}
		}
		if !out.CanDial(ref, false, nil) {
			report("REMOTE_RULE_DOWNLOAD_OUTBOUND_REQUIRED", set.ID, "rules")
			return
		}
		needsBootstrap := out.NeedsNodeDNS(ref) || !IPLiteral(address.Hostname())
		if needsBootstrap && s.DefaultResolverID != "" && dns.NodeResolver != "" {
			if dns.PathIssue(dns.NodeResolver, out) == "DNS_BOOTSTRAP_CYCLE" ||
				(!IPLiteral(address.Hostname()) && dns.PathIssue(s.DefaultResolverID, out) == "DNS_BOOTSTRAP_CYCLE") {
				report("REMOTE_RULE_BOOTSTRAP_CYCLE", set.ID, "rules")
				return
			}
		}
		provider := Provider{Set: set, Rule: rule, Geo: geo, Outbound: ref, Address: address}
		providers[set.ID] = provider
		ordered = append(ordered, provider)
	}
	// Prefer the first explicitly reachable routing binding, including when
	// an earlier classification uses the same rule set to reject traffic.
	for _, route := range s.Routes {
		if !out.CanDial(route.Outbound, false, nil) {
			continue
		}
		for _, condition := range route.Conditions {
			if condition.Kind != generation.ConditionAtom {
				add(*condition.Set, route.Outbound, false)
			}
		}
	}
	for _, match := range s.DNSMatches {
		for _, condition := range match.Conditions {
			switch condition.Kind {
			case generation.ConditionRemote:
				remote := *condition.Set
				if rule := remote.RemoteFor(target); rule == nil || !remote.RemoteDNSApplicable() {
					report("TARGET_DNS_INCOMPATIBLE", remote.ID, "dnsPolicyId")
					continue
				}
				// Reuse the download path chosen at the first routing use, if any.
				ref := dns.Resolvers[match.ResolverID].Outbound
				if existing, found := providers[remote.ID]; found {
					ref = existing.Outbound
				}
				add(remote, ref, true)
			case generation.ConditionGeo:
				geo := *condition.Set
				if geo.Geo == nil || geo.Geo.Kind != "geosite" {
					report("TARGET_DNS_INCOMPATIBLE", geo.ID, "dnsPolicyId")
					continue
				}
				ref := dns.Resolvers[match.ResolverID].Outbound
				if existing, found := providers[geo.ID]; found {
					ref = existing.Outbound
				}
				add(geo, ref, true)
			}
		}
	}
	fallbackOutbound := func() (resources.Ref, bool) {
		for i := len(s.Routes) - 1; i >= 0; i-- {
			if s.Routes[i].Final && out.CanDial(s.Routes[i].Outbound, false, nil) {
				return s.Routes[i].Outbound, true
			}
		}
		for _, route := range s.Routes {
			if out.CanDial(route.Outbound, false, nil) {
				return route.Outbound, true
			}
		}
		return resources.Ref{}, false
	}
	for _, route := range s.Routes {
		if out.CanDial(route.Outbound, false, nil) {
			continue
		}
		ref := route.Outbound
		if fb, ok := fallbackOutbound(); ok {
			ref = fb
		}
		for _, condition := range route.Conditions {
			if condition.Kind != generation.ConditionAtom {
				add(*condition.Set, ref, false)
			}
		}
	}
	return ordered
}

// UsesRemoteDNSMatch reports whether resolving host through s.DNSMatches
// reaches a remote or geo rule set before any matching literal atom.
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

func validRemoteDownloadURL(raw string) bool {
	address, err := url.Parse(raw)
	return err == nil && validHost(address.Hostname()) && address.User == nil && !strings.Contains(raw, "#") &&
		(address.Scheme == "http" || address.Scheme == "https") && len(raw) <= 8192 && !strings.Contains(raw, "{tag}")
}

func validGeoDownloadURL(raw string) bool {
	if len(raw) > 2048 || strings.ContainsAny(raw, " \t\r\n#") {
		return false
	}
	address, err := url.Parse(raw)
	return err == nil && address.Hostname() != "" && address.User == nil && address.Fragment == "" &&
		(address.Scheme == "http" || address.Scheme == "https")
}

func ValidRoutes(s generation.FullSnapshot, format string) bool {
	if s.Target.Format != format {
		return false
	}
	// A configuration with no routing policy binding compiles an empty rule
	// set; the target keeps its native default behavior.
	if len(s.Routes) == 0 {
		return true
	}
	for index, r := range s.Routes {
		if r.Final != (index == len(s.Routes)-1) || r.Final && len(r.Conditions) > 0 {
			return false
		}
		for _, condition := range r.Conditions {
			switch condition.Kind {
			case generation.ConditionAtom:
				if condition.Atom == nil {
					return false
				}
			case generation.ConditionRemote, generation.ConditionGeo:
				if condition.Set == nil {
					return false
				}
			default:
				return false
			}
		}
	}
	return true
}

func ValidDNSAtom(atom resources.RuleAtom) bool {
	return slices.Contains([]string{"domain", "suffix", "keyword"}, atom.Kind) && resources.ValidRuleAtom(atom)
}
