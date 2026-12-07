package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/google/uuid"

	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

type DemoResourceDisposition struct {
	Kind        string `json:"kind"`
	OldID       string `json:"oldId"`
	NewID       string `json:"newId,omitempty"`
	Disposition string `json:"disposition"`
}

type DemoConversionReport struct {
	SourceSchema      int                       `json:"sourceSchema"`
	CandidateSchema   int                       `json:"candidateSchema"`
	ConfigurationID   string                    `json:"configurationId"`
	CandidateSHA256   string                    `json:"candidateSHA256"`
	LegacyRows        map[string]int            `json:"legacyRows"`
	TableDisposition  map[string]string         `json:"tableDisposition"`
	Resources         []DemoResourceDisposition `json:"resources"`
	LegacyNodes       int                       `json:"legacyNodes"`
	ConvertedNodes    int                       `json:"convertedNodes"`
	SettingsVerified  bool                      `json:"settingsVerified"`
	IntegrityVerified bool                      `json:"integrityVerified"`
}

// ConvertDemoBackup creates and reopens a separate workspace. The input is the
// offline Relayloom v1 demo backup. It is never opened by SQLite directly.
func ConvertDemoBackup(ctx context.Context, backupDir, candidateDir string) (DemoConversionReport, error) {
	report := DemoConversionReport{SourceSchema: 1, CandidateSchema: schemaVersion}
	if schemaVersion != 4 {
		return report, errors.New("demo conversion requires the 0040 schema")
	}
	if _, err := os.Lstat(candidateDir); !errors.Is(err, os.ErrNotExist) {
		return report, errors.New("candidate path must be absent")
	}
	permissions, err := currentWorkspacePermissions()
	if err != nil {
		return report, err
	}
	if err := permissions.check(backupDir, true); err != nil {
		return report, err
	}
	if err := permissions.checkDatabasePaths(filepath.Join(backupDir, "workspace.sqlite")); err != nil {
		return report, err
	}
	scratch := filepath.Join(filepath.Dir(candidateDir), "demo-read-"+uuid.NewString())
	if err := permissions.createDirectory(scratch); err != nil {
		return report, err
	}
	input := filepath.Join(scratch, "workspace.sqlite")
	defer func() {
		removeStagingDatabase(input)
		_ = os.Remove(scratch)
	}()
	for _, suffix := range []string{"", "-wal", "-journal"} {
		err := copyDemoFile(filepath.Join(backupDir, "workspace.sqlite")+suffix, input+suffix)
		if err != nil && (suffix == "" || !errors.Is(err, os.ErrNotExist)) {
			return report, err
		}
	}
	old, err := openLegacyDemo(ctx, input)
	if err != nil {
		return report, err
	}
	defer old.db.Close()
	config, ruleSets, settings, err := readLegacyDemo(ctx, old, &report)
	if err != nil {
		return report, err
	}
	if code := resources.ValidateConfiguration(config.Snapshot.Catalog(), config, resources.ConfigurationOptions{}).Code(); code != "" {
		return report, fmt.Errorf("draft validation: %s", code)
	}
	if err := writeDemoCandidate(ctx, candidateDir, config, ruleSets, settings); err != nil {
		return report, err
	}
	reopened, err := OpenWorkspace(ctx, candidateDir)
	if err != nil {
		return report, err
	}
	err = verifyDemoCandidate(ctx, reopened, config, ruleSets, settings)
	if err := errors.Join(err, reopened.Close()); err != nil {
		return report, err
	}
	report.ConfigurationID = config.ID
	path := filepath.Join(candidateDir, "workspace.sqlite")
	if err := requireNoSidecars(path); err != nil {
		return report, err
	}
	report.CandidateSHA256, err = demoFileHash(path)
	if err != nil {
		return report, err
	}
	report.SettingsVerified = true
	report.IntegrityVerified = true
	return report, nil
}

func copyDemoFile(from, to string) error {
	reader, err := os.Open(from)
	if err != nil {
		return err
	}
	defer reader.Close()
	writer, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(writer, reader)
	return errors.Join(err, writer.Sync(), writer.Close())
}

func openLegacyDemo(ctx context.Context, path string) (*Workspace, error) {
	db, err := sql.Open("sqlite", databaseURL(path, "ro"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	ok := false
	defer func() {
		if !ok {
			_ = db.Close()
		}
	}()
	var id, version int
	if err := db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); err != nil {
		return nil, err
	}
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return nil, err
	}
	if id != applicationID || version != 1 {
		return nil, errors.New("expected the Relayloom v1 demo backup")
	}
	if err := verifyDemoDatabase(ctx, db); err != nil {
		return nil, err
	}
	workspaceID, aead, err := readWorkspaceKey(ctx, db)
	if err != nil {
		return nil, err
	}
	ok = true
	return &Workspace{db: db, id: workspaceID, aead: aead}, nil
}

func verifyDemoDatabase(ctx context.Context, db *sql.DB) error {
	var integrity string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil {
		return err
	}
	if integrity != "ok" {
		return errors.New("demo database integrity check failed")
	}
	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		return errors.New("demo database contains invalid foreign keys")
	}
	return rows.Err()
}

func writeDemoCandidate(ctx context.Context, path string, draft resources.Configuration, ruleSets []resources.RuleSet, settings Settings) (err error) {
	workspace, err := OpenWorkspace(ctx, path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, workspace.Close()) }()
	current, err := workspace.Settings(ctx)
	if err != nil {
		return err
	}
	settings.Revision = current.Revision
	if _, err := workspace.UpdateSettings(ctx, settings); err != nil {
		return err
	}
	key, err := workspace.SourceRequestKey(ctx)
	if err != nil {
		return err
	}
	defer clear(key)
	for _, origin := range draft.Snapshot.Sources {
		for i := range origin.Nodes {
			node := &origin.Nodes[i]
			node.Fingerprint, err = source.ConnectionFingerprint(key, node.Connection)
			if err != nil {
				return err
			}
		}
	}
	for _, set := range ruleSets {
		if _, err := workspace.SaveRuleSet(ctx, set, nil); err != nil {
			return err
		}
	}
	_, err = workspace.SaveConfiguration(ctx, draft, nil)
	return err
}

func verifyDemoCandidate(ctx context.Context, workspace *Workspace, expected resources.Configuration, expectedRuleSets []resources.RuleSet, old Settings) error {
	if err := verifyDemoDatabase(ctx, workspace.db); err != nil {
		return err
	}
	settings, err := workspace.Settings(ctx)
	if err != nil {
		return err
	}
	settings.Runtime, err = workspace.RuntimeSettings(ctx)
	if err != nil {
		return err
	}
	old.Revision = settings.Revision
	if !reflect.DeepEqual(settings, old) {
		return errors.New("candidate settings failed readback")
	}
	configs, err := workspace.Configurations(ctx)
	if err != nil {
		return err
	}
	if len(configs) != 1 || configs[0].ID != expected.ID || configs[0].Revision == "" ||
		configs[0].Snapshot == nil || len(configs[0].Targets) != 0 {
		return errors.New("candidate draft invalid after reopen")
	}
	got := configs[0]
	if code := resources.ValidateConfiguration(got.Snapshot.Catalog(), got, resources.ConfigurationOptions{}).Code(); code != "" {
		return fmt.Errorf("candidate relationships failed readback: %s", code)
	}
	gotRuleSets, err := workspace.RuleSets(ctx)
	if err != nil {
		return err
	}
	for i := range gotRuleSets {
		gotRuleSets[i].Revision = ""
	}
	if !slices.Equal(got.Scope, expected.Scope) ||
		!reflect.DeepEqual(got.Groups, expected.Groups) ||
		!reflect.DeepEqual(gotRuleSets, expectedRuleSets) ||
		!reflect.DeepEqual(got.Snapshot, expected.Snapshot) {
		return errors.New("candidate draft differs from the conversion plan")
	}
	return nil
}

type demoSavedInput struct {
	Input   source.Input
	Profile *struct {
		URL           string
		UserAgent     string
		Accept        string
		Authorization string
	}
}

func readLegacyDemo(ctx context.Context, old *Workspace, report *DemoConversionReport) (resources.Configuration, []resources.RuleSet, Settings, error) {
	config := resources.Configuration{
		ID: uuid.NewString(), Name: "Demo 工作区（转换草稿）", Snapshot: &resources.ConfigurationSnapshot{},
	}
	settings, err := old.Settings(ctx)
	if err != nil {
		return config, nil, settings, err
	}
	settings.Runtime, err = old.RuntimeSettings(ctx)
	if err != nil {
		return config, nil, settings, err
	}
	report.LegacyRows, err = demoTableCounts(ctx, old.db)
	if err != nil {
		return config, nil, settings, err
	}
	for _, table := range []string{"configuration", "configuration_reference", "target_generation", "generation_schedule", "target_subscription"} {
		if report.LegacyRows[table] != 0 {
			return config, nil, settings, errors.New("demo conversion only supports the workspace without saved configurations or targets")
		}
	}
	var live int
	if err := old.db.QueryRowContext(ctx, `SELECT count(*) FROM object_identity WHERE kind IN ('configuration','target') AND tombstone=0`).Scan(&live); err != nil {
		return config, nil, settings, err
	}
	if live != 0 {
		return config, nil, settings, errors.New("unexpected active configuration or target identity")
	}
	mapping, err := readDemoSources(ctx, old, &config, report)
	if err != nil {
		return config, nil, settings, err
	}
	if err := readDemoGroups(ctx, old, &config, mapping, report); err != nil {
		return config, nil, settings, err
	}
	config.Snapshot.SyncMemberEdges(config.Groups, "", uuid.NewString)
	ruleSets, err := readDemoRules(ctx, old, report)
	if err != nil {
		return config, nil, settings, err
	}
	if err := readDemoPolicyDispositions(ctx, old, report); err != nil {
		return config, nil, settings, err
	}
	return config, ruleSets, settings, linkDemoInventory(ctx, old, report)
}

func readDemoPolicyDispositions(ctx context.Context, old *Workspace, report *DemoConversionReport) error {
	for _, kind := range []struct{ table, aad string }{{"routing_policy", "routing-policy"}, {"dns_policy", "dns-policy"}} {
		if err := readLegacyPayloads(ctx, old, kind.table, kind.aad, report.LegacyRows[kind.table], func(id string, data []byte) error {
			var meta struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(data, &meta); err != nil {
				return err
			}
			disposition := "original backup; configuration exit bindings require a decision"
			if name := strings.TrimSpace(meta.Name); name != "" {
				disposition = fmt.Sprintf("original backup (%s); configuration exit bindings require a decision", name)
			}
			report.Resources = append(report.Resources, DemoResourceDisposition{Kind: kind.table, OldID: id, Disposition: disposition})
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

func linkDemoInventory(ctx context.Context, old *Workspace, report *DemoConversionReport) error {
	report.TableDisposition = make(map[string]string, len(report.LegacyRows))
	for table, count := range report.LegacyRows {
		disposition := "original backup"
		if count == 0 {
			disposition = "empty"
		}
		report.TableDisposition[table] = disposition
	}
	for table, disposition := range map[string]string{
		"delivery_settings":      "copied and verified in candidate",
		"runtime_settings":       "decrypted, copied and verified in candidate",
		"workspace_settings":     "copied and verified in candidate",
		"proxy_source":           "per-source mapping below",
		"source_entry":           "per-entry mapping below",
		"source_graph":           "active node and definition mappings below; historical graph in original backup",
		"proxy_group":            "per-group mapping below",
		"proxy_group_member":     "group order and active references kept where group was converted",
		"rule_resource":          "per-resource mapping below",
		"routing_policy":         "per-policy record below; exit bindings require a decision",
		"routing_rule_reference": "original backup; routing policy exit bindings require a decision",
		"dns_policy":             "per-policy record below; exit bindings require a decision",
		"dns_rule_reference":     "original backup; DNS policy exit bindings require a decision",
		"object_identity":        "mapped resources and unrepresented identities below",
		"workspace_meta":         "original key verified; candidate uses a separately sealed workspace key",
	} {
		if report.LegacyRows[table] != 0 {
			report.TableDisposition[table] = disposition
		}
	}
	mapped := make(map[string]bool, len(report.Resources))
	for _, item := range report.Resources {
		mapped[item.OldID] = true
	}
	rows, err := old.db.QueryContext(ctx, "SELECT id,kind,tombstone FROM object_identity ORDER BY kind,id")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, kind string
		var removed bool
		if err := rows.Scan(&id, &kind, &removed); err != nil {
			return err
		}
		if !mapped[id] {
			disposition := "original backup"
			if removed {
				disposition = "original backup; tombstone"
			}
			report.Resources = append(report.Resources, DemoResourceDisposition{Kind: kind, OldID: id, Disposition: disposition})
		}
	}
	return rows.Err()
}

func demoTableCounts(ctx context.Context, db *sql.DB) (map[string]int, error) {
	tables := []string{
		"workspace_meta", "object_identity", "source_entry", "source_graph", "proxy_source",
		"manual_source", "proxy_group", "proxy_group_member", "rule_resource", "rule_member",
		"routing_policy", "routing_rule_reference", "dns_policy", "dns_rule_reference",
		"tombstone_label", "workspace_settings", "runtime_settings", "delivery_settings",
		"detection_task", "detection_result", "configuration", "configuration_reference",
		"target_generation", "generation_schedule", "target_subscription",
	}
	counts := make(map[string]int)
	for _, table := range tables {
		var exists bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name=?)`, table).Scan(&exists); err != nil {
			return nil, err
		}
		if exists {
			var count int
			if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil {
				return nil, err
			}
			counts[table] = count
		}
	}
	var tableCount int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%'`).Scan(&tableCount); err != nil {
		return nil, err
	}
	if tableCount != len(counts) {
		return nil, errors.New("unexpected demo tables must be inventoried before conversion")
	}
	return counts, nil
}

func readDemoSources(ctx context.Context, old *Workspace, config *resources.Configuration, report *DemoConversionReport) (map[string][]string, error) {
	numSources := report.LegacyRows["proxy_source"]
	if numSources == 0 || numSources > 1000 || report.LegacyRows["source_entry"] != numSources || report.LegacyRows["source_graph"] != numSources {
		return nil, errors.New("unexpected v1 demo source topology")
	}
	sources, err := old.ImportedSources(ctx, "", numSources)
	if err != nil {
		return nil, err
	}
	if len(sources) != numSources {
		return nil, errors.New("demo source enumeration count mismatch")
	}
	mapping := make(map[string][]string)
	for _, imported := range sources {
		if imported.EntryID == "" {
			return nil, errors.New("demo source missing its old entry")
		}
		owner, rowMap, oldNodes, err := readDemoSource(ctx, old, imported, report)
		if err != nil {
			return nil, err
		}
		for id, newIDs := range rowMap {
			mapping[id] = newIDs
		}
		config.Scope = append(config.Scope, resources.Ref{Kind: "source", ID: string(owner.ID)})
		config.Snapshot.Sources = append(config.Snapshot.Sources, owner)
		report.LegacyNodes += oldNodes
		report.ConvertedNodes += len(owner.Nodes)
	}
	return mapping, nil
}

func readDemoSource(ctx context.Context, old *Workspace, imported ImportedSource, report *DemoConversionReport) (resources.OwnedSource, map[string][]string, int, error) {
	owner := resources.OwnedSource{ID: resources.SourceID(imported.ID), Name: imported.Name}
	encoded, err := old.ReadSourceInput(ctx, imported.EntryID)
	if err != nil {
		return owner, nil, 0, err
	}
	var saved demoSavedInput
	err = json.Unmarshal(encoded, &saved)
	clear(encoded)
	if err != nil {
		return owner, nil, 0, err
	}
	owner.Raw = saved.Input.Raw
	if profile := saved.Profile; profile != nil {
		owner.URL, owner.UserAgent, owner.Accept, owner.Authorization = profile.URL, profile.UserAgent, profile.Accept, profile.Authorization
	}
	graph, err := old.ReadSourceGraph(ctx, imported.ID)
	if err != nil {
		return owner, nil, 0, err
	}
	var state source.Reconciliation
	err = json.Unmarshal(graph, &state)
	clear(graph)
	if err != nil {
		return owner, nil, 0, err
	}
	connections := make(map[int]source.Record)
	for _, record := range saved.Input.Records {
		if record.State == source.Complete && record.Connection != nil {
			connections[record.Index] = record
		}
	}
	names := make(map[string]string)
	presentNodes := 0
	for _, node := range state.State.Nodes {
		if node.Present {
			presentNodes++
			names[node.ID] = ""
			if len(node.Names) != 0 {
				names[node.ID] = node.Names[0]
			}
		}
	}
	mapping := make(map[string][]string)
	byDefinition := make(map[string]source.Record)
	for _, link := range state.Links {
		if record, ok := connections[link.Index]; ok && link.EntryID == imported.EntryID {
			if _, recorded := byDefinition[link.DefinitionID]; !recorded {
				byDefinition[link.DefinitionID] = record
			}
		}
	}
	report.Resources = append(report.Resources,
		DemoResourceDisposition{Kind: "source", OldID: imported.ID, NewID: string(owner.ID), Disposition: "editable draft"},
		DemoResourceDisposition{Kind: "source_entry", OldID: imported.EntryID, NewID: string(owner.ID), Disposition: "snapshot and request profile in editable draft; diagnostics in original backup"},
	)
	for _, entry := range state.State.Definitions {
		if !entry.Present {
			continue
		}
		record, known := byDefinition[entry.ID]
		fallback, live := names[entry.NodeID]
		if !known || !live {
			return owner, nil, 0, errors.New("active demo connection has no matching payload")
		}
		id := entry.NodeID
		if len(mapping[entry.NodeID]) > 0 {
			id = uuid.NewString()
		}
		mapping[entry.NodeID] = append(mapping[entry.NodeID], id)
		name := record.Name
		if name == "" {
			name = fallback
		}
		if name == "" {
			name = "Imported node"
		}
		owner.Nodes = append(owner.Nodes, resources.OwnedNode{
			ID: resources.NodeID(id), DefinitionID: entry.ID, Name: name,
			Connection: *record.Connection, Managed: owner.URL != "",
		})
		report.Resources = append(report.Resources,
			DemoResourceDisposition{Kind: "node", OldID: entry.NodeID, NewID: id, Disposition: "editable draft"},
			DemoResourceDisposition{Kind: "connection_definition", OldID: entry.ID, NewID: entry.ID, Disposition: "editable draft"},
		)
	}
	if len(mapping) != presentNodes {
		return owner, nil, 0, errors.New("active demo node has no matching connection")
	}
	return owner, mapping, presentNodes, nil
}

func readDemoGroups(ctx context.Context, old *Workspace, config *resources.Configuration, mapping map[string][]string, report *DemoConversionReport) error {
	catalog := config.Snapshot.Catalog()
	mapReference := func(ref resources.Ref) (resources.Ref, bool) {
		switch ref.Kind {
		case "node":
			ids := mapping[ref.ID]
			if len(ids) != 1 {
				return ref, false
			}
			ref.ID = ids[0]
		case "source":
			return ref, catalog.Identities[ref.ID].Kind == "source"
		case "builtin", "group":
		default:
			return ref, false
		}
		return ref, true
	}
	type candidateGroup struct {
		oldID string
		group resources.Group
		valid bool
	}
	var candidates []candidateGroup
	candidateIDs := make(map[string]bool)
	if err := readLegacyPayloads(ctx, old, "proxy_group", "proxy-group", report.LegacyRows["proxy_group"], func(id string, data []byte) error {
		var group resources.Group
		if err := json.Unmarshal(data, &group); err != nil {
			return err
		}
		mappedOK := true
		for i, ref := range group.Members {
			mapped, ok := mapReference(ref)
			if !ok {
				mappedOK = false
				break
			}
			group.Members[i] = mapped
		}
		if mappedOK && group.Selected != nil {
			mapped, ok := mapReference(*group.Selected)
			if !ok {
				mappedOK = false
			} else {
				group.Selected = &mapped
			}
		}
		candidates = append(candidates, candidateGroup{oldID: id, group: group, valid: mappedOK})
		if mappedOK && group.ID != "" {
			candidateIDs[group.ID] = true
		}
		return nil
	}); err != nil {
		return err
	}
	for i := range candidates {
		if !candidates[i].valid {
			continue
		}
		group := candidates[i].group
		check := []resources.Group{group}
		stubbed := map[string]bool{group.ID: true}
		for _, member := range group.Members {
			if member.Kind == "group" && candidateIDs[member.ID] && !stubbed[member.ID] {
				stubbed[member.ID] = true
				check = append(check, resources.Group{ID: member.ID, Name: "stub", Mode: "select"})
			}
		}
		if !resources.ValidateEmbeddedGroups(catalog, check, resources.GroupOptions{}).OK() {
			candidates[i].valid = false
		}
	}
	for {
		var groups []resources.Group
		for _, c := range candidates {
			if c.valid {
				groups = append(groups, c.group)
			}
		}
		result := resources.ValidateEmbeddedGroups(catalog, groups, resources.GroupOptions{})
		if result.OK() {
			config.Groups = groups
			break
		}
		issue, _ := result.First()
		ref := resources.Ref{Kind: issue.Params["kind"], ID: issue.Params["id"]}
		dropped := false
		if issue.Code == "INVALID_REFERENCE" {
			for i := range candidates {
				if candidates[i].valid && (slices.Contains(candidates[i].group.Members, ref) ||
					(candidates[i].group.Selected != nil && *candidates[i].group.Selected == ref)) {
					candidates[i].valid = false
					dropped = true
				}
			}
		}
		if !dropped {
			for i := range candidates {
				if candidates[i].valid && candidates[i].group.ID == ref.ID {
					candidates[i].valid = false
					dropped = true
				}
			}
		}
		if !dropped {
			break
		}
	}
	for _, c := range candidates {
		item := DemoResourceDisposition{Kind: "proxy_group", OldID: c.oldID, Disposition: "original backup; incomplete or ambiguous members"}
		if c.valid {
			item.NewID, item.Disposition = c.group.ID, "editable draft"
		}
		report.Resources = append(report.Resources, item)
	}
	return nil
}

func readDemoRules(ctx context.Context, old *Workspace, report *DemoConversionReport) ([]resources.RuleSet, error) {
	var sets []resources.RuleSet
	err := readLegacyPayloads(ctx, old, "rule_resource", "rule_set", report.LegacyRows["rule_resource"], func(id string, data []byte) error {
		var set resources.RuleSet
		if err := json.Unmarshal(data, &set); err != nil {
			return err
		}
		var kind string
		var tombstone bool
		if err := old.db.QueryRowContext(ctx, `SELECT kind,tombstone FROM object_identity WHERE id=?`, id).Scan(&kind, &tombstone); err != nil {
			return err
		}
		item := DemoResourceDisposition{Kind: kind, OldID: id, Disposition: "original backup; legacy composite, unsupported definition or tombstone"}
		if !tombstone && kind == "rule_set" && set.ID == id && resources.ValidateRuleSet(set).OK() {
			sets = append(sets, set)
			item.NewID, item.Disposition = id, "editable draft"
		}
		report.Resources = append(report.Resources, item)
		return nil
	})
	return sets, err
}

func readLegacyPayloads(ctx context.Context, old *Workspace, table, kind string, count int, read func(string, []byte) error) error {
	if count == 0 {
		return nil
	}
	rows, err := old.db.QueryContext(ctx, "SELECT id,payload FROM "+table+" ORDER BY id")
	if err != nil {
		return err
	}
	type sealedRecord struct {
		id      string
		payload []byte
	}
	var records []sealedRecord
	for rows.Next() {
		var record sealedRecord
		if err := rows.Scan(&record.id, &record.payload); err != nil {
			rows.Close()
			return err
		}
		records = append(records, record)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, row := range records {
		aad := kind
		if table == "rule_resource" {
			if err := old.db.QueryRowContext(ctx, `SELECT kind FROM object_identity WHERE id=?`, row.id).Scan(&aad); err != nil {
				return err
			}
		}
		key := PayloadIdentity{ObjectID: row.id, Kind: aad, Version: 1}
		plain, err := old.OpenPayload(key, row.payload)
		if err == nil {
			err = read(row.id, plain)
		}
		clear(plain)
		if err != nil {
			return fmt.Errorf("%s payload: %w", table, err)
		}
	}
	return nil
}
