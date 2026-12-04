package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"

	"relayloom/internal/domain/resources"
)

// dropV4PolicyTables removes tables that only the version-4 schema creates,
// so a simulated v3 fixture looks like a real v3 file.
func dropV4PolicyTables(t *testing.T, ctx context.Context, w *Workspace) {
	t.Helper()
	if _, err := w.db.ExecContext(ctx, `DROP TABLE IF EXISTS rule_set; DROP TABLE IF EXISTS routing_policy; DROP TABLE IF EXISTS dns_policy`); err != nil {
		t.Fatal(err)
	}
}

func createEmptyV3Database(t *testing.T, dir string) (*Workspace, string) {
	t.Helper()
	ctx := t.Context()
	w, err := OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	dropV4PolicyTables(t, ctx, w)
	if _, err := w.db.ExecContext(ctx, `PRAGMA user_version = 3`); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dir, "workspace.sqlite")
	if err := errors.Join(checkpoint(ctx, w.db), w.Close()); err != nil {
		t.Fatal(err)
	}
	return nil, dbPath
}

func TestV3ToV4MigrationEmptyWorkspaceAndBackup(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "v3-empty")
	_, dbPath := createEmptyV3Database(t, dir)

	reopened, err := OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatalf("empty v3 workspace failed to migrate: %v", err)
	}
	defer reopened.Close()

	var version int
	if err := reopened.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil || version != 4 {
		t.Fatalf("expected user_version=4, got %d (err=%v)", version, err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	foundBackup := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "workspace.v3.bak-") && strings.HasSuffix(e.Name(), ".sqlite") {
			foundBackup = true
			break
		}
	}
	if !foundBackup {
		t.Fatalf("expected v3 pre-migration backup in %s, entries=%v", dir, entries)
	}
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatal(err)
	}
}

func TestV3ToV4MigrationRejectsUnsupportedVersions(t *testing.T) {
	ctx := t.Context()
	for _, badVer := range []int{2, 5, 99} {
		dir := filepath.Join(t.TempDir(), "bad-ver")
		_, dbPath := createEmptyV3Database(t, dir)
		db, err := sql.Open("sqlite", databaseURL(dbPath, "rw"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", badVer)); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
		_ = db.Close()

		_, err = OpenWorkspace(ctx, dir)
		if !errors.Is(err, ErrUnsupportedWorkspace) {
			t.Fatalf("version %d: expected ErrUnsupportedWorkspace, got %v", badVer, err)
		}
	}
}

func TestV3ToV4MigrationManualImportedDualLayerAndRuleSetCollision(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "v3-full")
	w, err := OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	// Seed a workspace source and node for manual config references.
	srcID := "src-1"
	nodeID := "node-1"
	if _, err := w.db.ExecContext(ctx, `INSERT INTO object_identity (id, kind) VALUES (?, 'source')`, srcID); err != nil {
		t.Fatal(err)
	}
	if _, err := w.db.ExecContext(ctx, `INSERT INTO object_identity (id, kind, owner_id) VALUES (?, 'proxy_node', ?)`, nodeID, srcID); err != nil {
		t.Fatal(err)
	}
	if err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		return applySchema(ctx, tx)
	}); err != nil {
		t.Fatal(err)
	}

	sharedCollisionID := "rule-set-collision"

	// Raw v3 JSON fixtures. These deliberately use the real v3 persisted keys:
	// RoutingRule.Final is "isFinal", and LocalPolicy uses
	// subscriptionRouting/localRouting/subscriptionDns/localDns.
	manualJSON := `{
		"id":"cfg-1-manual","name":"Manual Config","revision":"1",
		"scope":[{"kind":"source","id":"src-1"}],
		"groups":[],
		"ruleSets":[{"id":"rule-set-collision","name":"Manual Set","sourceKind":"manual",
			"atoms":[{"kind":"suffix","value":"manual.example"}]}],
		"routing":{"rules":[
			{"id":"r-man-1","name":"Match","ruleSetIds":["rule-set-collision"],"outbound":{"kind":"node","id":"node-1"}},
			{"id":"r-man-final","name":"Final","isFinal":true,"outbound":{"kind":"builtin","id":"DIRECT"}}
		]},
		"dns":{"enabled":true,"defaultResolverId":"dns-man-1",
			"resolvers":[{"id":"dns-man-1","name":"UDP","protocol":"udp","address":"1.1.1.1","outbound":{"kind":"builtin","id":"DIRECT"}}],
			"matches":[{"ruleSetId":"rule-set-collision","resolverId":"dns-man-1"}]},
		"connectionPreferences":[],
		"targets":[{"id":"t-man-1","format":"mihomo"}]
	}`

	importedJSON := `{
		"id":"cfg-2-imported","name":"Imported Config","revision":"2",
		"scope":[{"kind":"source","id":"priv-src"}],
		"groups":[],
		"ruleSets":[{"id":"rule-set-collision","name":"Imported Set","sourceKind":"manual",
			"atoms":[{"kind":"suffix","value":"imported.example"}]}],
		"routing":{"rules":[
			{"id":"r-top-1","name":"Top Rule","ruleSetIds":["rule-set-collision"],"outbound":{"kind":"builtin","id":"DIRECT"}}
		]},
		"dns":{"enabled":true,"defaultResolverId":"dns-sub-1",
			"resolvers":[{"id":"dns-sub-1","name":"Sub DNS","protocol":"udp","address":"8.8.8.8","outbound":{"kind":"builtin","id":"DIRECT"}}],
			"matches":[{"ruleSetId":"rule-set-collision","resolverId":"dns-sub-1"}]},
		"connectionPreferences":[],
		"targets":[{"id":"t-imp-1","format":"singbox"}],
		"private":{
			"Origin":{"ID":"priv-origin","URL":"https://sub.example/config"},
			"Sources":[{"ID":"priv-src","Name":"Private","Nodes":[{"ID":"priv-node","Name":"P1"}]}],
			"Bindings":[{"Kind":"rule_set","UpstreamKey":"k1","LocalID":"rule-set-collision","Managed":true}],
			"Policy":{
				"routingMode":"overlay",
				"localRouting":{"rules":[
					{"id":"r-custom-1","name":"Custom Rule","ruleSetIds":["rule-set-collision"],"outbound":{"kind":"builtin","id":"DIRECT"}}
				]},
				"subscriptionRouting":{"rules":[
					{"id":"r-sub-1","name":"Sub Rule","ruleSetIds":["rule-set-collision"],"outbound":{"kind":"builtin","id":"DIRECT"}},
					{"id":"r-sub-final","name":"Sub Final","isFinal":true,"outbound":{"kind":"builtin","id":"DIRECT"}}
				]},
				"dnsMode":"local",
				"localDns":{"enabled":true,"defaultResolverId":"dns-custom-1",
					"resolvers":[{"id":"dns-custom-1","name":"Local DNS","protocol":"udp","address":"9.9.9.9","outbound":{"kind":"builtin","id":"DIRECT"}}],
					"matches":[{"ruleSetId":"rule-set-collision","resolverId":"dns-custom-1"}]},
				"subscriptionDns":{"enabled":true,"defaultResolverId":"dns-sub-1",
					"resolvers":[{"id":"dns-sub-1","name":"Sub DNS","protocol":"udp","address":"8.8.8.8","outbound":{"kind":"builtin","id":"DIRECT"}}],
					"matches":[{"ruleSetId":"rule-set-collision","resolverId":"dns-sub-1"}]}
			}
		}
	}`

	insertV3 := func(id, raw string, targets []string) {
		sealed, err := w.SealPayload(PayloadIdentity{ObjectID: id, Kind: "configuration", Version: 1}, []byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.db.ExecContext(ctx, `INSERT INTO object_identity (id, kind) VALUES (?, 'configuration')`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := w.db.ExecContext(ctx, `INSERT INTO configuration (id, payload) VALUES (?, ?)`, id, sealed); err != nil {
			t.Fatal(err)
		}
		for _, tgt := range targets {
			if _, err := w.db.ExecContext(ctx, `INSERT INTO object_identity (id, kind, owner_id) VALUES (?, 'target', ?)`, tgt, id); err != nil {
				t.Fatal(err)
			}
		}
	}
	insertV3("cfg-1-manual", manualJSON, []string{"t-man-1"})
	insertV3("cfg-2-imported", importedJSON, []string{"t-imp-1"})

	dropV4PolicyTables(t, ctx, w)
	if _, err := w.db.ExecContext(ctx, `PRAGMA user_version = 3`); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(checkpoint(ctx, w.db), w.Close()); err != nil {
		t.Fatal(err)
	}

	migrated, err := OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatalf("v3->v4 migration failed: %v", err)
	}
	defer migrated.Close()

	var version int
	if err := migrated.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil || version != 4 {
		t.Fatalf("expected user_version=4, got %d (err=%v)", version, err)
	}

	ruleSets, err := migrated.RuleSets(ctx)
	if err != nil || len(ruleSets) != 2 {
		t.Fatalf("expected 2 migrated RuleSets, got %d (err=%v)", len(ruleSets), err)
	}
	if ruleSets[0].ID == ruleSets[1].ID {
		t.Fatalf("expected RuleSet ID collision to be resolved, got duplicate %q", ruleSets[0].ID)
	}
	ruleSetsMap := make(map[string]resources.RuleSet, len(ruleSets))
	for _, set := range ruleSets {
		ruleSetsMap[set.ID] = set
	}

	configs, err := migrated.Configurations(ctx)
	if err != nil || len(configs) != 2 {
		t.Fatalf("expected 2 configurations, got %d (err=%v)", len(configs), err)
	}

	var gotManual, gotImported resources.Configuration
	for _, c := range configs {
		switch c.ID {
		case "cfg-1-manual":
			gotManual = c
		case "cfg-2-imported":
			gotImported = c
		}
	}
	if gotManual.RoutingPolicyRef == "" || gotManual.DnsPolicyRef == "" {
		t.Fatalf("manual config missing policy refs: %+v", gotManual)
	}
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	nodeRef := resources.Ref{Kind: "node", ID: nodeID}
	if gotManual.CategoryBindings["r-man-1"] != nodeRef || gotManual.ResolverOutboundBindings["dns-man-1"] != direct {
		t.Fatalf("manual config bindings lost: cat=%+v dns=%+v", gotManual.CategoryBindings, gotManual.ResolverOutboundBindings)
	}
	rpMan, err := migrated.RoutingPolicy(ctx, gotManual.RoutingPolicyRef)
	if err != nil || rpMan.Mode != resources.RoutingReplace || rpMan.Origin != nil {
		t.Fatalf("manual RoutingPolicy invalid: %+v (err=%v)", rpMan, err)
	}
	if len(rpMan.LocalRules) != 2 || !rpMan.LocalRules[1].Final || rpMan.LocalRules[1].ID != "r-man-final" {
		t.Fatalf("manual RoutingPolicy lost rules/final: %+v", rpMan.LocalRules)
	}
	if result := resources.ValidateRoutingPolicy(rpMan, ruleSetsMap, resources.RoutingPolicyOptions{}); !result.OK() {
		t.Fatalf("manual RoutingPolicy failed validation: %+v", result)
	}
	if rules, err := rpMan.EffectiveRules(); err != nil || len(rules) != 2 || !rules[1].Final {
		t.Fatalf("manual RoutingPolicy effective rules invalid: %+v (err=%v)", rules, err)
	}
	dpMan, err := migrated.DnsPolicy(ctx, gotManual.DnsPolicyRef)
	if err != nil || dpMan.Mode != resources.DNSLocal || dpMan.LocalDNS.DefaultResolverID != "dns-man-1" {
		t.Fatalf("manual DnsPolicy invalid: %+v (err=%v)", dpMan, err)
	}
	if result := resources.ValidateDnsPolicy(dpMan, ruleSetsMap, resources.DnsPolicyOptions{}); !result.OK() {
		t.Fatalf("manual DnsPolicy failed validation: %+v", result)
	}
	if def, err := dpMan.EffectiveDNS(); err != nil || def.DefaultResolverID != "dns-man-1" {
		t.Fatalf("manual DnsPolicy effective DNS invalid: %+v (err=%v)", def, err)
	}

	if gotImported.RoutingPolicyRef == "" || gotImported.DnsPolicyRef == "" || gotImported.Snapshot == nil {
		t.Fatalf("imported config missing refs or snapshot: %+v", gotImported)
	}
	rpImp, err := migrated.RoutingPolicy(ctx, gotImported.RoutingPolicyRef)
	if err != nil || rpImp.Mode != resources.RoutingOverlay || rpImp.Origin == nil || rpImp.Origin.SourceConfigID != "cfg-2-imported" {
		t.Fatalf("imported RoutingPolicy invalid: %+v (err=%v)", rpImp, err)
	}
	if len(rpImp.LocalRules) != 1 || len(rpImp.SubscriptionRules) != 2 {
		t.Fatalf("imported RoutingPolicy lost dual-layer rules (real v3 keys not decoded?): %+v", rpImp)
	}
	// The top-level routing.rules intentionally differ from
	// subscriptionRouting so a regression that falls back to the top-level key
	// is observable.
	if rpImp.SubscriptionRules[0].ID != "r-sub-1" || rpImp.SubscriptionRules[1].ID != "r-sub-final" {
		t.Fatalf("imported RoutingPolicy did not decode subscriptionRouting: %+v", rpImp.SubscriptionRules)
	}
	if !rpImp.SubscriptionRules[1].Final || rpImp.LocalRules[0].Final {
		t.Fatalf("imported RoutingPolicy lost the subscription final rule: %+v", rpImp)
	}
	remappedSetID := rpImp.LocalRules[0].RuleSetIDs[0]
	if remappedSetID == sharedCollisionID {
		t.Fatalf("expected imported config's colliding RuleSetID to be remapped")
	}
	if rpImp.SubscriptionRules[0].RuleSetIDs[0] != remappedSetID {
		t.Fatalf("expected subscription layer to share the remapped RuleSetID %q, got %+v", remappedSetID, rpImp.SubscriptionRules)
	}
	if gotImported.Snapshot.Bindings[0].LocalID != remappedSetID {
		t.Fatalf("expected Snapshot.Bindings to remap RuleSet LocalID to %q, got %+v", remappedSetID, gotImported.Snapshot.Bindings)
	}
	if result := resources.ValidateRoutingPolicy(rpImp, ruleSetsMap, resources.RoutingPolicyOptions{}); !result.OK() {
		t.Fatalf("imported RoutingPolicy failed validation: %+v", result)
	}
	if rules, err := rpImp.EffectiveRules(); err != nil || len(rules) != 3 || !rules[2].Final {
		t.Fatalf("imported RoutingPolicy effective rules invalid: %+v (err=%v)", rules, err)
	}

	dpImp, err := migrated.DnsPolicy(ctx, gotImported.DnsPolicyRef)
	if err != nil || dpImp.Mode != resources.DNSLocal ||
		dpImp.LocalDNS.DefaultResolverID != "dns-custom-1" || dpImp.SubscriptionDNS.DefaultResolverID != "dns-sub-1" {
		t.Fatalf("imported DnsPolicy lost dual-layer or normalized mode: %+v (err=%v)", dpImp, err)
	}
	if len(dpImp.LocalDNS.Resolvers) != 1 || len(dpImp.SubscriptionDNS.Resolvers) != 1 {
		t.Fatalf("imported DnsPolicy lost declared resolvers: %+v", dpImp)
	}
	if dpImp.LocalDNS.Matches[0].RuleSetID != remappedSetID || dpImp.SubscriptionDNS.Matches[0].RuleSetID != remappedSetID {
		t.Fatalf("expected both DNS layers to remap matches to %q: %+v", remappedSetID, dpImp)
	}
	if result := resources.ValidateDnsPolicy(dpImp, ruleSetsMap, resources.DnsPolicyOptions{}); !result.OK() {
		t.Fatalf("imported DnsPolicy failed validation: %+v", result)
	}
	if def, err := dpImp.EffectiveDNS(); err != nil || def.DefaultResolverID != "dns-custom-1" {
		t.Fatalf("imported DnsPolicy effective DNS invalid: %+v (err=%v)", def, err)
	}
	if gotImported.ResolverOutboundBindings["dns-custom-1"] != direct || gotImported.ResolverOutboundBindings["dns-sub-1"] != direct {
		t.Fatalf("imported config missing dual-layer resolver bindings: %+v", gotImported.ResolverOutboundBindings)
	}

	// Migration-generated policy names are neutral (configuration-derived).
	if rpMan.Name != "Manual Config" || dpMan.Name != "Manual Config DNS" {
		t.Fatalf("unexpected manual policy names: %q / %q", rpMan.Name, dpMan.Name)
	}
	if rpImp.Name != "Imported Config" || dpImp.Name != "Imported Config DNS" {
		t.Fatalf("unexpected imported policy names: %q / %q", rpImp.Name, dpImp.Name)
	}

	// Verify configuration_reference indexes policy refs for BOTH manual and snapshot configs.
	for _, pair := range []struct {
		ref string
		cfg string
	}{
		{gotManual.RoutingPolicyRef, gotManual.ID},
		{gotManual.DnsPolicyRef, gotManual.ID},
		{gotImported.RoutingPolicyRef, gotImported.ID},
		{gotImported.DnsPolicyRef, gotImported.ID},
	} {
		refs, err := migrated.ReferencingConfigurations(ctx, pair.ref)
		if err != nil || !slices.Equal(refs, []string{pair.cfg}) {
			t.Fatalf("ReferencingConfigurations(%s) = %v (err=%v), want [%s]", pair.ref, refs, err, pair.cfg)
		}
	}
}

func TestV3ToV4MigrationPreservesDisabledDeclaredDNS(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "v3-disabled-dns")
	w, err := OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		return applySchema(ctx, tx)
	}); err != nil {
		t.Fatal(err)
	}
	// v3 permitted dns.enable=false with declared resolvers. The migration must
	// keep the definition instead of silently dropping it.
	raw := `{
		"id":"cfg-disabled","name":"Disabled DNS","revision":"1",
		"scope":[],"groups":[],"ruleSets":[],
		"routing":{"rules":[{"id":"r-final","name":"Final","isFinal":true,"outbound":{"kind":"builtin","id":"DIRECT"}}]},
		"dns":{"enabled":false,"defaultResolverId":"dns-1",
			"resolvers":[{"id":"dns-1","name":"UDP","protocol":"udp","address":"1.1.1.1","outbound":{"kind":"builtin","id":"DIRECT"}}],
			"matches":[]},
		"connectionPreferences":[],
		"targets":[]
	}`
	sealed, err := w.SealPayload(PayloadIdentity{ObjectID: "cfg-disabled", Kind: "configuration", Version: 1}, []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.db.ExecContext(ctx, `INSERT INTO object_identity (id, kind) VALUES ('cfg-disabled','configuration')`); err != nil {
		t.Fatal(err)
	}
	if _, err := w.db.ExecContext(ctx, `INSERT INTO configuration (id, payload) VALUES ('cfg-disabled', ?)`, sealed); err != nil {
		t.Fatal(err)
	}
	dropV4PolicyTables(t, ctx, w)
	if _, err := w.db.ExecContext(ctx, `PRAGMA user_version = 3`); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(checkpoint(ctx, w.db), w.Close()); err != nil {
		t.Fatal(err)
	}

	migrated, err := OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatalf("migration of disabled declared DNS failed: %v", err)
	}
	defer migrated.Close()
	configs, err := migrated.Configurations(ctx)
	if err != nil || len(configs) != 1 || configs[0].DnsPolicyRef == "" {
		t.Fatalf("expected a migrated DnsPolicyRef, got %+v (err=%v)", configs, err)
	}
	dp, err := migrated.DnsPolicy(ctx, configs[0].DnsPolicyRef)
	if err != nil {
		t.Fatal(err)
	}
	if dp.Mode != resources.DNSLocal || dp.LocalDNS.Enabled || len(dp.LocalDNS.Resolvers) != 1 ||
		dp.LocalDNS.Resolvers[0].ID != "dns-1" {
		t.Fatalf("disabled declared DNS definition was lost or re-enabled: %+v", dp)
	}
}

func TestV3ToV4MigrationPreservesPreV3DatabaseBytes(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "v3-too-old")
	_, dbPath := createEmptyV3Database(t, dir)
	db, err := sql.Open("sqlite", databaseURL(dbPath, "rw"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `PRAGMA user_version = 2`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if workspace, err := OpenWorkspace(ctx, dir); workspace != nil || !errors.Is(err, ErrUnsupportedWorkspace) {
		if workspace != nil {
			workspace.Close()
		}
		t.Fatalf("expected ErrUnsupportedWorkspace for schema 2, got %v", err)
	}
	after, err := os.ReadFile(dbPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("schema <3 database bytes changed: %v", err)
	}
}

func TestV3ToV4MigrationRollsBackOnCorruptPayload(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "v3-rollback")
	w, err := OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		return applySchema(ctx, tx)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.db.ExecContext(ctx, `
		INSERT INTO object_identity (id, kind) VALUES ('corrupt-cfg', 'configuration');
		INSERT INTO configuration (id, payload) VALUES ('corrupt-cfg', X'deadbeef');
		DROP TABLE IF EXISTS rule_set; DROP TABLE IF EXISTS routing_policy; DROP TABLE IF EXISTS dns_policy;
		PRAGMA user_version = 3;
	`); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(checkpoint(ctx, w.db), w.Close()); err != nil {
		t.Fatal(err)
	}

	if _, err := OpenWorkspace(ctx, dir); err == nil {
		t.Fatal("expected migration to fail on corrupt v3 configuration payload")
	}
	// Verify DB rolled back to user_version = 3 cleanly.
	db, err := sql.Open("sqlite", databaseURL(filepath.Join(dir, "workspace.sqlite"), "ro"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil || version != 3 {
		t.Fatalf("expected rollback to keep user_version=3, got %d (err=%v)", version, err)
	}
}

// migrateRawV3Configurations seeds raw v3 configuration payloads, marks the
// schema as v3, and reopens the workspace so the migration runs.
func migrateRawV3Configurations(t *testing.T, dir string, raws map[string]string) *Workspace {
	t.Helper()
	ctx := t.Context()
	w, err := OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		return applySchema(ctx, tx)
	}); err != nil {
		t.Fatal(err)
	}
	for id, raw := range raws {
		sealed, err := w.SealPayload(PayloadIdentity{ObjectID: id, Kind: "configuration", Version: 1}, []byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.db.ExecContext(ctx, `INSERT INTO object_identity (id, kind) VALUES (?, 'configuration')`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := w.db.ExecContext(ctx, `INSERT INTO configuration (id, payload) VALUES (?, ?)`, id, sealed); err != nil {
			t.Fatal(err)
		}
	}
	dropV4PolicyTables(t, ctx, w)
	if _, err := w.db.ExecContext(ctx, `PRAGMA user_version = 3`); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(checkpoint(ctx, w.db), w.Close()); err != nil {
		t.Fatal(err)
	}
	migrated, err := OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatalf("v3->v4 migration failed: %v", err)
	}
	t.Cleanup(func() { _ = migrated.Close() })
	return migrated
}

// TestV3ToV4MigrationKeepsDanglingRuleSetReferences reproduces the state left
// by v3 delete-resource: removing a RuleSet did not strip references from the
// routing policy. Such a workspace must still open.
func TestV3ToV4MigrationKeepsDanglingRuleSetReferences(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "v3-dangling")
	raw := `{
		"id":"cfg-dangling","name":"Dangling Config","revision":"1",
		"scope":[],"groups":[],"ruleSets":[],
		"routing":{"rules":[
			{"id":"r-dangling","name":"Dangling","ruleSetIds":["deleted-set"],"outbound":{"kind":"builtin","id":"DIRECT"}},
			{"id":"r-final","name":"Final","isFinal":true,"outbound":{"kind":"builtin","id":"DIRECT"}}
		]},
		"dns":{"enabled":false,"resolvers":[],"matches":[]},
		"connectionPreferences":[],"targets":[]
	}`
	migrated := migrateRawV3Configurations(t, dir, map[string]string{"cfg-dangling": raw})

	configs, err := migrated.Configurations(ctx)
	if err != nil || len(configs) != 1 || configs[0].RoutingPolicyRef == "" {
		t.Fatalf("expected migrated configuration with a RoutingPolicy, got %+v (err=%v)", configs, err)
	}
	rp, err := migrated.RoutingPolicy(ctx, configs[0].RoutingPolicyRef)
	if err != nil {
		t.Fatal(err)
	}
	if len(rp.LocalRules) != 2 || !slices.Equal(rp.LocalRules[0].RuleSetIDs, []string{"deleted-set"}) {
		t.Fatalf("migration did not preserve the dangling RuleSet reference: %+v", rp.LocalRules)
	}
}

// TestV3ToV4MigrationKeepsFollowPolicyWithLocalLayers covers v3 follow mode
// where the subscription layer is empty but local routing/DNS remain populated.
func TestV3ToV4MigrationKeepsFollowPolicyWithLocalLayers(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "v3-follow-local")
	raw := `{
		"id":"cfg-follow","name":"Follow Local","revision":"1",
		"scope":[],"groups":[],
		"ruleSets":[{"id":"rs-local","name":"Local Set","sourceKind":"manual",
			"atoms":[{"kind":"suffix","value":"local.example"}]}],
		"routing":{"rules":[]},
		"dns":{"enabled":false,"resolvers":[],"matches":[]},
		"connectionPreferences":[],"targets":[],
		"private":{
			"Origin":{"ID":"origin-follow","URL":"https://sub.example/follow"},
			"Policy":{
				"routingMode":"follow",
				"subscriptionRouting":{"rules":[]},
				"localRouting":{"rules":[
					{"id":"local-rule","name":"Local","ruleSetIds":["rs-local"],"outbound":{"kind":"builtin","id":"DIRECT"}}
				]},
				"dnsMode":"follow",
				"subscriptionDns":{"enabled":false,"resolvers":[],"matches":[]},
				"localDns":{"enabled":true,"defaultResolverId":"dns-local",
					"resolvers":[{"id":"dns-local","name":"Local DNS","protocol":"udp","address":"9.9.9.9","outbound":{"kind":"builtin","id":"DIRECT"}}],
					"matches":[]}
			}
		}
	}`
	migrated := migrateRawV3Configurations(t, dir, map[string]string{"cfg-follow": raw})

	configs, err := migrated.Configurations(ctx)
	if err != nil || len(configs) != 1 || configs[0].RoutingPolicyRef == "" || configs[0].DnsPolicyRef == "" {
		t.Fatalf("expected migrated policies, got %+v (err=%v)", configs, err)
	}
	rp, err := migrated.RoutingPolicy(ctx, configs[0].RoutingPolicyRef)
	if err != nil || rp.Mode != resources.PolicyFollow {
		t.Fatalf("expected follow RoutingPolicy, got %+v (err=%v)", rp, err)
	}
	if len(rp.SubscriptionRules) != 0 || len(rp.LocalRules) != 1 || rp.LocalRules[0].ID != "local-rule" {
		t.Fatalf("follow RoutingPolicy layers were not preserved: %+v", rp)
	}
	dp, err := migrated.DnsPolicy(ctx, configs[0].DnsPolicyRef)
	if err != nil || dp.Mode != resources.PolicyFollow {
		t.Fatalf("expected follow DnsPolicy, got %+v (err=%v)", dp, err)
	}
	if !dp.LocalDNS.Enabled || len(dp.LocalDNS.Resolvers) != 1 || dp.LocalDNS.DefaultResolverID != "dns-local" {
		t.Fatalf("local DNS layer was not preserved: %+v", dp.LocalDNS)
	}
	if dp.SubscriptionDNS.Enabled || len(dp.SubscriptionDNS.Resolvers) != 0 {
		t.Fatalf("empty subscription DNS layer was not preserved: %+v", dp.SubscriptionDNS)
	}
}

// TestV3ToV4MigrationTruncatesLongPolicyNames ensures configuration-derived
// policy names stay within the 160-byte limit and do not split a rune.
func TestV3ToV4MigrationTruncatesLongPolicyNames(t *testing.T) {
	const limit = 160
	name := strings.Repeat("测", 53) + "a"
	if len(name) != limit {
		t.Fatalf("fixture name should be %d bytes, got %d", limit, len(name))
	}
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "v3-long-name")
	raw := fmt.Sprintf(`{
		"id":"cfg-long","name":%q,"revision":"1",
		"scope":[],"groups":[],"ruleSets":[],
		"routing":{"rules":[{"id":"r-final","name":"Final","isFinal":true,"outbound":{"kind":"builtin","id":"DIRECT"}}]},
		"dns":{"enabled":true,"defaultResolverId":"dns-1",
			"resolvers":[{"id":"dns-1","name":"UDP","protocol":"udp","address":"1.1.1.1","outbound":{"kind":"builtin","id":"DIRECT"}}],
			"matches":[]},
		"connectionPreferences":[],"targets":[]
	}`, name)
	migrated := migrateRawV3Configurations(t, dir, map[string]string{"cfg-long": raw})

	configs, err := migrated.Configurations(ctx)
	if err != nil || len(configs) != 1 {
		t.Fatalf("expected migrated configuration, got %+v (err=%v)", configs, err)
	}
	rp, err := migrated.RoutingPolicy(ctx, configs[0].RoutingPolicyRef)
	if err != nil {
		t.Fatal(err)
	}
	dp, err := migrated.DnsPolicy(ctx, configs[0].DnsPolicyRef)
	if err != nil {
		t.Fatal(err)
	}
	if len(rp.Name) > limit || !utf8.ValidString(rp.Name) {
		t.Fatalf("routing policy name is not valid within %d bytes: %q (%d)", limit, rp.Name, len(rp.Name))
	}
	if len(dp.Name) > limit || !utf8.ValidString(dp.Name) || !strings.HasSuffix(dp.Name, " DNS") {
		t.Fatalf("dns policy name is not valid within %d bytes: %q (%d)", limit, dp.Name, len(dp.Name))
	}
}

func TestPolicyCRUDTombstoneAndForeignKeyRetention(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "v4-tombstone")
	w, err := OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	rs, err := w.SaveRuleSet(ctx, resources.RuleSet{
		ID: uuid.NewString(), Name: "Set", SourceKind: "manual",
		Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "example.com"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rp, err := w.SaveRoutingPolicy(ctx, resources.RoutingPolicy{
		ID: uuid.NewString(), Name: "Routing", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{
			{ID: "r1", Name: "One", RuleSetIDs: []string{rs.ID}},
			{ID: "final", Name: "Final", Final: true},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	dp, err := w.SaveDnsPolicy(ctx, resources.DnsPolicy{
		ID: uuid.NewString(), Name: "DNS", Mode: resources.DNSLocal,
		LocalDNS: resources.DNSDefinition{
			Enabled: true, DefaultResolverID: "d1",
			Resolvers: []resources.DNSResolver{{ID: "d1", Name: "UDP", Protocol: "udp", Address: "1.1.1.1"}},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Optimistic revision check rejects stale previous.
	stale := rp
	stale.Revision = "0"
	if _, err := w.SaveRoutingPolicy(ctx, rp, &stale); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("expected ErrRevisionConflict, got %v", err)
	}

	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	cfg, err := w.SaveConfiguration(ctx, resources.Configuration{
		ID:                       uuid.NewString(),
		Name:                     "Cfg",
		RoutingPolicyRef:         rp.ID,
		CategoryBindings:         map[string]resources.Ref{"r1": direct, "final": direct},
		DnsPolicyRef:             dp.ID,
		ResolverOutboundBindings: map[string]resources.Ref{"d1": direct},
		Targets:                  []resources.Target{{ID: uuid.NewString(), Format: "mihomo"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	var seq int64
	if err := w.db.QueryRowContext(ctx, `SELECT change_seq FROM workspace_meta WHERE id=1`).Scan(&seq); err != nil {
		t.Fatal(err)
	}
	if _, err := w.DeleteRoutingPolicy(ctx, rp.ID, seq); err != nil {
		t.Fatalf("DeleteRoutingPolicy failed: %v", err)
	}
	if _, err := w.RoutingPolicy(ctx, rp.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected deleted RoutingPolicy to return ErrNotFound, got %v", err)
	}
	// object_identity row must still exist with tombstone=1 so configuration_reference FK holds.
	var tombstone bool
	if err := w.db.QueryRowContext(ctx, `SELECT tombstone FROM object_identity WHERE id=?`, rp.ID).Scan(&tombstone); err != nil || !tombstone {
		t.Fatalf("expected tombstoned object_identity row for %s, got tombstone=%v err=%v", rp.ID, tombstone, err)
	}
	refs, err := w.ReferencingConfigurations(ctx, rp.ID)
	if err != nil || !slices.Equal(refs, []string{cfg.ID}) {
		t.Fatalf("expected referencing configuration %s preserved across tombstone, got %v (err=%v)", cfg.ID, refs, err)
	}
}

type v3IdentityRow struct {
	ID           string
	Kind         string
	Owner        string
	Tombstone    int
	NameRedacted string
}

type v3DatabaseState struct {
	Version    int
	ChangeSeq  int64
	Identities []v3IdentityRow
	Configs    map[string][]byte
}

// readV3DatabaseState captures the raw v3 tables so a failed migration can be
// compared byte-for-byte against the pre-migration snapshot.
func readV3DatabaseState(t *testing.T, ctx context.Context, dbPath string) v3DatabaseState {
	t.Helper()
	db, err := sql.Open("sqlite", databaseURL(dbPath, "ro"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var state v3DatabaseState
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&state.Version); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT change_seq FROM workspace_meta WHERE id=1`).Scan(&state.ChangeSeq); err != nil {
		t.Fatal(err)
	}
	rows, err := db.QueryContext(ctx, `
		SELECT id, kind, COALESCE(owner_id,''), tombstone, COALESCE(name_redacted,'')
		FROM object_identity ORDER BY id
	`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var row v3IdentityRow
		if err := rows.Scan(&row.ID, &row.Kind, &row.Owner, &row.Tombstone, &row.NameRedacted); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		state.Identities = append(state.Identities, row)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	configs, err := db.QueryContext(ctx, `SELECT id, payload FROM configuration ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	state.Configs = make(map[string][]byte)
	for configs.Next() {
		var id string
		var payload []byte
		if err := configs.Scan(&id, &payload); err != nil {
			configs.Close()
			t.Fatal(err)
		}
		state.Configs[id] = bytes.Clone(payload)
	}
	if err := errors.Join(configs.Err(), configs.Close()); err != nil {
		t.Fatal(err)
	}
	return state
}

func requireV3StateUnchanged(t *testing.T, before, after v3DatabaseState) {
	t.Helper()
	if before.Version != after.Version || after.Version != 3 {
		t.Fatalf("user_version changed across failed migration: before=%d after=%d", before.Version, after.Version)
	}
	if before.ChangeSeq != after.ChangeSeq {
		t.Fatalf("change_seq changed across failed migration: before=%d after=%d", before.ChangeSeq, after.ChangeSeq)
	}
	if !slices.Equal(before.Identities, after.Identities) {
		t.Fatalf("object_identity changed across failed migration:\nbefore=%+v\nafter=%+v", before.Identities, after.Identities)
	}
	if len(before.Configs) != len(after.Configs) {
		t.Fatalf("configuration row count changed across failed migration: before=%d after=%d", len(before.Configs), len(after.Configs))
	}
	for id, payload := range before.Configs {
		if !bytes.Equal(payload, after.Configs[id]) {
			t.Fatalf("configuration %s payload changed across failed migration (before %d bytes, after %d bytes)", id, len(payload), len(after.Configs[id]))
		}
	}
}

func requireNoV4Residue(t *testing.T, ctx context.Context, dbPath string) {
	t.Helper()
	db, err := sql.Open("sqlite", databaseURL(dbPath, "ro"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, table := range []string{"rule_set", "routing_policy", "dns_policy"} {
		var exists bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name=? AND type='table')`, table).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if exists {
			t.Fatalf("failed migration left a v4 table behind: %s", table)
		}
	}
	// configuration_reference is created by the v3 test fixture itself (it
	// accompanies the simulated v3 `configuration` table), so it may exist;
	// the failed transaction must leave it empty.
	var exists bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='configuration_reference' AND type='table')`).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if exists {
		var count int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM configuration_reference`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("failed migration left %d configuration_reference rows behind", count)
		}
	}
}

// TestV3ToV4MigrationRollsBackAfterPartialWrites forces a failure after the
// migration has already inserted v4 rows: cfg-1 migrates completely, cfg-2
// writes a RuleSet/RoutingPolicy and then trips the configuration_reference
// foreign key with a binding to an unknown node. The whole transaction must
// roll back to the byte-identical v3 state while the pre-migration backup made
// outside the transaction remains valid.
func TestV3ToV4MigrationRollsBackAfterPartialWrites(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "v3-partial-rollback")
	w, err := OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.db.ExecContext(ctx, `INSERT INTO object_identity (id, kind) VALUES ('src-partial', 'source')`); err != nil {
		t.Fatal(err)
	}
	if err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		return applySchema(ctx, tx)
	}); err != nil {
		t.Fatal(err)
	}
	insertV3 := func(id, raw string) {
		sealed, err := w.SealPayload(PayloadIdentity{ObjectID: id, Kind: "configuration", Version: 1}, []byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.db.ExecContext(ctx, `INSERT INTO object_identity (id, kind) VALUES (?, 'configuration')`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := w.db.ExecContext(ctx, `INSERT INTO configuration (id, payload) VALUES (?, ?)`, id, sealed); err != nil {
			t.Fatal(err)
		}
	}
	insertV3("cfg-1-partial-ok", `{
		"id":"cfg-1-partial-ok","name":"Partial OK","revision":"1",
		"scope":[{"kind":"source","id":"src-partial"}],"groups":[],
		"ruleSets":[{"id":"rs-partial","name":"Partial Set","sourceKind":"manual",
			"atoms":[{"kind":"suffix","value":"partial.example"}]}],
		"routing":{"rules":[
			{"id":"r-ok","name":"OK","ruleSetIds":["rs-partial"],"outbound":{"kind":"builtin","id":"DIRECT"}},
			{"id":"r-final","name":"Final","isFinal":true,"outbound":{"kind":"builtin","id":"DIRECT"}}
		]},
		"dns":{"enabled":false,"resolvers":[],"matches":[]},
		"connectionPreferences":[],"targets":[]
	}`)
	// Sorted after cfg-1, so the migration first commits cfg-1's v4 rows and
	// then fails while writing cfg-2's configuration_reference rows.
	insertV3("cfg-2-partial-bad", `{
		"id":"cfg-2-partial-bad","name":"Partial Bad","revision":"1",
		"scope":[],"groups":[],"ruleSets":[],
		"routing":{"rules":[
			{"id":"r-bad","name":"Bad","outbound":{"kind":"node","id":"missing-node"}},
			{"id":"r-final-bad","name":"Final","isFinal":true,"outbound":{"kind":"builtin","id":"DIRECT"}}
		]},
		"dns":{"enabled":false,"resolvers":[],"matches":[]},
		"connectionPreferences":[],"targets":[]
	}`)
	dropV4PolicyTables(t, ctx, w)
	if _, err := w.db.ExecContext(ctx, `PRAGMA user_version = 3`); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dir, "workspace.sqlite")
	if err := errors.Join(checkpoint(ctx, w.db), w.Close()); err != nil {
		t.Fatal(err)
	}
	before := readV3DatabaseState(t, ctx, dbPath)

	if _, err := OpenWorkspace(ctx, dir); err == nil {
		t.Fatal("expected the migration to fail on the dangling node binding")
	} else if !strings.Contains(strings.ToLower(err.Error()), "foreign key") {
		t.Fatalf("expected the partial-write failure to be a foreign key violation, got %v", err)
	}
	after := readV3DatabaseState(t, ctx, dbPath)
	requireV3StateUnchanged(t, before, after)
	requireNoV4Residue(t, ctx, dbPath)

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var backups []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "workspace.v3.bak-") && strings.HasSuffix(entry.Name(), ".sqlite") {
			backups = append(backups, entry.Name())
		}
	}
	if len(backups) != 1 {
		t.Fatalf("expected exactly one v3 backup after the failed migration, got %v", backups)
	}
	backupPath := filepath.Join(dir, backups[0])
	backup := readV3DatabaseState(t, ctx, backupPath)
	if backup.Version != 3 {
		t.Fatalf("backup %s has user_version %d, want 3", backups[0], backup.Version)
	}
	if len(backup.Configs) != len(before.Configs) {
		t.Fatalf("backup %s has %d configurations, want %d", backups[0], len(backup.Configs), len(before.Configs))
	}
	for id, payload := range before.Configs {
		if !bytes.Equal(payload, backup.Configs[id]) {
			t.Fatalf("backup %s lost the v3 payload of %s", backups[0], id)
		}
	}
}
