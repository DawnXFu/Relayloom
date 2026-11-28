package resources

import (
	"net/netip"
	"net/url"
	"slices"
)

type DNSResolver struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Protocol      string `json:"protocol"`
	Address       string `json:"address"`
	BootstrapID   string `json:"bootstrapId,omitempty"`
	RequirementID string `json:"requirementId"`
}

type DNSRequirement struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type DNSMatch struct {
	RuleSetID  string `json:"ruleSetId"`
	ResolverID string `json:"resolverId"`
}

type DNSPolicy struct {
	ID                string           `json:"id"`
	Name              string           `json:"name"`
	Revision          string           `json:"revision"`
	Resolvers         []DNSResolver    `json:"resolvers"`
	Requirements      []DNSRequirement `json:"requirements"`
	Matches           []DNSMatch       `json:"matches"`
	DefaultResolverID string           `json:"defaultResolverId"`
}

func (g RuleGraph) ValidateDNS(policy DNSPolicy, previous *DNSPolicy) string {
	if !validRuleName(policy.Name) || len(policy.Resolvers) > 100 || len(policy.Requirements) > 100 || len(policy.Matches) > 1000 {
		return "INVALID_INPUT"
	}
	requirements := make(map[string]bool)
	for _, item := range policy.Requirements {
		if item.ID == "" || requirements[item.ID] || !validRuleName(item.Name) {
			return "INVALID_DNS_REQUIREMENT"
		}
		requirements[item.ID] = true
	}
	resolvers := make(map[string]DNSResolver)
	for _, item := range policy.Resolvers {
		if item.ID == "" || resolvers[item.ID].ID != "" || !validRuleName(item.Name) || !requirements[item.RequirementID] {
			return "INVALID_DNS_RESOLVER"
		}
		if _, code := ParseDNSResolverAddress(item); code != "" {
			return code
		}
		resolvers[item.ID] = item
	}
	if resolvers[policy.DefaultResolverID].ID == "" {
		return "DEFAULT_DNS_RESOLVER_REQUIRED"
	}
	for id := range resolvers {
		seen := map[string]bool{id: true}
		for next := resolvers[id].BootstrapID; next != ""; next = resolvers[next].BootstrapID {
			if seen[next] {
				return "DNS_BOOTSTRAP_CYCLE"
			}
			if resolvers[next].ID == "" {
				return "INVALID_DNS_BOOTSTRAP"
			}
			seen[next] = true
		}
	}
	for _, item := range policy.Matches {
		if resolvers[item.ResolverID].ID == "" {
			return "INVALID_DNS_RESOLVER"
		}
		var previousIDs []string
		if previous != nil && slices.Contains(previous.Matches, item) {
			previousIDs = []string{item.RuleSetID}
		}
		if code := g.ValidatePolicyRuleSets(policy.ID, []string{item.RuleSetID}, previousIDs, true); code != "" {
			return code
		}
	}
	return ""
}

func ParseDNSResolverAddress(item DNSResolver) (*url.URL, string) {
	if len(item.Address) == 0 || len(item.Address) > 2048 {
		return nil, "INVALID_DNS_ADDRESS"
	}
	address, err := url.Parse(item.Protocol + "://" + item.Address)
	if err != nil || address.Hostname() == "" || address.User != nil || address.Fragment != "" || address.RawQuery != "" || address.ForceQuery {
		return nil, "INVALID_DNS_ADDRESS"
	}
	if port := address.Port(); port != "" {
		if endpoint, err := netip.ParseAddrPort("127.0.0.1:" + port); err != nil || endpoint.Port() == 0 {
			return nil, "INVALID_DNS_ADDRESS"
		}
	}
	ip, ipErr := netip.ParseAddr(address.Hostname())
	if ipErr == nil && ip.Zone() != "" {
		return nil, "INVALID_DNS_ADDRESS"
	}
	if ipErr != nil && !ValidRuleAtom(RuleAtom{Kind: "domain", Value: address.Hostname()}) {
		return nil, "INVALID_DNS_ADDRESS"
	}
	switch item.Protocol {
	case "udp", "tcp", "tls":
		if address.Path != "" {
			return nil, "INVALID_DNS_ADDRESS"
		}
	case "https":
		if address.Path == "" {
			return nil, "INVALID_DNS_ADDRESS"
		}
	default:
		return nil, "UNSUPPORTED_DNS_PROTOCOL"
	}
	if ipErr != nil && item.BootstrapID == "" {
		return nil, "DNS_BOOTSTRAP_REQUIRED"
	}
	return address, ""
}
