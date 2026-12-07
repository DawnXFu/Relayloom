package resources

import (
	"fmt"
	"slices"
)

// RoutingRule preserves a stable category identity ID, references workspace
// public RuleSets, and carries its concrete Outbound within the owning Configuration.
type RoutingRule struct {
	ID           string             `json:"id"`
	Name         string             `json:"name"`
	RuleSetIDs   []string           `json:"ruleSetIds"`
	Outbound     Ref                `json:"outbound"`
	OutboundHint string             `json:"outboundHint,omitempty"`
	Final        bool               `json:"isFinal"`
	CopiedFrom   *RoutingRuleOrigin `json:"copiedFrom,omitempty"`
}

type RoutingRuleOrigin struct {
	ConfigID string `json:"configId"`
	OriginID string `json:"originId"`
	RuleID   string `json:"ruleId"`
}

// RoutingPolicy is a configuration-private routing policy owned 1:1 by a Configuration.
type RoutingPolicy struct {
	ID                string                   `json:"id"`
	ConfigID          string                   `json:"configId"`
	Name              string                   `json:"name"`
	Revision          string                   `json:"revision"`
	Mode              string                   `json:"mode"` // "follow" | "overlay" | "replace"
	LocalRules        []RoutingRule            `json:"localRules"`
	SubscriptionRules []RoutingRule            `json:"subscriptionRules"`
	Origin            *PolicyOrigin            `json:"origin,omitempty"`
	UpstreamOutbounds []RoutingOutboundMapping `json:"upstreamOutbounds,omitempty"`
	ExplicitUpstream  bool                     `json:"explicitUpstream,omitempty"`
	UpstreamRevision  string                   `json:"upstreamRevision,omitempty"`
	UpdatedAt         string                   `json:"updatedAt"`
}

// ReconnectOutbounds rewrites private group/node outbound references when
// cloning a configuration and its private routing policy.
func (p *RoutingPolicy) ReconnectOutbounds(ids map[string]string) {
	remap := func(ref Ref) Ref {
		if ref.Kind != "builtin" {
			if next := ids[ref.ID]; next != "" {
				ref.ID = next
			}
		}
		return ref
	}
	for i := range p.LocalRules {
		p.LocalRules[i].Outbound = remap(p.LocalRules[i].Outbound)
	}
	for i := range p.SubscriptionRules {
		p.SubscriptionRules[i].Outbound = remap(p.SubscriptionRules[i].Outbound)
	}
	p.UpstreamOutbounds = slices.Clone(p.UpstreamOutbounds)
	for i := range p.UpstreamOutbounds {
		p.UpstreamOutbounds[i].Target = remap(p.UpstreamOutbounds[i].Target)
	}
}

// EffectiveRules projects the active ordered routing rules for the policy's
// mode without mutating either layer.
func (p RoutingPolicy) EffectiveRules() ([]RoutingRule, error) {
	if hasDuplicateRuleIDsAcrossLayers(p.LocalRules, p.SubscriptionRules) {
		return nil, &PolicyError{Code: "DUPLICATE_POLICY_ITEM_ID", Err: ErrDuplicateItemID}
	}
	switch p.Mode {
	case PolicyFollow:
		if p.Origin == nil || len(p.SubscriptionRules) == 0 {
			return nil, &PolicyError{Code: "POLICY_UPSTREAM_EMPTY", Err: ErrPolicyUpstreamEmpty}
		}
		if !validRoutingLayer(p.SubscriptionRules, true) {
			return nil, &PolicyError{Code: "INVALID_CLASSIFICATION", Err: ErrRoutingRule}
		}
		return slices.Clone(p.SubscriptionRules), nil
	case RoutingOverlay:
		if p.Origin == nil || len(p.SubscriptionRules) == 0 {
			return nil, &PolicyError{Code: "POLICY_UPSTREAM_EMPTY", Err: ErrPolicyUpstreamEmpty}
		}
		if !validRoutingLayer(p.SubscriptionRules, true) || !validRoutingLayer(p.LocalRules, false) {
			return nil, &PolicyError{Code: "INVALID_CLASSIFICATION", Err: ErrRoutingRule}
		}
		merged := make([]RoutingRule, 0, len(p.LocalRules)+len(p.SubscriptionRules))
		merged = append(merged, p.LocalRules...)
		merged = append(merged, p.SubscriptionRules...)
		return merged, nil
	case RoutingReplace:
		if len(p.LocalRules) == 0 || !slices.ContainsFunc(p.LocalRules, func(r RoutingRule) bool { return r.Final }) {
			return nil, &PolicyError{Code: "FINAL_CLASSIFICATION_REQUIRED", Err: ErrRoutingRule}
		}
		if !validRoutingLayer(p.LocalRules, true) {
			return nil, &PolicyError{Code: "INVALID_CLASSIFICATION", Err: ErrRoutingRule}
		}
		return slices.Clone(p.LocalRules), nil
	default:
		return nil, &PolicyError{Code: "INVALID_CLASSIFICATION", Err: ErrRoutingMode}
	}
}

// NormalizeModeTransition strips any local Final fallback rule when switching
// from replace to overlay so the subscription's trailing Final stays unique.
func (p *RoutingPolicy) NormalizeModeTransition(previousMode string) {
	if previousMode == RoutingReplace && p.Mode == RoutingOverlay {
		p.LocalRules = slices.DeleteFunc(slices.Clone(p.LocalRules), func(r RoutingRule) bool {
			return r.Final && len(r.RuleSetIDs) == 0
		})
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

func hasDuplicateRuleIDsAcrossLayers(local, subscription []RoutingRule) bool {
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

// RoutingPolicyOptions carries the previously saved policy (so unchanged
// dangling RuleSetIDs and Outbounds are tolerated) and the owning configuration's
// expanded Scope (when non-nil, outbound refs are validated against it).
type RoutingPolicyOptions struct {
	Previous *RoutingPolicy
	Scope    *Scope
}

// ValidateRoutingPolicy validates a workspace-level RoutingPolicy.
func ValidateRoutingPolicy(policy RoutingPolicy, ruleSets map[string]RuleSet, options RoutingPolicyOptions) ValidationResult {
	if !validRuleName(policy.Name) || len(policy.LocalRules) > 1000 || len(policy.SubscriptionRules) > 1000 {
		return invalidIssue("INVALID_INPUT", "name")
	}
	switch policy.Mode {
	case PolicyFollow, RoutingOverlay, RoutingReplace:
	default:
		return invalidIssue("INVALID_INPUT", "mode")
	}
	localIDs := make(map[string]bool, len(policy.LocalRules))
	for index, r := range policy.LocalRules {
		if r.ID == "" || localIDs[r.ID] {
			return invalidIssue("INVALID_CLASSIFICATION", fmt.Sprintf("localRules[%d]", index))
		}
		localIDs[r.ID] = true
	}
	subIDs := make(map[string]bool, len(policy.SubscriptionRules))
	for index, r := range policy.SubscriptionRules {
		if r.ID == "" || subIDs[r.ID] {
			return invalidIssue("INVALID_CLASSIFICATION", fmt.Sprintf("subscriptionRules[%d]", index))
		}
		if localIDs[r.ID] {
			return invalidIssue("DUPLICATE_POLICY_ITEM_ID", fmt.Sprintf("subscriptionRules[%d]", index))
		}
		subIDs[r.ID] = true
	}
	var prevLocal, prevSub []RoutingRule
	if options.Previous != nil {
		prevLocal = options.Previous.LocalRules
		prevSub = options.Previous.SubscriptionRules
	}
	switch policy.Mode {
	case PolicyFollow:
		if policy.Origin == nil || len(policy.SubscriptionRules) == 0 {
			return invalidIssue("POLICY_UPSTREAM_EMPTY", "subscriptionRules")
		}
		if result := validateRoutingLayer(policy.SubscriptionRules, prevSub, true, ruleSets, options.Scope, "subscriptionRules"); !result.OK() {
			return result
		}
		if result := validateDormantRoutingLayer(policy.LocalRules, prevLocal, ruleSets, options.Scope, "localRules"); !result.OK() {
			return result
		}
	case RoutingOverlay:
		if policy.Origin == nil || len(policy.SubscriptionRules) == 0 {
			return invalidIssue("POLICY_UPSTREAM_EMPTY", "subscriptionRules")
		}
		if result := validateRoutingLayer(policy.SubscriptionRules, prevSub, true, ruleSets, options.Scope, "subscriptionRules"); !result.OK() {
			return result
		}
		if result := validateRoutingLayer(policy.LocalRules, prevLocal, false, ruleSets, options.Scope, "localRules"); !result.OK() {
			return result
		}
	case RoutingReplace:
		if result := validateRoutingLayer(policy.LocalRules, prevLocal, true, ruleSets, options.Scope, "localRules"); !result.OK() {
			return result
		}
		if len(policy.SubscriptionRules) > 0 {
			if result := validateRoutingLayer(policy.SubscriptionRules, prevSub, true, ruleSets, options.Scope, "subscriptionRules"); !result.OK() {
				return result
			}
		}
	}
	return ValidationResult{}
}

func validateRoutingLayer(rules, previous []RoutingRule, withFallback bool, ruleSets map[string]RuleSet, scope *Scope, path string) ValidationResult {
	if withFallback && len(rules) == 0 {
		return invalidIssue("FINAL_CLASSIFICATION_REQUIRED", path)
	}
	if withFallback && !slices.ContainsFunc(rules, func(r RoutingRule) bool { return r.Final }) {
		return invalidIssue("FINAL_CLASSIFICATION_REQUIRED", path)
	}
	prevByID := make(map[string]RoutingRule, len(previous))
	for _, row := range previous {
		prevByID[row.ID] = row
	}
	for index, row := range rules {
		rowPath := fmt.Sprintf("%s[%d]", path, index)
		expectedFinal := withFallback && index == len(rules)-1
		if !validRuleName(row.Name) || row.ID == "" {
			return invalidIssue("INVALID_CLASSIFICATION", rowPath+".name")
		}
		if row.Final != expectedFinal ||
			(row.Final && len(row.RuleSetIDs) != 0) || (!row.Final && len(row.RuleSetIDs) == 0) ||
			len(row.RuleSetIDs) > 1000 {
			return invalidIssue("INVALID_CLASSIFICATION", rowPath+".ruleSetIds")
		}
		prevRule, hadPrev := prevByID[row.ID]
		if scope != nil && (row.Outbound.Kind != "" || row.Outbound.ID != "") {
			if (!hadPrev || prevRule.Outbound != row.Outbound) && !ValidBindingOutbound(row.Outbound, *scope) {
				return refIssue("INVALID_BINDING", rowPath+".outbound", row.Outbound)
			}
		}
		seenSets := make(map[string]bool, len(row.RuleSetIDs))
		for setIndex, id := range row.RuleSetIDs {
			if seenSets[id] {
				return invalidIssue("INVALID_INPUT", fmt.Sprintf("%s.ruleSetIds[%d]", rowPath, setIndex))
			}
			seenSets[id] = true
			if _, ok := ruleSets[id]; !ok && (!hadPrev || !slices.Contains(prevRule.RuleSetIDs, id)) {
				return invalidIssue("INVALID_REFERENCE", fmt.Sprintf("%s.ruleSetIds[%d]", rowPath, setIndex))
			}
		}
	}
	return ValidationResult{}
}

func validateDormantRoutingLayer(rules, previous []RoutingRule, ruleSets map[string]RuleSet, scope *Scope, path string) ValidationResult {
	prevByID := make(map[string]RoutingRule, len(previous))
	for _, row := range previous {
		prevByID[row.ID] = row
	}
	seenFinal := false
	for index, row := range rules {
		rowPath := fmt.Sprintf("%s[%d]", path, index)
		if !validRuleName(row.Name) || row.ID == "" {
			return invalidIssue("INVALID_CLASSIFICATION", rowPath+".name")
		}
		if len(row.RuleSetIDs) > 1000 {
			return invalidIssue("INVALID_CLASSIFICATION", rowPath+".ruleSetIds")
		}
		if row.Final {
			if seenFinal || index != len(rules)-1 || len(row.RuleSetIDs) != 0 {
				return invalidIssue("INVALID_CLASSIFICATION", rowPath+".ruleSetIds")
			}
			seenFinal = true
		} else if len(row.RuleSetIDs) == 0 {
			return invalidIssue("INVALID_CLASSIFICATION", rowPath+".ruleSetIds")
		}
		prevRule, hadPrev := prevByID[row.ID]
		if scope != nil && (row.Outbound.Kind != "" || row.Outbound.ID != "") {
			if (!hadPrev || prevRule.Outbound != row.Outbound) && !ValidBindingOutbound(row.Outbound, *scope) {
				return refIssue("INVALID_BINDING", rowPath+".outbound", row.Outbound)
			}
		}
		seenSets := make(map[string]bool, len(row.RuleSetIDs))
		for setIndex, id := range row.RuleSetIDs {
			if seenSets[id] {
				return invalidIssue("INVALID_INPUT", fmt.Sprintf("%s.ruleSetIds[%d]", rowPath, setIndex))
			}
			seenSets[id] = true
			if _, ok := ruleSets[id]; !ok && (!hadPrev || !slices.Contains(prevRule.RuleSetIDs, id)) {
				return invalidIssue("INVALID_REFERENCE", fmt.Sprintf("%s.ruleSetIds[%d]", rowPath, setIndex))
			}
		}
	}
	return ValidationResult{}
}
