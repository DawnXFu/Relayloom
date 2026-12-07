package configurations

import (
	"reflect"
	"testing"

	"relayloom/internal/domain/resources"
)

func TestBrokenReferenceGraphAndLocationRepair(t *testing.T) {
	gone := resources.Ref{Kind: "node", ID: "gone"}
	live := resources.Ref{Kind: "node", ID: "live"}
	other := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	config := resources.Configuration{
		Groups: []resources.Group{
			{ID: "fixed", Mode: "fixed", Members: []resources.Ref{live, other, gone}, Selected: &gone},
			{ID: "safe", Mode: "select", Members: []resources.Ref{gone, live}},
			{ID: "last", Mode: "select", Members: []resources.Ref{gone}},
		},
		Snapshot: &resources.ConfigurationSnapshot{Sources: []resources.OwnedSource{
			{ID: "source", Nodes: []resources.OwnedNode{{ID: "gone", Name: "Removed", Suppressed: true}, {ID: "live"}}},
		}},
	}
	rp := &resources.RoutingPolicy{ID: "route", Mode: resources.RoutingReplace, LocalRules: []resources.RoutingRule{
		{ID: "rule", Outbound: gone, RuleSetIDs: []string{"missing", "keep"}},
	}}
	dp := &resources.DnsPolicy{ID: "dns", Mode: resources.DNSLocal, LocalDNS: resources.DNSDefinition{
		Resolvers: []resources.DNSResolver{{ID: "resolver", Outbound: &gone}},
		Matches:   []resources.DNSMatch{{RuleSetIDs: []string{"missing"}, ResolverID: "resolver"}},
	}}
	sets := map[string]bool{"keep": true}
	got := FindBrokenReferences(config, rp, dp, sets)
	if len(got) != 2 || got[0].Target != gone || got[0].Label != "Removed" || got[0].Count != 6 || got[1].Count != 2 {
		t.Fatalf("broken groups = %+v", got)
	}
	skipped, changed, routing, dns := ApplyReferenceRepair(&config, rp, dp, sets, gone, nil, nil)
	if !changed || routing || dns || len(skipped) != 5 || !reflect.DeepEqual(config.Groups[1].Members, []resources.Ref{live}) {
		t.Fatalf("safe removal = %+v %t %t %t %+v", skipped, changed, routing, dns, config.Groups)
	}
	_, changed, routing, dns = ApplyReferenceRepair(&config, rp, dp, sets, gone, &live, nil)
	if !changed || !routing || !dns || *config.Groups[0].Selected != live ||
		!reflect.DeepEqual(config.Groups[0].Members, []resources.Ref{other, live}) ||
		rp.LocalRules[0].Outbound != live || *dp.LocalDNS.Resolvers[0].Outbound != live {
		t.Fatalf("replacement did not preserve the target position: %+v %+v %+v", config.Groups, rp, dp)
	}
	_, changed, routing, dns = ApplyReferenceRepair(&config, rp, dp, sets, got[1].Target, nil, nil)
	if !changed || !routing || dns || !reflect.DeepEqual(rp.LocalRules[0].RuleSetIDs, []string{"keep"}) {
		t.Fatalf("rule-set cleanup = %t %t %t %+v", changed, routing, dns, rp)
	}
}
