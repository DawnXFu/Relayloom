package shared

import (
	"net/url"
	"strconv"
	"strings"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

// Provider is one remote or Geo rule set a target materializes as a provider.
type Provider struct {
	Set      resources.RuleSet
	Rule     *RemoteRule
	Geo      *resources.GeoRule
	Outbound resources.Ref
	Address  *url.URL
}

// RemoteRule names the target-specific remote payload of a rule set.
type RemoteRule = resources.RemoteRule

// ProviderSpec states what one target can materialize and which download-time
// traps it has. Keeping target identity out of the resolver lets both emitters
// share one provider plan.
type ProviderSpec struct {
	// Target selects the target-specific remote payload of a rule set.
	Target string
	// Formats maps the remote formats this target accepts to their wire name.
	Formats map[string]string
	// MaterializeGeo reports whether the target downloads Geo sets as remote
	// providers instead of rendering native GEOSITE/GEOIP rules.
	MaterializeGeo bool
	// CheckDirectDNSMatchLoop rejects a DIRECT download whose hostname is
	// resolved by DNS match rules that depend on this very provider set.
	CheckDirectDNSMatchLoop bool
}

// ResolveProviderPlan collects, validates and orders the providers a target
// needs. Remote rule payloads have no independent download field: they are
// fetched over the download outbound chosen here, which bypasses routing rules.
func ResolveProviderPlan(s generation.FullSnapshot, out Outbounds, dns DNSPlan, spec ProviderSpec, report Report) []Provider {
	planner := &providerPlanner{
		source: s, out: out, dns: dns, spec: spec, report: report,
		providers: make(map[string]Provider),
	}
	planner.collectRouting()
	planner.collectDNSMatches()
	planner.collectFallbackRouting()
	return planner.ordered
}

// providerPlanner resolves referenced rule sets exactly once, in the order the
// first reference reaches them, so provider order and naming stay deterministic.
type providerPlanner struct {
	source    generation.FullSnapshot
	out       Outbounds
	dns       DNSPlan
	spec      ProviderSpec
	report    Report
	providers map[string]Provider
	ordered   []Provider
}

// collectRouting binds every remote or Geo set a dialable classification
// references. Prefer the first reachable routing binding, including when an
// earlier classification uses the same set to reject traffic.
func (p *providerPlanner) collectRouting() {
	for _, route := range p.source.Routes {
		if !p.out.CanDial(route.Outbound, false, nil) {
			continue
		}
		for _, condition := range route.Conditions {
			if condition.Kind != generation.ConditionAtom {
				p.add(*condition.Set, route.Outbound, false)
			}
		}
	}
}

// collectDNSMatches binds the sets a DNS match consults. Downloads reuse the
// outbound chosen at the first routing use, otherwise the match's resolver
// outbound decides which path can reach the payload.
func (p *providerPlanner) collectDNSMatches() {
	for _, match := range p.source.DNSMatches {
		for _, condition := range match.Conditions {
			switch condition.Kind {
			case generation.ConditionRemote:
				remote := *condition.Set
				if rule := remote.RemoteFor(p.spec.Target); rule == nil || !remote.RemoteDNSApplicable() {
					p.report("TARGET_DNS_INCOMPATIBLE", remote.ID, "dnsPolicyId")
					continue
				}
				ref := p.dns.Resolvers[match.ResolverID].Outbound
				if existing, found := p.providers[remote.ID]; found {
					ref = existing.Outbound
				}
				p.add(remote, ref, true)
			case generation.ConditionGeo:
				geo := *condition.Set
				if geo.Geo == nil || geo.Geo.Kind != "geosite" {
					p.report("TARGET_DNS_INCOMPATIBLE", geo.ID, "dnsPolicyId")
					continue
				}
				ref := p.dns.Resolvers[match.ResolverID].Outbound
				if existing, found := p.providers[geo.ID]; found {
					ref = existing.Outbound
				}
				p.add(geo, ref, true)
			}
		}
	}
}

// collectFallbackRouting keeps a set reachable when its classification outbound
// cannot dial at all: the download falls back to a dialable route instead.
func (p *providerPlanner) collectFallbackRouting() {
	fallback, hasFallback := p.fallbackOutbound()
	for _, route := range p.source.Routes {
		if p.out.CanDial(route.Outbound, false, nil) {
			continue
		}
		ref := route.Outbound
		if hasFallback {
			ref = fallback
		}
		for _, condition := range route.Conditions {
			if condition.Kind != generation.ConditionAtom {
				p.add(*condition.Set, ref, false)
			}
		}
	}
}

// fallbackOutbound prefers the last dialable final route, then any dialable
// route in declared order.
func (p *providerPlanner) fallbackOutbound() (resources.Ref, bool) {
	for i := len(p.source.Routes) - 1; i >= 0; i-- {
		if p.source.Routes[i].Final && p.out.CanDial(p.source.Routes[i].Outbound, false, nil) {
			return p.source.Routes[i].Outbound, true
		}
	}
	for _, route := range p.source.Routes {
		if p.out.CanDial(route.Outbound, false, nil) {
			return route.Outbound, true
		}
	}
	return resources.Ref{}, false
}

// proxyDownloadOutbound picks a pure-proxy outbound for a download that must not
// use DIRECT, because that download is itself resolved by the DNS match rules
// which may depend on the rule set being downloaded.
func (p *providerPlanner) proxyDownloadOutbound() (resources.Ref, bool) {
	s := p.source
	usable := func(ref resources.Ref) bool {
		return p.out.CanDial(ref, false, nil) && !mayUseDirect(p.out, ref)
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

// add validates one referenced rule set and records its download path. A
// configuration-private override owns the decision; the legacy workspace-level
// DownloadOutbound is the read-only fallback for existing SQLite workspaces.
func (p *providerPlanner) add(set resources.RuleSet, ref resources.Ref, forDNS bool) {
	explicit, hasExplicit := p.source.RuleSetDownloads[set.ID]
	if !hasExplicit && set.DownloadOutbound != nil {
		explicit, hasExplicit = *set.DownloadOutbound, true
	}
	if hasExplicit {
		ref = explicit
	}
	var rule *RemoteRule
	var geo *resources.GeoRule
	raw := ""
	code := "REMOTE_RULE_INCOMPATIBLE"
	if set.Geo != nil {
		// Geo entries only materialize as .srs sets; other targets render native
		// GEOSITE/GEOIP rules and need no provider.
		if !p.spec.MaterializeGeo {
			return
		}
		geo = set.Geo
		raw = p.source.Geo.SingboxGeoURL(geo)
		code = "TARGET_RULE_INCOMPATIBLE"
		if forDNS {
			code = "TARGET_DNS_INCOMPATIBLE"
		}
		if raw == "" || !validGeoDownloadURL(raw) {
			p.report(code, set.ID, "rules")
			return
		}
	} else {
		rule = set.RemoteFor(p.spec.Target)
		if rule == nil || set.ID == "" || p.spec.Formats[rule.Format] == "" ||
			(rule.MatchKind != "domain" && rule.MatchKind != "ip" && rule.MatchKind != "mixed") {
			p.report(code, set.ID, "rules")
			return
		}
		raw = rule.URL
		if rule.Format == "mihomo_mrs" && rule.MatchKind == "mixed" {
			p.report(code, set.ID, "rules")
			return
		}
		if !validRemoteDownloadURL(raw) {
			p.report(code, set.ID, "rules")
			return
		}
	}
	address, err := url.Parse(raw)
	if err != nil {
		p.report(code, set.ID, "rules")
		return
	}
	if port := address.Port(); port != "" || strings.HasSuffix(address.Host, ":") {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			p.report(code, set.ID, "rules")
			return
		}
	}
	if old, seen := p.providers[set.ID]; seen {
		if (old.Rule == nil) != (rule == nil) || (rule != nil && *old.Rule != *rule) ||
			(old.Geo == nil) != (geo == nil) || (geo != nil && *old.Geo != *geo) {
			p.report(code, set.ID, "rules")
		}
		return
	}
	host := address.Hostname()
	ipLiteral := IPLiteral(host)
	// A DIRECT download whose hostname is answered by a DNS match rule set may
	// depend on the very rule set being downloaded. Break that loop with a
	// pure-proxy outbound; an explicit override keeps the user's decision.
	if !hasExplicit && mayUseDirect(p.out, ref) && !ipLiteral && UsesRemoteDNSMatch(host, p.source.DNSMatches) {
		if proxyRef, ok := p.proxyDownloadOutbound(); ok {
			ref = proxyRef
		}
	}
	if !p.out.CanDial(ref, false, nil) {
		p.report("REMOTE_RULE_DOWNLOAD_OUTBOUND_REQUIRED", set.ID, "rules")
		return
	}
	// Unified cycle detection: the download must not need the node resolver or
	// the download resolver to traverse this very download path.
	if (p.out.NeedsNodeDNS(ref) || !ipLiteral) && p.source.DefaultResolverID != "" && p.dns.NodeResolverID != "" {
		if p.dns.PathIssue(p.dns.NodeResolverID, p.out) == "DNS_BOOTSTRAP_CYCLE" ||
			(!ipLiteral && p.dns.PathIssue(p.dns.DownloadResolverFor(ref, p.out), p.out) == "DNS_BOOTSTRAP_CYCLE") {
			p.report("REMOTE_RULE_BOOTSTRAP_CYCLE", set.ID, "rules")
			return
		}
	}
	// Mihomo resolves a DIRECT download through its nameserver-policy, so a
	// remote DNS match on the same hostname would loop back into this provider.
	if p.spec.CheckDirectDNSMatchLoop && mayUseDirect(p.out, ref) && !ipLiteral && UsesRemoteDNSMatch(host, p.source.DNSMatches) {
		p.report("REMOTE_RULE_BOOTSTRAP_CYCLE", set.ID, "rules")
		return
	}
	provider := Provider{Set: set, Rule: rule, Geo: geo, Outbound: ref, Address: address}
	p.providers[set.ID] = provider
	p.ordered = append(p.ordered, provider)
}

// mayUseDirect reports whether ref can ever resolve to DIRECT itself.
func mayUseDirect(out Outbounds, ref resources.Ref) bool {
	return out.Any(ref, func(item resources.Ref, _ source.Connection) bool { return item == Direct })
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
