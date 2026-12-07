package configurations

import (
	"reflect"
	"testing"

	"relayloom/internal/domain/resources"
)

func TestRuleSetDownloadBindingsOfferIndependentRepairs(t *testing.T) {
	goneGroup := resources.Ref{Kind: "group", ID: "gone-group"}
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	other := resources.Ref{Kind: "builtin", ID: "REJECT"}
	config := resources.Configuration{
		ID: "cfg", Name: "Downloaded",
		RuleSetDownloads: []resources.RuleSetDownloadBinding{
			{RuleSetID: "live-set", Outbound: goneGroup},
			{RuleSetID: "gone-set", Outbound: direct},
			{RuleSetID: "other-set", Outbound: goneGroup},
		},
	}
	sets := map[string]bool{"live-set": true, "other-set": true}
	got := FindBrokenReferences(config, nil, nil, sets)
	if len(got) != 2 || got[0].Target != goneGroup || got[0].Count != 2 || got[1].Count != 1 ||
		got[1].Target != (resources.Ref{Kind: "rule_set", ID: "gone-set"}) {
		t.Fatalf("broken download groups = %+v", got)
	}
	for _, location := range got[0].Locations {
		if location.Kind != "ruleset_download_outbound" || !location.SafeToRemove || location.ItemID == "" {
			t.Fatalf("unexpected outbound location: %+v", location)
		}
	}

	// Removing the outbound deletes only the overrides; automatic selection
	// takes over for those rule sets.
	skipped, changed, routing, dns := ApplyReferenceRepair(&config, nil, nil, sets, goneGroup, nil, nil)
	if !changed || routing || dns || len(skipped) != 0 {
		t.Fatalf("removal = changed %t routing %t dns %t skipped %+v", changed, routing, dns, skipped)
	}
	if len(config.RuleSetDownloads) != 1 || config.RuleSetDownloads[0].RuleSetID != "gone-set" {
		t.Fatalf("bindings after removal = %+v", config.RuleSetDownloads)
	}

	// Removing the rule-set side deletes the entry itself.
	_, changed, _, _ = ApplyReferenceRepair(&config, nil, nil, sets, resources.Ref{Kind: "rule_set", ID: "gone-set"}, nil, nil)
	if !changed || len(config.RuleSetDownloads) != 0 {
		t.Fatalf("bindings after rule-set removal = %+v", config.RuleSetDownloads)
	}

	// Retargeting onto a rule set that already owns a download path keeps the
	// existing path and drops the duplicate.
	config = resources.Configuration{
		ID: "cfg", Name: "Downloaded",
		RuleSetDownloads: []resources.RuleSetDownloadBinding{
			{RuleSetID: "gone-set", Outbound: direct},
			{RuleSetID: "live-set", Outbound: other},
		},
	}
	_, changed, _, _ = ApplyReferenceRepair(&config, nil, nil, sets, resources.Ref{Kind: "rule_set", ID: "gone-set"}, &resources.Ref{Kind: "rule_set", ID: "live-set"}, nil)
	want := []resources.RuleSetDownloadBinding{{RuleSetID: "live-set", Outbound: other}}
	if !changed || !reflect.DeepEqual(config.RuleSetDownloads, want) {
		t.Fatalf("deduplicated retarget = %+v, want %+v", config.RuleSetDownloads, want)
	}
}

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
