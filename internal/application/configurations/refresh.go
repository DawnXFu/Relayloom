package configurations

import (
	"errors"
	"reflect"

	"relayloom/internal/application/policies"
	"relayloom/internal/domain/resources"
)

// SubscriptionRefresh is the upstream-derived input of a configuration refresh
// commit: the reassembled configuration plus the subscription data the stored
// policies must be folded with.
type SubscriptionRefresh struct {
	Previous            resources.Configuration
	Configuration       resources.Configuration
	Origin              *resources.PolicyOrigin
	IncomingRules       []resources.RoutingRule
	BindingMap          map[resources.Ref]resources.UpstreamBinding
	IncomingDNS         resources.DNSDefinition
	IncomingDNSDeclared bool
	RuleSets            []resources.RuleSet
	DeleteRuleSetIDs    []string
}

// RefreshPlan is the policy and rule-set delta a refresh writes back.
type RefreshPlan struct {
	RoutingPolicy         *resources.RoutingPolicy
	PreviousRoutingPolicy *resources.RoutingPolicy
	DnsPolicy             *resources.DnsPolicy
	PreviousDnsPolicy     *resources.DnsPolicy
	DeleteRuleSetIDs      []string
	DependentRouting      []RoutingRefreshUpdate
}

type RoutingRefreshUpdate struct {
	Policy   resources.RoutingPolicy
	Previous resources.RoutingPolicy
}

// Empty reports that the upstream document carried nothing that touches stored
// policies or rule sets, so only the configuration itself changes.
func (p RefreshPlan) Empty() bool {
	return p.RoutingPolicy == nil && p.DnsPolicy == nil && len(p.DeleteRuleSetIDs) == 0 && len(p.DependentRouting) == 0
}

// Rejection reports why a merged policy cannot be committed. Validation carries
// the full result when the merged policy failed validation; otherwise Code is
// the single policy error the transport maps to a dictionary key.
type Rejection struct {
	Code       string
	Validation *resources.ValidationResult
}

func (r *Rejection) Error() string { return "configurations: " + r.Code }

// PlanRefresh folds subscription-derived policies into the stored ones. It
// enforces the 0040 ownership scope: only a policy whose origin belongs to this
// configuration is merged, and an upstream that has no dns block at all clears
// the subscription DNS layer while local DNS is never touched.
func PlanRefresh(refresh SubscriptionRefresh, existingRuleSets []resources.RuleSet, routing []resources.RoutingPolicy, dns []resources.DnsPolicy, now string) (RefreshPlan, error) {
	plan := RefreshPlan{}
	if len(refresh.RuleSets) == 0 && len(refresh.DeleteRuleSetIDs) == 0 && refresh.Origin == nil {
		return plan, nil
	}
	ruleSets := make(map[string]resources.RuleSet, len(existingRuleSets)+len(refresh.RuleSets))
	for _, set := range existingRuleSets {
		ruleSets[set.ID] = set
	}
	for _, set := range refresh.RuleSets {
		ruleSets[set.ID] = set
	}
	if err := plan.refreshRouting(refresh, routing, ruleSets, now); err != nil {
		return RefreshPlan{}, err
	}
	plan.refreshExplicitRouting(refresh, routing, now)
	if err := plan.refreshDNS(refresh, dns, ruleSets, now); err != nil {
		return RefreshPlan{}, err
	}
	plan.deleteUnusedRuleSets(refresh.DeleteRuleSetIDs, routing, dns)
	return plan, nil
}

func (p *RefreshPlan) refreshRouting(refresh SubscriptionRefresh, stored []resources.RoutingPolicy, ruleSets map[string]resources.RuleSet, now string) error {
	if refresh.Previous.RoutingPolicyRef == "" || refresh.Origin == nil {
		return nil
	}
	for _, policy := range stored {
		if policy.ExplicitUpstream || policy.ID != refresh.Previous.RoutingPolicyRef || policy.Origin == nil ||
			policy.Origin.SourceConfigID != refresh.Previous.ID {
			continue
		}
		previous := policy
		merged, err := resources.MergeRoutingPolicySubscription(previous, refresh.IncomingRules, refresh.BindingMap, refresh.Origin, now)
		if err != nil {
			return policyRejection(err)
		}
		// An empty upstream is a diagnosable state for follow/overlay mode, not
		// a refresh failure; other validation problems must block.
		if result := resources.ValidateRoutingPolicy(merged, ruleSets, resources.RoutingPolicyOptions{Previous: &previous}); !result.OK() && result.Code() != "POLICY_UPSTREAM_EMPTY" {
			return &Rejection{Code: result.Code(), Validation: &result}
		}
		p.RoutingPolicy, p.PreviousRoutingPolicy = &merged, &previous
		return nil
	}
	return nil
}

func (p *RefreshPlan) refreshExplicitRouting(refresh SubscriptionRefresh, stored []resources.RoutingPolicy, now string) {
	if refresh.Origin == nil || refresh.Configuration.Snapshot == nil || refresh.Configuration.Snapshot.Routing == nil {
		return
	}
	snapshot := refresh.Configuration.Snapshot.Routing
	for _, policy := range stored {
		if !policy.ExplicitUpstream || policy.Origin == nil ||
			policy.Origin.SourceConfigID != refresh.Configuration.ID || policy.Origin.OriginID != string(snapshot.OriginID) {
			continue
		}
		projected := resources.ProjectImportedRouting(*snapshot, policy.UpstreamOutbounds)
		if reflect.DeepEqual(policy.SubscriptionRules, projected) {
			continue
		}
		next := policy
		next.SubscriptionRules, next.UpdatedAt = projected, now
		next.UpstreamRevision = snapshot.Revision
		p.DependentRouting = append(p.DependentRouting, RoutingRefreshUpdate{Policy: next, Previous: policy})
	}
}

func (p *RefreshPlan) refreshDNS(refresh SubscriptionRefresh, stored []resources.DnsPolicy, ruleSets map[string]resources.RuleSet, now string) error {
	if refresh.Previous.DnsPolicyRef == "" || refresh.Origin == nil {
		return nil
	}
	for _, policy := range stored {
		if policy.ID != refresh.Previous.DnsPolicyRef || policy.Origin == nil ||
			policy.Origin.SourceConfigID != refresh.Previous.ID {
			continue
		}
		previous := policy
		incoming := refresh.IncomingDNS
		if !refresh.IncomingDNSDeclared {
			incoming = resources.DNSDefinition{}
		}
		merged, err := resources.MergeDnsPolicySubscription(previous, incoming, refresh.Origin, now)
		if err != nil {
			return policyRejection(err)
		}
		// An empty upstream is a diagnosable state for follow mode, not a
		// refresh failure; other validation problems must block.
		if result := resources.ValidateDnsPolicy(merged, ruleSets, resources.DnsPolicyOptions{Previous: &previous}); !result.OK() && result.Code() != "POLICY_UPSTREAM_EMPTY" {
			return &Rejection{Code: result.Code(), Validation: &result}
		}
		p.DnsPolicy, p.PreviousDnsPolicy = &merged, &previous
		return nil
	}
	return nil
}

// deleteUnusedRuleSets keeps every rule set that another policy, or the updated
// policy outside the subscription layer, still references.
func (p *RefreshPlan) deleteUnusedRuleSets(candidates []string, routing []resources.RoutingPolicy, dns []resources.DnsPolicy) {
	for _, setID := range candidates {
		if p.ruleSetInUse(setID, routing, dns) {
			continue
		}
		p.DeleteRuleSetIDs = append(p.DeleteRuleSetIDs, setID)
	}
}

func (p *RefreshPlan) ruleSetInUse(setID string, routing []resources.RoutingPolicy, dns []resources.DnsPolicy) bool {
	changed := make(map[string]resources.RoutingPolicy, len(p.DependentRouting))
	for _, update := range p.DependentRouting {
		changed[update.Policy.ID] = update.Policy
	}
	for _, policy := range routing {
		checked := policy
		if p.RoutingPolicy != nil && policy.ID == p.RoutingPolicy.ID {
			checked = *p.RoutingPolicy
		} else if next, ok := changed[policy.ID]; ok {
			checked = next
		}
		if policies.RoutingUsesRuleSet(checked, setID) {
			return true
		}
	}
	for _, policy := range dns {
		checked := policy
		if p.DnsPolicy != nil && policy.ID == p.DnsPolicy.ID {
			checked = *p.DnsPolicy
		}
		if policies.DnsUsesRuleSet(checked, setID) {
			return true
		}
	}
	return false
}

// policyRejection turns a merge failure into a rejection, keeping the policy
// code when the merge reported one.
func policyRejection(err error) error {
	var policyErr *resources.PolicyError
	if errors.As(err, &policyErr) && policyErr.Code != "" {
		return &Rejection{Code: policyErr.Code}
	}
	return err
}
