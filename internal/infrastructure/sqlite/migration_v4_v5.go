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

type v4SealedConfiguration struct {
	resources.Configuration
	CategoryBindings         map[string]resources.Ref         `json:"categoryBindings,omitempty"`
	ResolverOutboundBindings map[string]resources.Ref         `json:"resolverOutboundBindings,omitempty"`
	Private                  *resources.ConfigurationSnapshot `json:"private,omitempty"`
}

func migrateV4ToV5(ctx context.Context, path, id string, aead cipher.AEAD, permissions workspacePermissions) (err error) {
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

	backupPath := filepath.Join(filepath.Dir(path), fmt.Sprintf("workspace.v4.bak-%s.sqlite", time.Now().UTC().Format("20060102T150405.000000000Z")))
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, backupPath); err != nil {
		_ = os.Remove(backupPath)
		return fmt.Errorf("create v4 backup: %w", err)
	}
	if err := permissions.check(backupPath, false); err != nil {
		_ = os.Remove(backupPath)
		return fmt.Errorf("secure v4 backup: %w", err)
	}

	helper := &Workspace{id: id, aead: aead}

	return inTransaction(ctx, db, func(tx *sql.Tx) error {
		if err := applySchema(ctx, tx); err != nil {
			return err
		}
		var seq int64
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 RETURNING change_seq`).Scan(&seq); err != nil {
			return err
		}
		revStr := strconv.FormatInt(seq, 10)

		routingMap, err := readAllV4RoutingPolicies(ctx, tx, helper)
		if err != nil {
			return err
		}
		dnsMap, err := readAllV4DnsPolicies(ctx, tx, helper)
		if err != nil {
			return err
		}

		type cfgRow struct {
			id      string
			payload []byte
		}
		rows, err := tx.QueryContext(ctx, `SELECT id, payload FROM configuration ORDER BY id`)
		if err != nil {
			return err
		}
		var configs []cfgRow
		for rows.Next() {
			var r cfgRow
			if err := rows.Scan(&r.id, &r.payload); err != nil {
				rows.Close()
				return err
			}
			configs = append(configs, r)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := rows.Err(); err != nil {
			return err
		}

		claimedRouting := make(map[string]bool)
		claimedDns := make(map[string]bool)

		for _, row := range configs {
			plain, err := helper.OpenPayload(PayloadIdentity{ObjectID: row.id, Kind: "configuration", Version: 1}, row.payload)
			if err != nil {
				return fmt.Errorf("open v4 configuration %s: %w", row.id, err)
			}
			var v4 v4SealedConfiguration
			unmarshalErr := json.Unmarshal(plain, &v4)
			clear(plain)
			if unmarshalErr != nil {
				return fmt.Errorf("decode v4 configuration %s: %w", row.id, unmarshalErr)
			}
			cfg := v4.Configuration
			cfg.Snapshot = v4.Private
			cfg.Revision = revStr

			if cfg.RoutingPolicyRef != "" {
				if base, ok := routingMap[cfg.RoutingPolicyRef]; ok {
					pol := cloneRoutingPolicyForV5(base)
					pol.ConfigID = cfg.ID
					pol.Revision = revStr
					injectRoutingBindings(&pol, v4.CategoryBindings)
					if claimedRouting[base.ID] {
						pol.ID = uuid.NewString()
						cfg.RoutingPolicyRef = pol.ID
						if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind,owner_id) VALUES (?,'routing_policy',?)`, pol.ID, cfg.ID); err != nil {
							return err
						}
					} else {
						claimedRouting[base.ID] = true
						if _, err := tx.ExecContext(ctx, `UPDATE object_identity SET owner_id=? WHERE id=?`, cfg.ID, pol.ID); err != nil {
							return err
						}
					}
					sealed, err := helper.sealRoutingValue(pol.ID, "routing_policy", pol)
					if err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, `INSERT INTO routing_policy VALUES (?,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload`, pol.ID, sealed); err != nil {
						return err
					}
				}
			}

			if cfg.DnsPolicyRef != "" {
				if base, ok := dnsMap[cfg.DnsPolicyRef]; ok {
					pol := cloneDnsPolicyForV5(base)
					pol.ConfigID = cfg.ID
					pol.Revision = revStr
					injectDnsBindings(&pol, v4.ResolverOutboundBindings)
					if claimedDns[base.ID] {
						pol.ID = uuid.NewString()
						cfg.DnsPolicyRef = pol.ID
						if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind,owner_id) VALUES (?,'dns_policy',?)`, pol.ID, cfg.ID); err != nil {
							return err
						}
					} else {
						claimedDns[base.ID] = true
						if _, err := tx.ExecContext(ctx, `UPDATE object_identity SET owner_id=? WHERE id=?`, cfg.ID, pol.ID); err != nil {
							return err
						}
					}
					sealed, err := helper.sealRoutingValue(pol.ID, "dns_policy", pol)
					if err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, `INSERT INTO dns_policy VALUES (?,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload`, pol.ID, sealed); err != nil {
						return err
					}
				}
			}

			resealed, err := helper.sealRoutingValue(row.id, "configuration", sealedConfiguration{Configuration: cfg, Private: cfg.Snapshot})
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE configuration SET payload=? WHERE id=?`, resealed, row.id); err != nil {
				return err
			}
			if err := helper.saveConfigurationReferences(ctx, tx, cfg); err != nil {
				return err
			}
		}

		// Tombstone orphaned routing and DNS policies not owned by any configuration.
		for pid := range routingMap {
			if !claimedRouting[pid] {
				if err := deleteSealedPolicyObjectTx(ctx, tx, "routing_policy", "routing_policy", pid); err != nil && !errors.Is(err, ErrNotFound) {
					return err
				}
			}
		}
		for pid := range dnsMap {
			if !claimedDns[pid] {
				if err := deleteSealedPolicyObjectTx(ctx, tx, "dns_policy", "dns_policy", pid); err != nil && !errors.Is(err, ErrNotFound) {
					return err
				}
			}
		}

		_, err = tx.ExecContext(ctx, `PRAGMA user_version = 5`)
		return err
	})
}

func readAllV4RoutingPolicies(ctx context.Context, tx *sql.Tx, helper *Workspace) (map[string]resources.RoutingPolicy, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT p.id, p.payload
		FROM routing_policy p
		JOIN object_identity o ON o.id = p.id
		WHERE o.kind = 'routing_policy' AND o.tombstone = 0
		ORDER BY p.id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]resources.RoutingPolicy)
	for rows.Next() {
		var pid string
		var sealed []byte
		if err := rows.Scan(&pid, &sealed); err != nil {
			return nil, err
		}
		var item resources.RoutingPolicy
		if err := helper.openSealedPolicy(pid, "routing_policy", sealed, &item); err != nil {
			return nil, err
		}
		out[pid] = item
	}
	return out, rows.Err()
}

func readAllV4DnsPolicies(ctx context.Context, tx *sql.Tx, helper *Workspace) (map[string]resources.DnsPolicy, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT p.id, p.payload
		FROM dns_policy p
		JOIN object_identity o ON o.id = p.id
		WHERE o.kind = 'dns_policy' AND o.tombstone = 0
		ORDER BY p.id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]resources.DnsPolicy)
	for rows.Next() {
		var pid string
		var sealed []byte
		if err := rows.Scan(&pid, &sealed); err != nil {
			return nil, err
		}
		var item resources.DnsPolicy
		if err := helper.openSealedPolicy(pid, "dns_policy", sealed, &item); err != nil {
			return nil, err
		}
		out[pid] = item
	}
	return out, rows.Err()
}

func cloneRoutingPolicyForV5(src resources.RoutingPolicy) resources.RoutingPolicy {
	cp := src
	if src.Origin != nil {
		o := *src.Origin
		cp.Origin = &o
	}
	cp.LocalRules = make([]resources.RoutingRule, len(src.LocalRules))
	for i, r := range src.LocalRules {
		r.RuleSetIDs = slices.Clone(r.RuleSetIDs)
		cp.LocalRules[i] = r
	}
	cp.SubscriptionRules = make([]resources.RoutingRule, len(src.SubscriptionRules))
	for i, r := range src.SubscriptionRules {
		r.RuleSetIDs = slices.Clone(r.RuleSetIDs)
		cp.SubscriptionRules[i] = r
	}
	return cp
}

func cloneDnsPolicyForV5(src resources.DnsPolicy) resources.DnsPolicy {
	cp := src
	if src.Origin != nil {
		o := *src.Origin
		cp.Origin = &o
	}
	cloneDef := func(d resources.DNSDefinition) resources.DNSDefinition {
		out := d
		out.Resolvers = make([]resources.DNSResolver, len(d.Resolvers))
		for i, r := range d.Resolvers {
			if r.Outbound != nil {
				ref := *r.Outbound
				r.Outbound = &ref
			}
			out.Resolvers[i] = r
		}
		out.Matches = slices.Clone(d.Matches)
		return out
	}
	cp.LocalDNS = cloneDef(src.LocalDNS)
	cp.SubscriptionDNS = cloneDef(src.SubscriptionDNS)
	return cp
}

func injectRoutingBindings(pol *resources.RoutingPolicy, bindings map[string]resources.Ref) {
	if len(bindings) == 0 {
		return
	}
	for i := range pol.LocalRules {
		if pol.LocalRules[i].Outbound.Kind == "" {
			if ref, ok := bindings[pol.LocalRules[i].ID]; ok {
				pol.LocalRules[i].Outbound = ref
			}
		}
	}
	for i := range pol.SubscriptionRules {
		if pol.SubscriptionRules[i].Outbound.Kind == "" {
			if ref, ok := bindings[pol.SubscriptionRules[i].ID]; ok {
				pol.SubscriptionRules[i].Outbound = ref
			}
		}
	}
}

func injectDnsBindings(pol *resources.DnsPolicy, bindings map[string]resources.Ref) {
	if len(bindings) == 0 {
		return
	}
	inject := func(resolvers []resources.DNSResolver) {
		for i := range resolvers {
			if resolvers[i].Outbound == nil {
				if ref, ok := bindings[resolvers[i].ID]; ok && ref.Kind != "" && ref.ID != "" {
					cp := ref
					resolvers[i].Outbound = &cp
				}
			}
		}
	}
	inject(pol.LocalDNS.Resolvers)
	inject(pol.SubscriptionDNS.Resolvers)
}
