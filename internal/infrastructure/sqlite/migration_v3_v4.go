package sqlite

import (
	"context"
	"crypto/cipher"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"relayloom/internal/domain/resources"
)

type v3RoutingRule struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	RuleSetIDs []string      `json:"ruleSetIds"`
	Outbound   resources.Ref `json:"outbound"`
	Final      bool          `json:"isFinal"`
}

type v3EmbeddedRouting struct {
	Rules []v3RoutingRule `json:"rules"`
}

type v3DNSResolver struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Protocol    string        `json:"protocol"`
	Address     string        `json:"address"`
	BootstrapID string        `json:"bootstrapId,omitempty"`
	Outbound    resources.Ref `json:"outbound"`
}

type v3EmbeddedDNS struct {
	Enabled           bool                 `json:"enabled"`
	Resolvers         []v3DNSResolver      `json:"resolvers"`
	Matches           []resources.DNSMatch `json:"matches"`
	DefaultResolverID string               `json:"defaultResolverId"`
}

type v3LocalPolicy struct {
	RoutingMode         string            `json:"routingMode"`
	SubscriptionRouting v3EmbeddedRouting `json:"subscriptionRouting"`
	LocalRouting        v3EmbeddedRouting `json:"localRouting"`
	DNSMode             string            `json:"dnsMode"`
	SubscriptionDNS     v3EmbeddedDNS     `json:"subscriptionDns"`
	LocalDNS            v3EmbeddedDNS     `json:"localDns"`
}

// v3Snapshot mirrors resources.ConfigurationSnapshot at schema v3 exactly. The
// v3 struct had no JSON tags, so its persisted keys are the Go field names; the
// decoder matches those case-insensitively.
type v3Snapshot struct {
	Origin   *resources.InputOrigin
	Sources  []resources.OwnedSource
	Edges    []resources.MemberEdge
	Policy   *v3LocalPolicy
	Bindings []resources.UpstreamBinding
}

type v3Configuration struct {
	ID                    string                           `json:"id"`
	Name                  string                           `json:"name"`
	Revision              string                           `json:"revision"`
	Scope                 []resources.Ref                  `json:"scope"`
	Groups                []resources.Group                `json:"groups"`
	RuleSets              []resources.RuleSet              `json:"ruleSets"`
	Routing               v3EmbeddedRouting                `json:"routing"`
	DNS                   v3EmbeddedDNS                    `json:"dns"`
	ConnectionPreferences []resources.ConnectionPreference `json:"connectionPreferences"`
	Targets               []resources.Target               `json:"targets"`
}

type v3SealedConfiguration struct {
	v3Configuration
	Private *v3Snapshot `json:"private,omitempty"`
}

func migrateV3ToV4(ctx context.Context, path, id string, aead cipher.AEAD, permissions workspacePermissions) (err error) {
	db, err := sql.Open("sqlite", databaseURL(path, "rw"))
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	defer func() {
		err = errors.Join(err, db.Close())
	}()

	var journalMode string
	if err := db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		return err
	}
	if journalMode == "wal" {
		if err := checkpoint(ctx, db); err != nil {
			return err
		}
	}

	backupPath := filepath.Join(filepath.Dir(path), fmt.Sprintf("workspace.v3.bak-%s.sqlite", time.Now().UTC().Format("20060102T150405.000000000Z")))
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, backupPath); err != nil {
		_ = os.Remove(backupPath)
		return fmt.Errorf("create v3 backup: %w", err)
	}
	if err := permissions.check(backupPath, false); err != nil {
		_ = os.Remove(backupPath)
		return fmt.Errorf("secure v3 backup: %w", err)
	}

	helper := &Workspace{id: id, aead: aead}
	now := time.Now().UTC().Format(time.RFC3339)

	return inTransaction(ctx, db, func(tx *sql.Tx) error {
		var hasConfigTable bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='configuration' AND type='table')`).Scan(&hasConfigTable); err != nil {
			return err
		}
		if err := applySchema(ctx, tx); err != nil {
			return err
		}

		var seq int64
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 RETURNING change_seq`).Scan(&seq); err != nil {
			return err
		}
		revStr := strconv.FormatInt(seq, 10)

		usedIDs, err := readExistingIdentityIDs(ctx, tx)
		if err != nil {
			return err
		}

		if hasConfigTable {
			rows, err := readRawConfigurationRows(ctx, tx)
			if err != nil {
				return err
			}
			for _, row := range rows {
				if err := migrateV3ConfigurationRow(ctx, tx, helper, row.id, row.sealed, seq, revStr, now, usedIDs); err != nil {
					return err
				}
			}
		}

		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
			return err
		}
		if err := verifyForeignKeys(ctx, tx); err != nil {
			return err
		}
		return verifyDecryptedPayloads(ctx, tx, helper)
	})
}

type rawSealedRow struct {
	id     string
	sealed []byte
}

func readExistingIdentityIDs(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM object_identity`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	used := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		used[id] = true
	}
	return used, rows.Err()
}

func readRawConfigurationRows(ctx context.Context, tx *sql.Tx) ([]rawSealedRow, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, payload FROM configuration ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []rawSealedRow
	for rows.Next() {
		var row rawSealedRow
		if err := rows.Scan(&row.id, &row.sealed); err != nil {
			return nil, err
		}
		items = append(items, row)
	}
	return items, rows.Err()
}

func allocateUnusedID(used map[string]bool) string {
	for {
		id := uuid.NewString()
		if !used[id] {
			used[id] = true
			return id
		}
	}
}

func migrateV3ConfigurationRow(ctx context.Context, tx *sql.Tx, w *Workspace, cfgID string, sealed []byte, seq int64, revStr, now string, usedIDs map[string]bool) error {
	plain, err := w.OpenPayload(PayloadIdentity{ObjectID: cfgID, Kind: "configuration", Version: 1}, sealed)
	if err != nil {
		return fmt.Errorf("unseal v3 configuration %s: %w", cfgID, err)
	}
	defer clear(plain)

	var v3 v3SealedConfiguration
	if err := json.Unmarshal(plain, &v3); err != nil {
		return fmt.Errorf("decode v3 configuration %s: %w", cfgID, err)
	}

	v4 := v4SealedConfiguration{
		Configuration: resources.Configuration{
			ID:                    v3.ID,
			Name:                  v3.Name,
			Revision:              revStr,
			Scope:                 v3.Scope,
			Groups:                v3.Groups,
			ConnectionPreferences: v3.ConnectionPreferences,
			Targets:               v3.Targets,
		},
		CategoryBindings:         make(map[string]resources.Ref),
		ResolverOutboundBindings: make(map[string]resources.Ref),
	}
	if v4.ID == "" {
		v4.ID = cfgID
	}
	if v3.Private != nil {
		v4.Snapshot = &resources.ConfigurationSnapshot{
			Origin:   v3.Private.Origin,
			Sources:  v3.Private.Sources,
			Edges:    v3.Private.Edges,
			Bindings: slices.Clone(v3.Private.Bindings),
		}
		v4.Private = v4.Snapshot
	}

	// Extract RuleSets with cross-config ID collision detection & remap.
	ruleSetRemap := make(map[string]string)
	for _, set := range v3.RuleSets {
		oldID := set.ID
		if set.ID == "" || usedIDs[set.ID] {
			newID := allocateUnusedID(usedIDs)
			if oldID != "" {
				ruleSetRemap[oldID] = newID
			}
			set.ID = newID
		} else {
			usedIDs[set.ID] = true
		}
		if _, err := w.saveRuleSetTx(ctx, tx, set, nil, seq); err != nil {
			return err
		}
	}
	if len(ruleSetRemap) > 0 {
		remapV3RoutingRules(v3.Routing.Rules, ruleSetRemap)
		remapV3DNSMatches(v3.DNS.Matches, ruleSetRemap)
		if v3.Private != nil && v3.Private.Policy != nil {
			remapV3RoutingRules(v3.Private.Policy.LocalRouting.Rules, ruleSetRemap)
			remapV3RoutingRules(v3.Private.Policy.SubscriptionRouting.Rules, ruleSetRemap)
			remapV3DNSMatches(v3.Private.Policy.LocalDNS.Matches, ruleSetRemap)
			remapV3DNSMatches(v3.Private.Policy.SubscriptionDNS.Matches, ruleSetRemap)
		}
		if v4.Snapshot != nil {
			for i := range v4.Snapshot.Bindings {
				if v4.Snapshot.Bindings[i].Kind == "rule_set" {
					if mapped, ok := ruleSetRemap[v4.Snapshot.Bindings[i].LocalID]; ok {
						v4.Snapshot.Bindings[i].LocalID = mapped
					}
				}
			}
		}
	}

	// Extract RoutingPolicy & CategoryBindings.
	if err := migrateV3RoutingPolicy(ctx, tx, w, &v4, v3, seq, now, usedIDs); err != nil {
		return err
	}
	// Extract DnsPolicy & ResolverOutboundBindings.
	if err := migrateV3DnsPolicy(ctx, tx, w, &v4, v3, seq, now, usedIDs); err != nil {
		return err
	}

	resealed, err := w.sealRoutingValue(cfgID, "configuration", v4)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE configuration SET payload=? WHERE id=?`, resealed, cfgID); err != nil {
		return err
	}
	return w.saveConfigurationReferences(ctx, tx, v4.Configuration)
}

func remapV3RoutingRules(rules []v3RoutingRule, remap map[string]string) {
	for i := range rules {
		for j, id := range rules[i].RuleSetIDs {
			if mapped, ok := remap[id]; ok {
				rules[i].RuleSetIDs[j] = mapped
			}
		}
	}
}

func remapV3DNSMatches(matches []resources.DNSMatch, remap map[string]string) {
	for i := range matches {
		for j, id := range matches[i].RuleSetIDs {
			if mapped, ok := remap[id]; ok {
				matches[i].RuleSetIDs[j] = mapped
			}
		}
	}
}

func convertV3Rules(rules []v3RoutingRule, bindings map[string]resources.Ref) []resources.RoutingRule {
	if len(rules) == 0 {
		return nil
	}
	out := make([]resources.RoutingRule, 0, len(rules))
	for _, r := range rules {
		if r.Outbound.Kind != "" && r.Outbound.ID != "" {
			bindings[r.ID] = r.Outbound
		}
		out = append(out, resources.RoutingRule{
			ID:           r.ID,
			Name:         r.Name,
			RuleSetIDs:   slices.Clone(r.RuleSetIDs),
			OutboundHint: resources.OutboundHintForRef(r.Outbound),
			Final:        r.Final,
		})
	}
	return out
}

func normalizeV3RoutingMode(mode string) string {
	switch mode {
	case resources.RoutingOverlay:
		return resources.RoutingOverlay
	case resources.RoutingReplace, "custom":
		return resources.RoutingReplace
	default:
		return resources.PolicyFollow
	}
}

func normalizeV3DNSMode(mode string) string {
	switch mode {
	case resources.DNSLocal, "custom":
		return resources.DNSLocal
	default:
		return resources.PolicyFollow
	}
}

func migrateV3RoutingPolicy(ctx context.Context, tx *sql.Tx, w *Workspace, v4 *v4SealedConfiguration, v3 v3SealedConfiguration, seq int64, now string, usedIDs map[string]bool) error {
	var policy resources.RoutingPolicy
	if v3.Private == nil {
		if len(v3.Routing.Rules) == 0 {
			return nil
		}
		policy = resources.RoutingPolicy{
			ID:         allocateUnusedID(usedIDs),
			Name:       resources.PolicyName(v4.Name, ""),
			Mode:       resources.RoutingReplace,
			LocalRules: convertV3Rules(v3.Routing.Rules, v4.CategoryBindings),
			UpdatedAt:  now,
		}
	} else {
		var mode string
		var localRules, subRules []resources.RoutingRule
		if v3.Private.Policy != nil {
			mode = normalizeV3RoutingMode(v3.Private.Policy.RoutingMode)
			subRules = convertV3Rules(v3.Private.Policy.SubscriptionRouting.Rules, v4.CategoryBindings)
			localRules = convertV3Rules(v3.Private.Policy.LocalRouting.Rules, v4.CategoryBindings)
			_ = convertV3Rules(v3.Routing.Rules, v4.CategoryBindings)
			if len(subRules) == 0 && (mode == resources.PolicyFollow || mode == resources.RoutingOverlay) {
				subRules = convertV3Rules(v3.Routing.Rules, v4.CategoryBindings)
			}
			if len(localRules) == 0 && mode == resources.RoutingReplace {
				localRules = convertV3Rules(v3.Routing.Rules, v4.CategoryBindings)
			}
		} else {
			mode = resources.PolicyFollow
			subRules = convertV3Rules(v3.Routing.Rules, v4.CategoryBindings)
		}
		if len(subRules) == 0 && len(localRules) == 0 {
			return nil
		}
		dedupMigratedRuleIDs(mode, localRules, subRules, v4.CategoryBindings)
		var originID string
		if v3.Private.Origin != nil {
			originID = string(v3.Private.Origin.ID)
		}
		policy = resources.RoutingPolicy{
			ID:                allocateUnusedID(usedIDs),
			Name:              resources.PolicyName(v4.Name, ""),
			Mode:              mode,
			LocalRules:        localRules,
			SubscriptionRules: subRules,
			Origin: &resources.PolicyOrigin{
				SourceConfigID: v4.ID,
				OriginID:       originID,
				UpdatedAt:      now,
			},
			UpdatedAt: now,
		}
	}
	if _, err := w.saveRoutingPolicyTx(ctx, tx, policy, nil, seq); err != nil {
		return err
	}
	v4.RoutingPolicyRef = policy.ID
	return nil
}

func dedupMigratedRuleIDs(mode string, localRules, subRules []resources.RoutingRule, bindings map[string]resources.Ref) {
	if len(localRules) == 0 || len(subRules) == 0 {
		return
	}
	subIDs := make(map[string]bool, len(subRules))
	for _, r := range subRules {
		subIDs[r.ID] = true
	}
	localIDs := make(map[string]bool, len(localRules))
	for _, r := range localRules {
		localIDs[r.ID] = true
	}
	if mode == resources.RoutingReplace {
		for i := range subRules {
			if localIDs[subRules[i].ID] {
				newID := uuid.NewString()
				if ref, ok := bindings[subRules[i].ID]; ok {
					bindings[newID] = ref
				}
				subRules[i].ID = newID
			}
		}
		return
	}
	for i := range localRules {
		if subIDs[localRules[i].ID] {
			newID := uuid.NewString()
			if ref, ok := bindings[localRules[i].ID]; ok {
				bindings[newID] = ref
			}
			localRules[i].ID = newID
		}
	}
}

func convertV3DNS(dns v3EmbeddedDNS, bindings map[string]resources.Ref) resources.DNSDefinition {
	out := resources.DNSDefinition{
		Enabled:           dns.Enabled,
		Matches:           slices.Clone(dns.Matches),
		DefaultResolverID: dns.DefaultResolverID,
	}
	if len(dns.Resolvers) > 0 {
		out.Resolvers = make([]resources.DNSResolver, 0, len(dns.Resolvers))
		for _, r := range dns.Resolvers {
			if r.Outbound.Kind != "" && r.Outbound.ID != "" {
				bindings[r.ID] = r.Outbound
			}
			out.Resolvers = append(out.Resolvers, resources.DNSResolver{
				ID:          r.ID,
				Name:        r.Name,
				Protocol:    r.Protocol,
				Address:     r.Address,
				BootstrapID: r.BootstrapID,
				OutboundReq: resources.DNSOutboundReqForRef(r.Outbound),
			})
		}
	}
	return out
}

func migrateV3DnsPolicy(ctx context.Context, tx *sql.Tx, w *Workspace, v4 *v4SealedConfiguration, v3 v3SealedConfiguration, seq int64, now string, usedIDs map[string]bool) error {
	var policy resources.DnsPolicy
	if v3.Private == nil {
		if !v3.DNS.Enabled && len(v3.DNS.Resolvers) == 0 {
			return nil
		}
		policy = resources.DnsPolicy{
			ID:        allocateUnusedID(usedIDs),
			Name:      resources.PolicyName(v4.Name, " DNS"),
			Mode:      resources.DNSLocal,
			LocalDNS:  convertV3DNS(v3.DNS, v4.ResolverOutboundBindings),
			UpdatedAt: now,
		}
	} else {
		var mode string
		var localDNS, subDNS resources.DNSDefinition
		if v3.Private.Policy != nil {
			mode = normalizeV3DNSMode(v3.Private.Policy.DNSMode)
			subDNS = convertV3DNS(v3.Private.Policy.SubscriptionDNS, v4.ResolverOutboundBindings)
			localDNS = convertV3DNS(v3.Private.Policy.LocalDNS, v4.ResolverOutboundBindings)
			_ = convertV3DNS(v3.DNS, v4.ResolverOutboundBindings)
			if len(subDNS.Resolvers) == 0 && mode == resources.PolicyFollow && v3.DNS.Enabled {
				subDNS = convertV3DNS(v3.DNS, v4.ResolverOutboundBindings)
			}
			if len(localDNS.Resolvers) == 0 && mode == resources.DNSLocal && v3.DNS.Enabled {
				localDNS = convertV3DNS(v3.DNS, v4.ResolverOutboundBindings)
			}
		} else {
			if !v3.DNS.Enabled && len(v3.DNS.Resolvers) == 0 {
				return nil
			}
			mode = resources.PolicyFollow
			subDNS = convertV3DNS(v3.DNS, v4.ResolverOutboundBindings)
		}
		if !localDNS.Enabled && len(localDNS.Resolvers) == 0 && !subDNS.Enabled && len(subDNS.Resolvers) == 0 {
			return nil
		}
		dedupMigratedResolverIDs(mode, &localDNS, &subDNS, v4.ResolverOutboundBindings)
		var originID string
		if v3.Private.Origin != nil {
			originID = string(v3.Private.Origin.ID)
		}
		policy = resources.DnsPolicy{
			ID:              allocateUnusedID(usedIDs),
			Name:            resources.PolicyName(v4.Name, " DNS"),
			Mode:            mode,
			LocalDNS:        localDNS,
			SubscriptionDNS: subDNS,
			Origin: &resources.PolicyOrigin{
				SourceConfigID: v4.ID,
				OriginID:       originID,
				UpdatedAt:      now,
			},
			UpdatedAt: now,
		}
	}
	if _, err := w.saveDnsPolicyTx(ctx, tx, policy, nil, seq); err != nil {
		return err
	}
	v4.DnsPolicyRef = policy.ID
	return nil
}

func dedupMigratedResolverIDs(mode string, localDNS, subDNS *resources.DNSDefinition, bindings map[string]resources.Ref) {
	if len(localDNS.Resolvers) == 0 || len(subDNS.Resolvers) == 0 {
		return
	}
	subIDs := make(map[string]bool, len(subDNS.Resolvers))
	for _, r := range subDNS.Resolvers {
		subIDs[r.ID] = true
	}
	collision := false
	for _, r := range localDNS.Resolvers {
		if subIDs[r.ID] {
			collision = true
			break
		}
	}
	if !collision {
		return
	}
	if mode == resources.DNSLocal {
		*subDNS = cloneDNSWithNewBindings(*subDNS, bindings)
	} else {
		*localDNS = cloneDNSWithNewBindings(*localDNS, bindings)
	}
}

func cloneDNSWithNewBindings(def resources.DNSDefinition, bindings map[string]resources.Ref) resources.DNSDefinition {
	cloned, remap, err := resources.CloneDNSDefinitionWithNewIDs(def, func() (string, error) {
		return uuid.NewString(), nil
	})
	if err != nil {
		return def
	}
	for oldID, newID := range remap {
		if ref, ok := bindings[oldID]; ok {
			bindings[newID] = ref
		}
	}
	return cloned
}

func verifyForeignKeys(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		return errors.New("v4 migration failed foreign_key_check")
	}
	return rows.Err()
}

func verifyDecryptedPayloads(ctx context.Context, tx *sql.Tx, w *Workspace) error {
	checks := []struct {
		table string
		kind  string
		probe func([]byte) error
	}{
		{"rule_set", "rule_set", func(b []byte) error { var v resources.RuleSet; return json.Unmarshal(b, &v) }},
		{"routing_policy", "routing_policy", func(b []byte) error { var v resources.RoutingPolicy; return json.Unmarshal(b, &v) }},
		{"dns_policy", "dns_policy", func(b []byte) error { var v resources.DnsPolicy; return json.Unmarshal(b, &v) }},
		{"configuration", "configuration", func(b []byte) error { var v sealedConfiguration; return json.Unmarshal(b, &v) }},
	}
	for _, c := range checks {
		rows, err := tx.QueryContext(ctx, "SELECT id, payload FROM "+c.table)
		if err != nil {
			return err
		}
		var items []rawSealedRow
		for rows.Next() {
			var row rawSealedRow
			if err := rows.Scan(&row.id, &row.sealed); err != nil {
				rows.Close()
				return err
			}
			items = append(items, row)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, item := range items {
			plain, err := w.OpenPayload(PayloadIdentity{ObjectID: item.id, Kind: c.kind, Version: 1}, item.sealed)
			if err != nil {
				return fmt.Errorf("verify decrypt %s/%s: %w", c.kind, item.id, err)
			}
			err = c.probe(plain)
			clear(plain)
			if err != nil {
				return fmt.Errorf("verify decode %s/%s: %w", c.kind, item.id, err)
			}
		}
	}
	return nil
}
