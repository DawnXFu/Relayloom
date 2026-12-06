package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"relayloom/internal/domain/resources"
)

func TestMigrateV4ToV5SplitsSharedPoliciesAndInjectsBindings(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "v4-to-v5")
	w, err := OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}

	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	reject := resources.Ref{Kind: "builtin", ID: "REJECT"}
	rs, err := w.SaveRuleSet(ctx, resources.RuleSet{
		ID: uuid.NewString(), Name: "Domains", SourceKind: "manual",
		Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "example.com"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	sharedRP, err := w.SaveRoutingPolicy(ctx, resources.RoutingPolicy{
		ID: uuid.NewString(), Name: "Shared Routing", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{
			{ID: "r1", Name: "Rule 1", RuleSetIDs: []string{rs.ID}},
			{ID: "rf", Name: "Final", Final: true},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	orphanRP, err := w.SaveRoutingPolicy(ctx, resources.RoutingPolicy{
		ID: uuid.NewString(), Name: "Orphan Routing", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{{ID: "of", Name: "Final", Final: true}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	sharedDP, err := w.SaveDnsPolicy(ctx, resources.DnsPolicy{
		ID: uuid.NewString(), Name: "Shared DNS", Mode: resources.DNSLocal,
		LocalDNS: resources.DNSDefinition{
			Enabled: true, DefaultResolverID: "d1",
			Resolvers: []resources.DNSResolver{{ID: "d1", Name: "D1", Protocol: "udp", Address: "1.1.1.1"}},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	writeV4Config := func(id, name string, catBindings, dnsBindings map[string]resources.Ref) {
		t.Helper()
		if _, err := w.db.ExecContext(ctx, `INSERT INTO object_identity(id,kind) VALUES (?,'configuration')`, id); err != nil {
			t.Fatal(err)
		}
		payload := v4SealedConfiguration{
			Configuration: resources.Configuration{
				ID: id, Name: name, Revision: "1",
				RoutingPolicyRef: sharedRP.ID,
				DnsPolicyRef:     sharedDP.ID,
			},
			CategoryBindings:         catBindings,
			ResolverOutboundBindings: dnsBindings,
		}
		sealed, err := w.sealRoutingValue(id, "configuration", payload)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.db.ExecContext(ctx, `INSERT INTO configuration (id, payload) VALUES (?, ?)`, id, sealed); err != nil {
			t.Fatal(err)
		}
	}

	writeV4Config("cfg-a", "Config A", map[string]resources.Ref{"r1": direct, "rf": reject}, map[string]resources.Ref{"d1": direct})
	writeV4Config("cfg-b", "Config B", map[string]resources.Ref{"r1": reject, "rf": direct}, map[string]resources.Ref{"d1": direct})

	if _, err := w.db.ExecContext(ctx, `PRAGMA user_version = 4`); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(checkpoint(ctx, w.db), w.Close()); err != nil {
		t.Fatal(err)
	}

	migrated, err := OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatalf("v4->v5 migration failed: %v", err)
	}
	defer migrated.Close()

	var version int
	if err := migrated.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil || version != 5 {
		t.Fatalf("expected user_version=5, got %d (err=%v)", version, err)
	}

	cfgA, err := migrated.ConfigurationByID(ctx, "cfg-a")
	if err != nil {
		t.Fatal(err)
	}
	cfgB, err := migrated.ConfigurationByID(ctx, "cfg-b")
	if err != nil {
		t.Fatal(err)
	}
	if cfgA.RoutingPolicyRef == "" || cfgB.RoutingPolicyRef == "" || cfgA.RoutingPolicyRef == cfgB.RoutingPolicyRef {
		t.Fatalf("expected shared routing policy to split into 2 private copies: A=%q B=%q", cfgA.RoutingPolicyRef, cfgB.RoutingPolicyRef)
	}
	if cfgA.DnsPolicyRef == "" || cfgB.DnsPolicyRef == "" || cfgA.DnsPolicyRef == cfgB.DnsPolicyRef {
		t.Fatalf("expected shared dns policy to split into 2 private copies: A=%q B=%q", cfgA.DnsPolicyRef, cfgB.DnsPolicyRef)
	}

	rpA, err := migrated.RoutingPolicy(ctx, cfgA.RoutingPolicyRef)
	if err != nil || rpA.ConfigID != "cfg-a" || rpA.LocalRules[0].Outbound != direct || rpA.LocalRules[1].Outbound != reject {
		t.Fatalf("cfg-a routing policy mismatch: %+v (err=%v)", rpA, err)
	}
	rpB, err := migrated.RoutingPolicy(ctx, cfgB.RoutingPolicyRef)
	if err != nil || rpB.ConfigID != "cfg-b" || rpB.LocalRules[0].Outbound != reject || rpB.LocalRules[1].Outbound != direct {
		t.Fatalf("cfg-b routing policy mismatch: %+v (err=%v)", rpB, err)
	}
	dpA, err := migrated.DnsPolicy(ctx, cfgA.DnsPolicyRef)
	if err != nil || dpA.ConfigID != "cfg-a" || dpA.LocalDNS.Resolvers[0].Outbound == nil || *dpA.LocalDNS.Resolvers[0].Outbound != direct {
		t.Fatalf("cfg-a dns policy mismatch: %+v (err=%v)", dpA, err)
	}
	if _, err := migrated.RoutingPolicy(ctx, orphanRP.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected orphaned routing policy to be tombstoned, got err=%v", err)
	}
}
