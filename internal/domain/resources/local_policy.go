package resources

import "errors"

const (
	PolicyFollow   = "follow"
	RoutingOverlay = "overlay"
	RoutingReplace = "replace"
	DNSLocal       = "local"
)

type LocalPolicy struct {
	RoutingMode         string          `json:"routingMode"`
	SubscriptionRouting EmbeddedRouting `json:"subscriptionRouting"`
	LocalRouting        EmbeddedRouting `json:"localRouting"`
	DNSMode             string          `json:"dnsMode"`
	SubscriptionDNS     EmbeddedDNS     `json:"subscriptionDns"`
	LocalDNS            EmbeddedDNS     `json:"localDns"`
}

var (
	ErrRoutingMode = errors.New("invalid routing mode")
	ErrRoutingRule = errors.New("routing rule requires a condition or a single terminal fallback")
	ErrDNSMode     = errors.New("invalid DNS mode")
	ErrLocalDNS    = errors.New("local DNS requires an enabled policy with a default resolver")
)

// EffectiveRouting projects the selected policy without editing either layer.
// The subscription snapshot stays current even when a local replacement is active.
func (policy LocalPolicy) EffectiveRouting() (EmbeddedRouting, error) {
	switch policy.RoutingMode {
	case "", PolicyFollow:
		return policy.SubscriptionRouting, nil
	case RoutingReplace:
		if !validRoutingLayer(policy.LocalRouting.Rules, true) {
			return EmbeddedRouting{}, ErrRoutingRule
		}
		return policy.LocalRouting, nil
	case RoutingOverlay:
		subscribed, local := policy.SubscriptionRouting.Rules, policy.LocalRouting.Rules
		if !validRoutingLayer(subscribed, true) || !validRoutingLayer(local, false) {
			return EmbeddedRouting{}, ErrRoutingRule
		}
		merged := make([]RoutingRule, 0, len(local)+len(subscribed))
		merged = append(merged, local...)
		merged = append(merged, subscribed...)
		return EmbeddedRouting{Rules: merged}, nil
	default:
		return EmbeddedRouting{}, ErrRoutingMode
	}
}

func validRoutingLayer(rules []RoutingRule, withFallback bool) bool {
	if withFallback && len(rules) == 0 {
		return false
	}
	for i, rule := range rules {
		final := withFallback && i == len(rules)-1
		if rule.Final != final || (len(rule.RuleSetIDs) == 0) != final {
			return false
		}
	}
	return true
}

// EffectiveDNS selects the entire DNS definition, including all of its local
// resolver, bootstrap and match bindings. The configuration owns validation.
func (policy LocalPolicy) EffectiveDNS() (EmbeddedDNS, error) {
	switch policy.DNSMode {
	case "", PolicyFollow:
		return policy.SubscriptionDNS, nil
	case DNSLocal:
		if !policy.LocalDNS.Enabled || policy.LocalDNS.DefaultResolverID == "" {
			return EmbeddedDNS{}, ErrLocalDNS
		}
		return policy.LocalDNS, nil
	default:
		return EmbeddedDNS{}, ErrDNSMode
	}
}
