package configurations

import (
	"testing"

	"relayloom/internal/domain/resources"
)

func TestRoutingRefreshFollowsSelectedSource(t *testing.T) {
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	reject := resources.Ref{Kind: "builtin", ID: "REJECT"}
	original := resources.Ref{Kind: "group", ID: "B-out"}
	target := resources.Ref{Kind: "group", ID: "A-out"}
	policy := resources.RoutingPolicy{
		ID: "A-policy", ConfigID: "A", Mode: resources.PolicyFollow, ExplicitUpstream: true,
		Origin:            &resources.PolicyOrigin{SourceConfigID: "B", OriginID: "B-origin"},
		UpstreamOutbounds: []resources.RoutingOutboundMapping{{Source: original, Target: target}},
		SubscriptionRules: []resources.RoutingRule{{ID: "final", Final: true, Outbound: direct}},
	}
	refresh := func(id string, outbound resources.Ref) RefreshPlan {
		t.Helper()
		origin := resources.OriginID(id + "-origin")
		plan, err := PlanRefresh(SubscriptionRefresh{
			Previous: resources.Configuration{ID: id},
			Configuration: resources.Configuration{
				ID: id, Snapshot: &resources.ConfigurationSnapshot{
					Routing: &resources.ImportedRoutingSnapshot{
						OriginID: origin, Revision: "v2",
						Rules: []resources.RoutingRule{{ID: "final", Final: true, Outbound: outbound}},
					},
				},
			},
			Origin: &resources.PolicyOrigin{SourceConfigID: id, OriginID: string(origin)},
		}, nil, []resources.RoutingPolicy{policy}, nil, "now")
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	for _, id := range []string{"A", "C"} {
		if plan := refresh(id, reject); !plan.Empty() {
			t.Fatalf("refreshing %s affected A's selection of B: %+v", id, plan)
		}
	}
	for _, tc := range []struct{ original, want resources.Ref }{
		{original, target},
		{reject, reject},
		{resources.Ref{Kind: "group", ID: "unknown"}, resources.Ref{}},
	} {
		plan := refresh("B", tc.original)
		if len(plan.DependentRouting) != 1 {
			t.Fatalf("expected one dependent update, got %+v", plan)
		}
		next := plan.DependentRouting[0].Policy
		rules, err := next.EffectiveRules()
		if err != nil || len(rules) != 1 || rules[0].Outbound != tc.want {
			t.Fatalf("unexpected effective rules %+v (%v)", rules, err)
		}
	}
}
