package shared

import (
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/source"
)

// TargetPlanOptions carries the target-specific inputs of a plan. Every option
// comes from the emitting adapter, so the shared package keeps no knowledge of
// which target format is being compiled.
type TargetPlanOptions struct {
	Names       NameOptions
	AllowReject bool
	// DefaultUDP decides whether a connection supports UDP when it does not
	// declare the capability itself.
	DefaultUDP func(source.Connection) bool
	Providers  ProviderSpec
}

// TargetPlan is the resolved dependency layer a target emits from: named
// outbounds, DNS roles and materialized providers.
type TargetPlan struct {
	Outbounds Outbounds
	DNS       DNSPlan
	Providers []Provider
}

// BuildTargetPlan executes the target dependency pipeline in strict DAG order:
// outbounds feed DNS roles, and both feed the provider download paths. No step
// reads a value a later step derives.
func BuildTargetPlan(s generation.FullSnapshot, opts TargetPlanOptions, report Report) TargetPlan {
	outbounds := ResolveOutbounds(s, opts.AllowReject, opts.Names, report)
	dns := ResolveDNSPlan(s, outbounds, opts.DefaultUDP, report)
	providers := ResolveProviderPlan(s, outbounds, dns, opts.Providers, report)
	return TargetPlan{Outbounds: outbounds, DNS: dns, Providers: providers}
}
