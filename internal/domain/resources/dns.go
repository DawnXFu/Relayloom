package resources

import (
	"net/netip"
	"net/url"
)

type DNSResolver struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Protocol    string `json:"protocol"`
	Address     string `json:"address"`
	BootstrapID string `json:"bootstrapId,omitempty"`
	Outbound    Ref    `json:"outbound"`
}

type DNSMatch struct {
	RuleSetID  string `json:"ruleSetId"`
	ResolverID string `json:"resolverId"`
}

type EmbeddedDNS struct {
	Enabled           bool          `json:"enabled"`
	Resolvers         []DNSResolver `json:"resolvers"`
	Matches           []DNSMatch    `json:"matches"`
	DefaultResolverID string        `json:"defaultResolverId"`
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
