package resources

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
)

// DNSResolver defines a DNS endpoint and its concrete Outbound within the
// owning Configuration.
type DNSResolver struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Protocol    string `json:"protocol"`
	Address     string `json:"address"`
	BootstrapID string `json:"bootstrapId,omitempty"`
	Outbound    *Ref   `json:"outbound,omitempty"`
	OutboundReq string `json:"outboundReq,omitempty"`
}

type DNSMatch struct {
	ID         string   `json:"id,omitempty"`
	RuleSetIDs []string `json:"ruleSetIds"`
	ResolverID string   `json:"resolverId"`
}

// UnmarshalJSON accepts both the current ordered ruleSetIds list and legacy
// single ruleSetId payloads from pre-release local workspaces.
func (m *DNSMatch) UnmarshalJSON(data []byte) error {
	type wire struct {
		ID         string   `json:"id,omitempty"`
		RuleSetIDs []string `json:"ruleSetIds"`
		RuleSetID  string   `json:"ruleSetId"`
		ResolverID string   `json:"resolverId"`
	}
	var raw wire
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	m.ID = raw.ID
	m.ResolverID = raw.ResolverID
	if len(raw.RuleSetIDs) > 0 {
		m.RuleSetIDs = raw.RuleSetIDs
	} else if raw.RuleSetID != "" {
		m.RuleSetIDs = []string{raw.RuleSetID}
	} else {
		m.RuleSetIDs = nil
	}
	return nil
}

// CloneDNSMatches deep-copies matches including their ordered RuleSetIDs slice.
func CloneDNSMatches(matches []DNSMatch) []DNSMatch {
	if len(matches) == 0 {
		return nil
	}
	out := make([]DNSMatch, len(matches))
	for i, match := range matches {
		match.RuleSetIDs = slices.Clone(match.RuleSetIDs)
		out[i] = match
	}
	return out
}

type DNSDefinition struct {
	Enabled           bool          `json:"enabled"`
	Resolvers         []DNSResolver `json:"resolvers"`
	Matches           []DNSMatch    `json:"matches"`
	DefaultResolverID string        `json:"defaultResolverId"`
}

// DnsPolicy is a configuration-private DNS policy owned 1:1 by a Configuration.
type DnsPolicy struct {
	ID              string        `json:"id"`
	ConfigID        string        `json:"configId"`
	Name            string        `json:"name"`
	Revision        string        `json:"revision"`
	Mode            string        `json:"mode"` // "follow" | "local"
	LocalDNS        DNSDefinition `json:"localDns"`
	SubscriptionDNS DNSDefinition `json:"subscriptionDns"`
	Origin          *PolicyOrigin `json:"origin,omitempty"`
	UpdatedAt       string        `json:"updatedAt"`
}

// ReconnectOutbounds rewrites private group/node outbound references when
// cloning a configuration and its private DNS policy.
func (p *DnsPolicy) ReconnectOutbounds(ids map[string]string) {
	remap := func(resolvers []DNSResolver) {
		for i := range resolvers {
			if resolvers[i].Outbound != nil && resolvers[i].Outbound.Kind != "builtin" {
				if next := ids[resolvers[i].Outbound.ID]; next != "" {
					cp := *resolvers[i].Outbound
					cp.ID = next
					resolvers[i].Outbound = &cp
				}
			}
		}
	}
	remap(p.LocalDNS.Resolvers)
	remap(p.SubscriptionDNS.Resolvers)
}

// EffectiveDNS projects the active DNS definition for the policy's mode.
func (p DnsPolicy) EffectiveDNS() (DNSDefinition, error) {
	if hasDuplicateResolverIDsAcrossLayers(p.LocalDNS.Resolvers, p.SubscriptionDNS.Resolvers) {
		return DNSDefinition{}, &PolicyError{Code: "DUPLICATE_POLICY_ITEM_ID", Err: ErrDuplicateItemID}
	}
	switch p.Mode {
	case PolicyFollow:
		if p.Origin == nil || !p.SubscriptionDNS.Enabled || len(p.SubscriptionDNS.Resolvers) == 0 || p.SubscriptionDNS.DefaultResolverID == "" {
			return DNSDefinition{}, &PolicyError{Code: "POLICY_UPSTREAM_EMPTY", Err: ErrPolicyUpstreamEmpty}
		}
		return p.SubscriptionDNS, nil
	case DNSLocal:
		if !p.LocalDNS.Enabled || p.LocalDNS.DefaultResolverID == "" || len(p.LocalDNS.Resolvers) == 0 {
			return DNSDefinition{}, &PolicyError{Code: "DEFAULT_DNS_RESOLVER_REQUIRED", Err: ErrLocalDNS}
		}
		return p.LocalDNS, nil
	default:
		return DNSDefinition{}, &PolicyError{Code: "INVALID_DNS_RESOLVER", Err: ErrDNSMode}
	}
}

// CloneDNSDefinitionWithNewIDs clones a DNSDefinition while allocating fresh
// resolver IDs so copying upstream DNS into LocalDNS never collides with
// SubscriptionDNS resolver IDs.
func CloneDNSDefinitionWithNewIDs(def DNSDefinition, allocate func() (string, error)) (DNSDefinition, map[string]string, error) {
	idMap := make(map[string]string, len(def.Resolvers))
	for _, r := range def.Resolvers {
		if r.ID == "" {
			continue
		}
		nextID, err := allocate()
		if err != nil {
			return DNSDefinition{}, nil, err
		}
		idMap[r.ID] = nextID
	}
	cloned := DNSDefinition{
		Enabled:           def.Enabled,
		DefaultResolverID: idMap[def.DefaultResolverID],
		Resolvers:         make([]DNSResolver, len(def.Resolvers)),
		Matches:           make([]DNSMatch, len(def.Matches)),
	}
	for i, r := range def.Resolvers {
		r.ID = idMap[r.ID]
		if r.BootstrapID != "" {
			if mapped := idMap[r.BootstrapID]; mapped != "" {
				r.BootstrapID = mapped
			}
		}
		cloned.Resolvers[i] = r
	}
	for i, m := range def.Matches {
		if mapped := idMap[m.ResolverID]; mapped != "" {
			m.ResolverID = mapped
		}
		m.RuleSetIDs = slices.Clone(m.RuleSetIDs)
		cloned.Matches[i] = m
	}
	return cloned, idMap, nil
}

func hasDuplicateResolverIDsAcrossLayers(local, subscription []DNSResolver) bool {
	localIDs := make(map[string]bool, len(local))
	for _, r := range local {
		if r.ID != "" {
			localIDs[r.ID] = true
		}
	}
	for _, r := range subscription {
		if r.ID != "" && localIDs[r.ID] {
			return true
		}
	}
	return false
}

// DnsPolicyOptions carries the previously saved policy (so unchanged historical
// rule-set matches and outbounds stay valid) and the owning configuration's Scope.
type DnsPolicyOptions struct {
	Previous *DnsPolicy
	Scope    *Scope
}

// ValidateDnsPolicy validates a workspace-level DnsPolicy.
func ValidateDnsPolicy(policy DnsPolicy, ruleSets map[string]RuleSet, options DnsPolicyOptions) ValidationResult {
	if !validRuleName(policy.Name) ||
		len(policy.LocalDNS.Resolvers) > 100 || len(policy.LocalDNS.Matches) > 1000 ||
		len(policy.SubscriptionDNS.Resolvers) > 100 || len(policy.SubscriptionDNS.Matches) > 1000 {
		return invalidIssue("INVALID_INPUT", "name")
	}
	switch policy.Mode {
	case PolicyFollow, DNSLocal:
	default:
		return invalidIssue("INVALID_INPUT", "mode")
	}
	localIDs := make(map[string]bool, len(policy.LocalDNS.Resolvers))
	for index, r := range policy.LocalDNS.Resolvers {
		if r.ID == "" || localIDs[r.ID] {
			return invalidIssue("INVALID_DNS_RESOLVER", fmt.Sprintf("localDns.resolvers[%d]", index))
		}
		localIDs[r.ID] = true
	}
	subIDs := make(map[string]bool, len(policy.SubscriptionDNS.Resolvers))
	for index, r := range policy.SubscriptionDNS.Resolvers {
		if r.ID == "" || subIDs[r.ID] {
			return invalidIssue("INVALID_DNS_RESOLVER", fmt.Sprintf("subscriptionDns.resolvers[%d]", index))
		}
		if localIDs[r.ID] {
			return invalidIssue("DUPLICATE_POLICY_ITEM_ID", fmt.Sprintf("subscriptionDns.resolvers[%d]", index))
		}
		subIDs[r.ID] = true
	}
	var prevLocal, prevSub DNSDefinition
	if options.Previous != nil {
		prevLocal = options.Previous.LocalDNS
		prevSub = options.Previous.SubscriptionDNS
	}
	switch policy.Mode {
	case PolicyFollow:
		if policy.Origin == nil || !policy.SubscriptionDNS.Enabled ||
			len(policy.SubscriptionDNS.Resolvers) == 0 || policy.SubscriptionDNS.DefaultResolverID == "" {
			return invalidIssue("POLICY_UPSTREAM_EMPTY", "subscriptionDns")
		}
		if result := validateDNSLayer(policy.SubscriptionDNS, prevSub, ruleSets, options.Scope, true, "subscriptionDns"); !result.OK() {
			return result
		}
		if policy.LocalDNS.Enabled || len(policy.LocalDNS.Resolvers) > 0 || len(policy.LocalDNS.Matches) > 0 {
			if result := validateDNSLayer(policy.LocalDNS, prevLocal, ruleSets, options.Scope, false, "localDns"); !result.OK() {
				return result
			}
		}
	case DNSLocal:
		if !policy.LocalDNS.Enabled || len(policy.LocalDNS.Resolvers) == 0 {
			return invalidIssue("DEFAULT_DNS_RESOLVER_REQUIRED", "localDns")
		}
		if policy.LocalDNS.DefaultResolverID == "" {
			return invalidIssue("DEFAULT_DNS_RESOLVER_REQUIRED", "localDns.defaultResolverId")
		}
		if result := validateDNSLayer(policy.LocalDNS, prevLocal, ruleSets, options.Scope, true, "localDns"); !result.OK() {
			return result
		}
		if policy.SubscriptionDNS.Enabled || len(policy.SubscriptionDNS.Resolvers) > 0 {
			if result := validateDNSLayer(policy.SubscriptionDNS, prevSub, ruleSets, options.Scope, false, "subscriptionDns"); !result.OK() {
				return result
			}
		}
	}
	return ValidationResult{}
}

// DNSDefinitionOptions carries the previously saved definition for tolerance
// of unchanged historical rule-set matches.
type DNSDefinitionOptions struct {
	Previous DNSDefinition
	Scope    *Scope
}

func ValidateDNSDefinition(dns DNSDefinition, ruleSets map[string]RuleSet, options DNSDefinitionOptions) ValidationResult {
	return validateDNSLayer(dns, options.Previous, ruleSets, options.Scope, true, "")
}

func validateDNSLayer(dns, previous DNSDefinition, ruleSets map[string]RuleSet, scope *Scope, requireDefault bool, prefix string) ValidationResult {
	path := func(field string) string {
		if prefix == "" {
			return field
		}
		return prefix + "." + field
	}
	if len(dns.Resolvers) > 100 || len(dns.Matches) > 1000 {
		return invalidIssue("INVALID_INPUT", path("resolvers"))
	}
	prevResolvers := make(map[string]DNSResolver, len(previous.Resolvers))
	for _, item := range previous.Resolvers {
		prevResolvers[item.ID] = item
	}
	resolvers := make(map[string]DNSResolver, len(dns.Resolvers))
	parsedAddresses := make(map[string]*url.URL, len(dns.Resolvers))
	for index, item := range dns.Resolvers {
		itemPath := fmt.Sprintf("%s[%d]", path("resolvers"), index)
		if item.ID == "" || resolvers[item.ID].ID != "" {
			return invalidIssue("INVALID_DNS_RESOLVER", itemPath)
		}
		if !validRuleName(item.Name) {
			return invalidIssue("INVALID_DNS_RESOLVER", itemPath+".name")
		}
		parsedURL, result := ParseDNSResolverAddress(item)
		if !result.OK() {
			// A missing bootstrap is a bootstrapId problem even though the
			// parser notices it while resolving the address.
			field := itemPath + ".address"
			if result.Code() == "DNS_BOOTSTRAP_REQUIRED" {
				field = itemPath + ".bootstrapId"
			}
			return withPath(result, field)
		}
		parsedAddresses[item.ID] = parsedURL
		if !validDNSOutboundReq(item.OutboundReq) {
			return invalidIssue("INVALID_DNS_REQUIREMENT", itemPath+".outboundReq")
		}
		if scope != nil && item.Outbound != nil && (item.Outbound.Kind != "" || item.Outbound.ID != "") {
			prevRes, hadPrev := prevResolvers[item.ID]
			unchanged := hadPrev && prevRes.Outbound != nil && *prevRes.Outbound == *item.Outbound
			if !unchanged && !ValidDNSOutbound(*item.Outbound, *scope) {
				return refIssue("INVALID_BINDING", itemPath+".outbound", *item.Outbound)
			}
		}
		resolvers[item.ID] = item
	}
	if requireDefault && resolvers[dns.DefaultResolverID].ID == "" {
		return invalidIssue("DEFAULT_DNS_RESOLVER_REQUIRED", path("defaultResolverId"))
	}
	if dns.DefaultResolverID != "" && resolvers[dns.DefaultResolverID].ID == "" {
		return invalidIssue("DEFAULT_DNS_RESOLVER_REQUIRED", path("defaultResolverId"))
	}
	for index, item := range dns.Resolvers {
		seen := map[string]bool{item.ID: true}
		for next := item.BootstrapID; next != ""; next = resolvers[next].BootstrapID {
			if seen[next] {
				return invalidIssue("DNS_BOOTSTRAP_CYCLE", fmt.Sprintf("%s[%d].bootstrapId", path("resolvers"), index))
			}
			if resolvers[next].ID == "" {
				return invalidIssue("INVALID_DNS_BOOTSTRAP", fmt.Sprintf("%s[%d].bootstrapId", path("resolvers"), index))
			}
			seen[next] = true
		}
		if item.BootstrapID != "" {
			if addr := parsedAddresses[item.ID]; addr != nil {
				if _, ipErr := netip.ParseAddr(addr.Hostname()); ipErr == nil {
					return invalidIssue("INVALID_DNS_BOOTSTRAP", fmt.Sprintf("%s[%d].bootstrapId", path("resolvers"), index))
				}
			}
		}
	}
	type matchRefKey struct {
		resolverID string
		ruleSetID  string
	}
	prevMatches := make(map[matchRefKey]bool, len(previous.Matches))
	for _, item := range previous.Matches {
		for _, rsID := range item.RuleSetIDs {
			prevMatches[matchRefKey{resolverID: item.ResolverID, ruleSetID: rsID}] = true
		}
	}
	for index, item := range dns.Matches {
		itemPath := fmt.Sprintf("%s[%d]", path("matches"), index)
		if resolvers[item.ResolverID].ID == "" {
			return invalidIssue("INVALID_DNS_RESOLVER", itemPath+".resolverId")
		}
		if len(item.RuleSetIDs) == 0 {
			return invalidIssue("INVALID_REFERENCE", itemPath+".ruleSetIds")
		}
		for _, rsID := range item.RuleSetIDs {
			set, ok := ruleSets[rsID]
			if !ok {
				if prevMatches[matchRefKey{resolverID: item.ResolverID, ruleSetID: rsID}] {
					continue
				}
				return invalidIssue("INVALID_REFERENCE", itemPath+".ruleSetIds")
			}
			if !set.DNSApplicable() {
				return invalidIssue("DNS_RULE_INAPPLICABLE", itemPath+".ruleSetIds")
			}
		}
	}
	return ValidationResult{}
}

func validDNSOutboundReq(req string) bool {
	switch req {
	case "", "required", "builtin:DIRECT":
		return true
	default:
		return false
	}
}

// ParseDNSResolverAddress parses and validates a resolver address. The
// returned issue has no Path; the enclosing validator attaches the field.
func ParseDNSResolverAddress(item DNSResolver) (*url.URL, ValidationResult) {
	dnsAddress := func() (*url.URL, ValidationResult) {
		return nil, invalidIssue("INVALID_DNS_ADDRESS", "")
	}
	if len(item.Address) == 0 || len(item.Address) > 2048 {
		return dnsAddress()
	}
	address, err := url.Parse(item.Protocol + "://" + item.Address)
	if err != nil || address.Hostname() == "" || address.User != nil || address.Fragment != "" || address.RawQuery != "" || address.ForceQuery {
		return dnsAddress()
	}
	if port := address.Port(); port != "" {
		if endpoint, err := netip.ParseAddrPort("127.0.0.1:" + port); err != nil || endpoint.Port() == 0 {
			return dnsAddress()
		}
	}
	ip, ipErr := netip.ParseAddr(address.Hostname())
	if ipErr == nil && ip.Zone() != "" {
		return dnsAddress()
	}
	if ipErr != nil && !ValidRuleAtom(RuleAtom{Kind: "domain", Value: address.Hostname()}) {
		return dnsAddress()
	}
	switch item.Protocol {
	case "udp", "tcp", "tls":
		if address.Path != "" {
			return dnsAddress()
		}
	case "https":
		if address.Path == "" {
			return dnsAddress()
		}
	default:
		return nil, invalidIssue("UNSUPPORTED_DNS_PROTOCOL", "")
	}
	if ipErr != nil && item.BootstrapID == "" {
		return nil, invalidIssue("DNS_BOOTSTRAP_REQUIRED", "")
	}
	return address, ValidationResult{}
}

// DNSOutboundReqForRef derives a logical OutboundReq hint from a concrete Ref.
func DNSOutboundReqForRef(ref Ref) string {
	if ref.Kind == "builtin" && ref.ID == "DIRECT" {
		return "builtin:DIRECT"
	}
	return "required"
}

// OutboundHintForRef derives a logical display hint from a concrete Ref.
func OutboundHintForRef(ref Ref) string {
	if ref.Kind == "builtin" {
		return ref.ID
	}
	return ""
}
