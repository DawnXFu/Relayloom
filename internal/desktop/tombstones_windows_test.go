package desktop

import (
	"path/filepath"
	"testing"

	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

func TestTombstoneLabelsCoverGroupsPoliciesAndConfigurations(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	groups, policies, configs := NewResourcesService(host), NewPoliciesService(host), NewConfigService(host)

	group := requireGenerationResult(t, groups.CreateGroup(ctx, GroupDraft{Name: "待删公共组", Mode: "select"}))
	groupImpact := requireGenerationResult(t, groups.PreviewDeleteGroup(ctx, GroupEdit{ID: group.ID, ExpectedRevision: group.Revision}))
	requireGenerationResult(t, groups.DeleteGroup(ctx, GroupConfirmation{Token: groupImpact.Token}))

	routing := requireGenerationResult(t, policies.CreateRouting(ctx, RoutingDraft{Name: "待删分流", Classifications: []resources.Classification{
		{Name: "最终", Final: true},
	}}))
	routingImpact := requireGenerationResult(t, policies.PreviewDeleteRouting(ctx, RuleImpactRequest{ID: routing.ID, ExpectedRevision: routing.Revision}))
	requireGenerationResult(t, policies.DeleteRouting(ctx, GroupConfirmation{Token: routingImpact.Token}))

	dns := requireGenerationResult(t, policies.CreateDNS(ctx, DNSDraft{Policy: resources.DNSPolicy{
		Name: "待删 DNS", DefaultResolverID: "resolver",
		Requirements: []resources.DNSRequirement{{ID: "direct", Name: "Direct"}},
		Resolvers:    []resources.DNSResolver{{ID: "resolver", Name: "DNS resolver", Protocol: "udp", Address: "127.0.0.1:53", RequirementID: "direct"}},
	}}))
	dnsImpact := requireGenerationResult(t, policies.PreviewDeleteDNS(ctx, RuleImpactRequest{ID: dns.ID, ExpectedRevision: dns.Revision}))
	requireGenerationResult(t, policies.DeleteDNS(ctx, GroupConfirmation{Token: dnsImpact.Token}))

	kept := requireGenerationResult(t, policies.CreateRouting(ctx, RoutingDraft{Name: "保留策略", Classifications: []resources.Classification{
		{Name: "最终", Final: true},
	}}))
	config := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{Name: "待删配置", RoutingPolicyID: kept.ID}}))
	private := requireGenerationResult(t, groups.CreateGroup(ctx, GroupDraft{Name: "配置私有组", Owner: config.ID, Mode: "select", Members: []resources.Ref{{Kind: "builtin", ID: "DIRECT"}}}))
	configImpact := requireGenerationResult(t, configs.PreviewDelete(ctx, RuleImpactRequest{ID: config.ID, ExpectedRevision: config.Revision}))
	requireGenerationResult(t, configs.Delete(ctx, GroupConfirmation{Token: configImpact.Token}))

	items := requireGenerationResult(t, host.ListTombstoneLabels(ctx))
	byID := make(map[string]TombstoneLabel, len(items.Items))
	for _, item := range items.Items {
		byID[item.ID] = item
	}
	cases := []struct {
		id   string
		kind string
		name string
	}{
		{group.ID, "proxy_group", "待删公共组"},
		{routing.ID, "routing_policy", "待删分流"},
		{dns.ID, "dns_policy", "待删 DNS"},
		{config.ID, "configuration", "待删配置"},
		{private.ID, "proxy_group", "配置私有组"},
	}
	for _, item := range cases {
		label := byID[item.id]
		if label.Kind != item.kind || label.Name != item.name {
			t.Fatalf("tombstone label for %s = %+v, want kind %q name %q", item.id, label, item.kind, item.name)
		}
	}
}
