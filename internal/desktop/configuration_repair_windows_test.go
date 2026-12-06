package desktop

import (
	"path/filepath"
	"slices"
	"testing"

	"relayloom/internal/domain/resources"
)

func TestConfigurationSuppressionAndPurge(t *testing.T) {
	w, _, service, _ := open0039Workspace(t, filepath.Join(t.TempDir(), "workspace"))
	ctx := t.Context()
	source := resources.Ref{Kind: "source", ID: "local"}
	child := resources.Ref{Kind: "node", ID: "child"}
	node := resources.Ref{Kind: "node", ID: "manual-node"}
	remote := resources.Ref{Kind: "node", ID: "remote-node"}
	orphan := resources.Ref{Kind: "source", ID: "orphan"}
	cfg := resources.Configuration{ID: "repair", Name: "Repair",
		Groups: []resources.Group{{ID: "g", Name: "Group", Mode: "select", Members: []resources.Ref{source, child}}},
		Snapshot: &resources.ConfigurationSnapshot{Sources: []resources.OwnedSource{
			{ID: "local", Name: "Local", Nodes: []resources.OwnedNode{{ID: "child"}}},
			{ID: "manual", Nodes: []resources.OwnedNode{{ID: "manual-node"}}},
			{ID: "url", URL: "https://example.test", Nodes: []resources.OwnedNode{{ID: "remote-node"}}},
			{ID: "orphan", Suppressed: true},
		}},
	}
	cfg.Snapshot.SyncMemberEdges(cfg.Groups, "", func() string { return "edge" })
	saved, err := w.SaveConfiguration(ctx, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	change := func(kind string, ref resources.Ref) Result[resources.Configuration] {
		result := service.ApplyConfigurationChange(ctx, ConfigurationChange{
			ConfigID: cfg.ID, ExpectedRevision: saved.Revision, Kind: kind, Resource: ref, Confirmed: true,
		})
		if result.OK {
			saved = *result.Data
		}
		return result
	}
	for _, ref := range []resources.Ref{source, node, remote} {
		requireGenerationResult(t, change("delete-resource", ref))
	}
	requireGenerationResult(t, change("purge-suppressed", orphan))
	if got := change("purge-suppressed", remote); got.OK || got.Error.Code != "OBJECT_OUT_OF_SCOPE" {
		t.Fatalf("purge restorable = %+v", got)
	}
	tree := requireGenerationResult(t, service.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: cfg.ID}))
	if !slices.Equal(tree.Suppressed, []resources.Ref{remote}) || !slices.Contains(tree.Restorable, remote) {
		t.Fatalf("tree suppression = %+v / %+v", tree.Suppressed, tree.Restorable)
	}
	for _, edge := range saved.Snapshot.Edges {
		if edge.InvalidatedAt == "" {
			t.Fatalf("removed source and child must invalidate edges: %+v", edge)
		}
	}
	if saved.Snapshot.SourceIndex("local") >= 0 || saved.Snapshot.SourceIndex("orphan") >= 0 ||
		len(saved.Snapshot.Sources[saved.Snapshot.SourceIndex("manual")].Nodes) != 0 {
		t.Fatalf("deleted local records survived: %+v", saved.Snapshot.Sources)
	}
}

func TestRemoteOriginSuppressionRetainsRestorableSource(t *testing.T) {
	ref := resources.Ref{Kind: "source", ID: "provider"}
	cfg := resources.Configuration{Snapshot: &resources.ConfigurationSnapshot{
		Origin:  &resources.InputOrigin{URL: "https://example.test/config"},
		Sources: []resources.OwnedSource{{ID: "provider", UpstreamKey: "provider", Managed: true}},
	}}
	if code := modifyConfigurationResource(&cfg, ref, true); code != "" {
		t.Fatal(code)
	}
	tree := ConfigurationTree{Remote: true}
	tree.applySnapshot(cfg.Snapshot)
	if !slices.Contains(tree.Suppressed, ref) || !slices.Contains(tree.Restorable, ref) || purgeSuppressedResource(cfg.Snapshot, ref) {
		t.Fatalf("remote provider lost its tombstone or recovery path: %+v", tree)
	}
}

func TestConfigurationReferenceRepairAndDeleteModes(t *testing.T) {
	for _, mode := range []string{"mark-invalid", "replace", "remove-safe"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			w, _, service, _ := open0039Workspace(t, filepath.Join(t.TempDir(), "workspace"))
			old := resources.Ref{Kind: "group", ID: "old"}
			replacement := resources.Ref{Kind: "group", ID: "new"}
			direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
			cfg := resources.Configuration{ID: "config", Name: "Config", Snapshot: &resources.ConfigurationSnapshot{},
				Groups: []resources.Group{
					{ID: old.ID, Name: "Old", Mode: "select", Members: []resources.Ref{direct}},
					{ID: replacement.ID, Name: "New", Mode: "select", Members: []resources.Ref{direct}},
					{ID: "use", Name: "Consumer", Mode: "select", Members: []resources.Ref{old, direct}},
				},
			}
			cfg.Snapshot.SyncMemberEdges(cfg.Groups, "", func() string { return "edge" })
			cfg, err := w.SaveConfiguration(ctx, cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			routing, err := w.SaveRoutingPolicy(ctx, resources.RoutingPolicy{ID: "routing", ConfigID: cfg.ID,
				Name: "Routing", Mode: resources.RoutingReplace,
				LocalRules: []resources.RoutingRule{{ID: "rule", Name: "Final", Final: true, Outbound: old}},
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			dns, err := w.SaveDnsPolicy(ctx, resources.DnsPolicy{ID: "dns", ConfigID: cfg.ID, Name: "DNS",
				Mode: resources.DNSLocal, LocalDNS: resources.DNSDefinition{Enabled: true, DefaultResolverID: "resolver",
					Resolvers: []resources.DNSResolver{{ID: "resolver", Name: "Resolver", Protocol: "udp", Address: "1.1.1.1", Outbound: &old}},
				},
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			next := cfg
			next.RoutingPolicyRef, next.DnsPolicyRef = routing.ID, dns.ID
			cfg, err = w.SaveConfiguration(ctx, next, &cfg)
			if err != nil {
				t.Fatal(err)
			}
			request := ConfigurationChange{ConfigID: cfg.ID, Kind: "delete-resource",
				ExpectedRevision: cfg.Revision, Resource: old, Confirmed: true, AfterDeleteMode: mode}
			if mode == "replace" {
				request.Replacement = &replacement
			}
			cfg = *requireGenerationResult(t, service.ApplyConfigurationChange(ctx, request))
			query := ConfigurationBrokenRefsRequest{ConfigID: cfg.ID}
			broken := requireGenerationResult(t, service.GetBrokenReferences(ctx, query))
			if mode == "mark-invalid" {
				if len(broken.Groups) != 1 || broken.Groups[0].Count != 3 {
					t.Fatalf("default deletion locations = %+v", broken)
				}
				cycle := resources.Ref{Kind: "group", ID: "use"}
				repair := RepairReferencesRequest{ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Target: old, Mode: "replace", Replacement: &cycle}
				if result := service.RepairReferences(ctx, repair); result.OK {
					t.Fatal("self-cycle accepted")
				}
				shared, err := w.SaveConfiguration(ctx, resources.Configuration{ID: "legacy", Name: "Legacy", RoutingPolicyRef: routing.ID}, nil)
				if err != nil {
					t.Fatal(err)
				}
				repair.Replacement = &replacement
				if result := service.RepairReferences(ctx, repair); result.OK || result.Error.Code != "SHARED_REPAIR_POLICY" {
					t.Fatalf("cross-configuration repair = %+v", result)
				}
				unchanged := requireGenerationResult(t, service.GetBrokenReferences(ctx, query))
				if unchanged.Revision != cfg.Revision || unchanged.Groups[0].Count != 3 {
					t.Fatalf("rejected repair changed configuration: %+v", unchanged)
				}
				unbound := shared
				unbound.RoutingPolicyRef = ""
				if _, err := w.SaveConfiguration(ctx, unbound, &shared); err != nil {
					t.Fatal(err)
				}
				repair.Mode, repair.Replacement = "remove", nil
				removed := requireGenerationResult(t, service.RepairReferences(ctx, repair))
				if len(removed.Skipped) != 2 {
					t.Fatalf("unsafe removals = %+v", removed.Skipped)
				}
				repair.Mode, repair.Replacement, repair.ExpectedRevision = "replace", &replacement, removed.Revision
				requireGenerationResult(t, service.RepairReferences(ctx, repair))
				broken = requireGenerationResult(t, service.GetBrokenReferences(ctx, query))
			}
			if mode == "remove-safe" {
				if !slices.Equal(cfg.Groups[1].Members, []resources.Ref{direct}) || len(broken.Groups) != 1 || broken.Groups[0].Count != 2 {
					t.Fatalf("safe deletion = %+v %+v", cfg.Groups, broken.Groups)
				}
				return
			}
			if len(broken.Groups) != 0 {
				t.Fatalf("repair left broken references: %+v", broken.Groups)
			}
			if mode == "replace" {
				if !slices.Equal(cfg.Groups[1].Members, []resources.Ref{replacement, direct}) {
					t.Fatalf("replacement order = %+v", cfg.Groups[1].Members)
				}
				for _, edge := range cfg.Snapshot.Edges {
					if edge.InvalidatedAt != "" {
						t.Fatalf("replacement retained invalidation: %+v", edge)
					}
				}
			}
			savedRoute, routeErr := w.RoutingPolicy(ctx, routing.ID)
			savedDNS, dnsErr := w.DnsPolicy(ctx, dns.ID)
			if routeErr != nil || dnsErr != nil || savedRoute.LocalRules[0].Outbound != replacement ||
				*savedDNS.LocalDNS.Resolvers[0].Outbound != replacement || savedDNS.Revision != savedRoute.Revision {
				t.Fatalf("policies were not repaired in one revision: %+v %+v %v %v", savedRoute, savedDNS, routeErr, dnsErr)
			}
		})
	}
}
