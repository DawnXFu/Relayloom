package sqlite

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"relayloom/internal/domain/resources"
)

func Test0039ReadDemoGroupsAllowsForwardGroupReferencesAndFiltersInvalid(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "legacy")
	w, err := OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	if _, err := w.db.ExecContext(ctx, `CREATE TABLE proxy_group (id TEXT PRIMARY KEY, payload BLOB NOT NULL) STRICT`); err != nil {
		t.Fatal(err)
	}

	insertGroup := func(id string, group resources.Group) {
		raw, err := json.Marshal(group)
		if err != nil {
			t.Fatal(err)
		}
		sealed, err := w.SealPayload(PayloadIdentity{ObjectID: id, Kind: "proxy-group", Version: 1}, raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.db.ExecContext(ctx, `INSERT INTO object_identity (id,kind) VALUES (?,'group')`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := w.db.ExecContext(ctx, `INSERT INTO proxy_group (id,payload) VALUES (?,?)`, id, sealed); err != nil {
			t.Fatal(err)
		}
	}

	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	// "a-parent" sorts before "b-child" under ORDER BY id.
	insertGroup("a-parent", resources.Group{
		ID: "a-parent", Name: "Parent", Mode: "select",
		Members: []resources.Ref{{Kind: "group", ID: "b-child"}},
	})
	insertGroup("b-child", resources.Group{
		ID: "b-child", Name: "Child", Mode: "select",
		Members: []resources.Ref{direct},
	})
	// "c-broken" has an unknown node; "d-depends-on-broken" depends on "c-broken".
	insertGroup("c-broken", resources.Group{
		ID: "c-broken", Name: "Broken", Mode: "select",
		Members: []resources.Ref{{Kind: "node", ID: "missing-node"}},
	})
	insertGroup("d-depends-on-broken", resources.Group{
		ID: "d-depends-on-broken", Name: "Cascade", Mode: "select",
		Members: []resources.Ref{{Kind: "group", ID: "c-broken"}},
	})

	config := resources.Configuration{Snapshot: &resources.ConfigurationSnapshot{}}
	report := &DemoConversionReport{LegacyRows: map[string]int{"proxy_group": 4}}
	if err := readDemoGroups(ctx, w, &config, map[string][]string{}, report); err != nil {
		t.Fatal(err)
	}
	if len(config.Groups) != 2 || config.Groups[0].ID != "a-parent" || config.Groups[1].ID != "b-child" {
		t.Fatalf("unexpected converted groups: %+v", config.Groups)
	}
	if len(report.Resources) != 4 ||
		report.Resources[0].Disposition != "editable draft" ||
		report.Resources[1].Disposition != "editable draft" ||
		report.Resources[2].NewID != "" ||
		report.Resources[3].NewID != "" {
		t.Fatalf("unexpected group dispositions: %+v", report.Resources)
	}
}

func Test0039DemoInventoryRecordsPolicyDispositionsAndNames(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "legacy")
	w, err := OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	if _, err := w.db.ExecContext(ctx, `
		DROP TABLE IF EXISTS routing_policy;
		DROP TABLE IF EXISTS dns_policy;
		CREATE TABLE routing_policy (id TEXT PRIMARY KEY, payload BLOB NOT NULL) STRICT;
		CREATE TABLE dns_policy (id TEXT PRIMARY KEY, payload BLOB NOT NULL) STRICT;
	`); err != nil {
		t.Fatal(err)
	}

	sealInsert := func(table, aad, id string, body []byte) {
		sealed, err := w.SealPayload(PayloadIdentity{ObjectID: id, Kind: aad, Version: 1}, body)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.db.ExecContext(ctx, `INSERT INTO object_identity (id,kind) VALUES (?,?)`, id, aad); err != nil {
			t.Fatal(err)
		}
		if _, err := w.db.ExecContext(ctx, `INSERT INTO `+table+` (id,payload) VALUES (?,?)`, id, sealed); err != nil {
			t.Fatal(err)
		}
	}
	sealInsert("routing_policy", "routing-policy", "rp-1", []byte(`{"name":"Legacy Route"}`))
	sealInsert("dns_policy", "dns-policy", "dp-1", []byte(`{"name":"Legacy DNS"}`))

	report := &DemoConversionReport{
		LegacyRows: map[string]int{
			"routing_policy":         1,
			"routing_rule_reference": 2,
			"dns_policy":             1,
			"dns_rule_reference":     3,
		},
	}
	if err := readDemoPolicyDispositions(ctx, w, report); err != nil {
		t.Fatal(err)
	}
	if err := linkDemoInventory(ctx, w, report); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"dns_policy", "routing_rule_reference", "dns_rule_reference"} {
		if got := report.TableDisposition[table]; got == "" || got == "original backup" {
			t.Fatalf("missing explicit table disposition for %s: %q", table, got)
		}
	}
	if !strings.Contains(report.Resources[0].Disposition, "Legacy Route") || !strings.Contains(report.Resources[1].Disposition, "Legacy DNS") {
		t.Fatalf("policy names missing from dispositions: %+v", report.Resources)
	}
}
