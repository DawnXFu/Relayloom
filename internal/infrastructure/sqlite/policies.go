package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"

	"relayloom/internal/domain/resources"
)

func (w *Workspace) openSealedPolicy(id, kind string, sealed []byte, dst any) error {
	plain, err := w.OpenPayload(PayloadIdentity{ObjectID: id, Kind: kind, Version: 1}, sealed)
	if err != nil {
		return err
	}
	defer clear(plain)
	return json.Unmarshal(plain, dst)
}

func (w *PolicyRepo) RuleSets(ctx context.Context) ([]resources.RuleSet, error) {
	rows, err := w.db.QueryContext(ctx, `
		SELECT r.id, r.payload
		FROM rule_set r
		JOIN object_identity o ON o.id = r.id
		LEFT JOIN display_order d ON d.scope = 'rule_set' AND d.item_id = r.id
		WHERE o.kind = 'rule_set' AND o.tombstone = 0
		ORDER BY COALESCE(d.position, 2147483647), r.id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]resources.RuleSet, 0)
	for rows.Next() {
		var id string
		var sealed []byte
		if err := rows.Scan(&id, &sealed); err != nil {
			return nil, err
		}
		var item resources.RuleSet
		if err := w.openSealedPolicy(id, "rule_set", sealed, &item); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (w *PolicyRepo) RuleSetByID(ctx context.Context, id string) (resources.RuleSet, error) {
	var sealed []byte
	err := w.db.QueryRowContext(ctx, `
		SELECT r.payload
		FROM rule_set r
		JOIN object_identity o ON o.id = r.id
		WHERE r.id = ? AND o.kind = 'rule_set' AND o.tombstone = 0
	`, id).Scan(&sealed)
	if err != nil {
		return resources.RuleSet{}, notFound(err)
	}
	var item resources.RuleSet
	if err := w.openSealedPolicy(id, "rule_set", sealed, &item); err != nil {
		return resources.RuleSet{}, err
	}
	return item, nil
}

func (w *PolicyRepo) SaveRuleSet(ctx context.Context, set resources.RuleSet, previous *resources.RuleSet) (resources.RuleSet, error) {
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		var seq int64
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 RETURNING change_seq`).Scan(&seq); err != nil {
			return err
		}
		var err error
		set, err = w.saveRuleSetTx(ctx, tx, set, previous, seq)
		return err
	})
	return set, err
}

// ImportRuleSets inserts a batch of brand-new rule sets in a single
// transaction: the whole batch shares one change-sequence bump, and a failure
// inserting any member rolls back every insert (the first N-1 included).
func (w *PolicyRepo) ImportRuleSets(ctx context.Context, sets []resources.RuleSet) ([]resources.RuleSet, error) {
	saved := make([]resources.RuleSet, 0, len(sets))
	if len(sets) == 0 {
		return saved, nil
	}
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		var seq int64
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 RETURNING change_seq`).Scan(&seq); err != nil {
			return err
		}
		for _, set := range sets {
			out, err := w.saveRuleSetTx(ctx, tx, set, nil, seq)
			if err != nil {
				return err
			}
			saved = append(saved, out)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

func (w *Workspace) saveRuleSetTx(ctx context.Context, tx *sql.Tx, set resources.RuleSet, previous *resources.RuleSet, seq int64) (resources.RuleSet, error) {
	set.Revision = strconv.FormatInt(seq, 10)
	if previous == nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind) VALUES (?,'rule_set')`, set.ID); err != nil {
			return set, err
		}
	} else {
		var payload []byte
		err := tx.QueryRowContext(ctx, `
			SELECT r.payload
			FROM rule_set r
			JOIN object_identity o ON o.id = r.id
			WHERE r.id = ? AND o.kind = 'rule_set' AND o.tombstone = 0
		`, set.ID).Scan(&payload)
		if err != nil {
			return set, err
		}
		var stored resources.RuleSet
		if err := w.openSealedPolicy(set.ID, "rule_set", payload, &stored); err != nil {
			return set, err
		}
		if stored.Revision != previous.Revision {
			return set, ErrRevisionConflict
		}
	}
	sealed, err := w.sealRoutingValue(set.ID, "rule_set", set)
	if err != nil {
		return set, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO rule_set VALUES (?,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload`, set.ID, sealed); err != nil {
		return set, err
	}
	return set, nil
}

func (w *PolicyRepo) DeleteRuleSet(ctx context.Context, id string, expectedSeq int64) (string, error) {
	var seq int64
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		if err := advanceConfirmedChange(ctx, tx, expectedSeq, &seq); err != nil {
			return err
		}
		if err := deleteSealedPolicyObjectTx(ctx, tx, "rule_set", "rule_set", id); err != nil {
			return err
		}
		return removeRevokedGeneration(ctx, tx)
	})
	return strconv.FormatInt(seq, 10), err
}

func (w *PolicyRepo) RoutingPolicies(ctx context.Context) ([]resources.RoutingPolicy, error) {
	rows, err := w.db.QueryContext(ctx, `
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
	items := make([]resources.RoutingPolicy, 0)
	for rows.Next() {
		var id string
		var sealed []byte
		if err := rows.Scan(&id, &sealed); err != nil {
			return nil, err
		}
		var item resources.RoutingPolicy
		if err := w.openSealedPolicy(id, "routing_policy", sealed, &item); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (w *PolicyRepo) RoutingPolicy(ctx context.Context, id string) (resources.RoutingPolicy, error) {
	var sealed []byte
	err := w.db.QueryRowContext(ctx, `
		SELECT p.payload
		FROM routing_policy p
		JOIN object_identity o ON o.id = p.id
		WHERE p.id = ? AND o.kind = 'routing_policy' AND o.tombstone = 0
	`, id).Scan(&sealed)
	if err != nil {
		return resources.RoutingPolicy{}, notFound(err)
	}
	var item resources.RoutingPolicy
	if err := w.openSealedPolicy(id, "routing_policy", sealed, &item); err != nil {
		return resources.RoutingPolicy{}, err
	}
	return item, nil
}

func (w *PolicyRepo) SaveRoutingPolicy(ctx context.Context, policy resources.RoutingPolicy, previous *resources.RoutingPolicy) (resources.RoutingPolicy, error) {
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		var seq int64
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 RETURNING change_seq`).Scan(&seq); err != nil {
			return err
		}
		var err error
		policy, err = w.saveRoutingPolicyTx(ctx, tx, policy, previous, seq)
		return err
	})
	return policy, err
}

func (w *Workspace) saveRoutingPolicyTx(ctx context.Context, tx *sql.Tx, policy resources.RoutingPolicy, previous *resources.RoutingPolicy, seq int64) (resources.RoutingPolicy, error) {
	policy.Revision = strconv.FormatInt(seq, 10)
	if previous == nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind,owner_id) VALUES (?,'routing_policy',NULLIF(?,''))`, policy.ID, policy.ConfigID); err != nil {
			return policy, err
		}
	} else {
		var payload []byte
		err := tx.QueryRowContext(ctx, `
			SELECT p.payload
			FROM routing_policy p
			JOIN object_identity o ON o.id = p.id
			WHERE p.id = ? AND o.kind = 'routing_policy' AND o.tombstone = 0
		`, policy.ID).Scan(&payload)
		if err != nil {
			return policy, err
		}
		var stored resources.RoutingPolicy
		if err := w.openSealedPolicy(policy.ID, "routing_policy", payload, &stored); err != nil {
			return policy, err
		}
		if stored.Revision != previous.Revision {
			return policy, ErrRevisionConflict
		}
	}
	sealed, err := w.sealRoutingValue(policy.ID, "routing_policy", policy)
	if err != nil {
		return policy, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO routing_policy VALUES (?,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload`, policy.ID, sealed); err != nil {
		return policy, err
	}
	return policy, nil
}

func (w *PolicyRepo) DeleteRoutingPolicy(ctx context.Context, id string, expectedSeq int64) (string, error) {
	var seq int64
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		if err := advanceConfirmedChange(ctx, tx, expectedSeq, &seq); err != nil {
			return err
		}
		if err := deleteSealedPolicyObjectTx(ctx, tx, "routing_policy", "routing_policy", id); err != nil {
			return err
		}
		return removeRevokedGeneration(ctx, tx)
	})
	return strconv.FormatInt(seq, 10), err
}

func (w *PolicyRepo) DnsPolicies(ctx context.Context) ([]resources.DnsPolicy, error) {
	rows, err := w.db.QueryContext(ctx, `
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
	items := make([]resources.DnsPolicy, 0)
	for rows.Next() {
		var id string
		var sealed []byte
		if err := rows.Scan(&id, &sealed); err != nil {
			return nil, err
		}
		var item resources.DnsPolicy
		if err := w.openSealedPolicy(id, "dns_policy", sealed, &item); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (w *PolicyRepo) DnsPolicy(ctx context.Context, id string) (resources.DnsPolicy, error) {
	var sealed []byte
	err := w.db.QueryRowContext(ctx, `
		SELECT p.payload
		FROM dns_policy p
		JOIN object_identity o ON o.id = p.id
		WHERE p.id = ? AND o.kind = 'dns_policy' AND o.tombstone = 0
	`, id).Scan(&sealed)
	if err != nil {
		return resources.DnsPolicy{}, notFound(err)
	}
	var item resources.DnsPolicy
	if err := w.openSealedPolicy(id, "dns_policy", sealed, &item); err != nil {
		return resources.DnsPolicy{}, err
	}
	return item, nil
}

func (w *PolicyRepo) SaveDnsPolicy(ctx context.Context, policy resources.DnsPolicy, previous *resources.DnsPolicy) (resources.DnsPolicy, error) {
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		var seq int64
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 RETURNING change_seq`).Scan(&seq); err != nil {
			return err
		}
		var err error
		policy, err = w.saveDnsPolicyTx(ctx, tx, policy, previous, seq)
		return err
	})
	return policy, err
}

func (w *Workspace) saveDnsPolicyTx(ctx context.Context, tx *sql.Tx, policy resources.DnsPolicy, previous *resources.DnsPolicy, seq int64) (resources.DnsPolicy, error) {
	policy.Revision = strconv.FormatInt(seq, 10)
	if previous == nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind,owner_id) VALUES (?,'dns_policy',NULLIF(?,''))`, policy.ID, policy.ConfigID); err != nil {
			return policy, err
		}
	} else {
		var payload []byte
		err := tx.QueryRowContext(ctx, `
			SELECT p.payload
			FROM dns_policy p
			JOIN object_identity o ON o.id = p.id
			WHERE p.id = ? AND o.kind = 'dns_policy' AND o.tombstone = 0
		`, policy.ID).Scan(&payload)
		if err != nil {
			return policy, err
		}
		var stored resources.DnsPolicy
		if err := w.openSealedPolicy(policy.ID, "dns_policy", payload, &stored); err != nil {
			return policy, err
		}
		if stored.Revision != previous.Revision {
			return policy, ErrRevisionConflict
		}
	}
	sealed, err := w.sealRoutingValue(policy.ID, "dns_policy", policy)
	if err != nil {
		return policy, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO dns_policy VALUES (?,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload`, policy.ID, sealed); err != nil {
		return policy, err
	}
	return policy, nil
}

func (w *PolicyRepo) DeleteDnsPolicy(ctx context.Context, id string, expectedSeq int64) (string, error) {
	var seq int64
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		if err := advanceConfirmedChange(ctx, tx, expectedSeq, &seq); err != nil {
			return err
		}
		if err := deleteSealedPolicyObjectTx(ctx, tx, "dns_policy", "dns_policy", id); err != nil {
			return err
		}
		return removeRevokedGeneration(ctx, tx)
	})
	return strconv.FormatInt(seq, 10), err
}

// deleteSealedPolicyObjectTx removes the payload row while retaining the
// object_identity row marked tombstone=1 so downstream configuration_reference
// foreign keys stay intact for MISSING_* diagnostics.
func deleteSealedPolicyObjectTx(ctx context.Context, tx *sql.Tx, table, kind, id string) error {
	identity, err := readIdentity(ctx, tx, id)
	if err != nil {
		return err
	}
	if identity.Missing || identity.Kind != kind {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE id=?", id); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE object_identity SET tombstone=1 WHERE id=?`, id)
	return err
}

type ConfigurationImportCommit struct {
	Configuration resources.Configuration
	RoutingPolicy *resources.RoutingPolicy
	DnsPolicy     *resources.DnsPolicy
	RuleSets      []resources.RuleSet
}

func (w *PolicyRepo) CommitConfigurationImport(ctx context.Context, commit ConfigurationImportCommit) (ConfigurationImportCommit, error) {
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		var seq int64
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 RETURNING change_seq`).Scan(&seq); err != nil {
			return err
		}
		for i, set := range commit.RuleSets {
			saved, err := w.saveRuleSetTx(ctx, tx, set, nil, seq)
			if err != nil {
				return err
			}
			commit.RuleSets[i] = saved
		}
		var routingOwnerID, dnsOwnerID string
		if commit.RoutingPolicy != nil {
			rp := *commit.RoutingPolicy
			routingOwnerID = rp.ConfigID
			rp.ConfigID = ""
			saved, err := w.saveRoutingPolicyTx(ctx, tx, rp, nil, seq)
			if err != nil {
				return err
			}
			saved.ConfigID = routingOwnerID
			commit.RoutingPolicy = &saved
		}
		if commit.DnsPolicy != nil {
			dp := *commit.DnsPolicy
			dnsOwnerID = dp.ConfigID
			dp.ConfigID = ""
			saved, err := w.saveDnsPolicyTx(ctx, tx, dp, nil, seq)
			if err != nil {
				return err
			}
			saved.ConfigID = dnsOwnerID
			commit.DnsPolicy = &saved
		}
		savedCfg, err := w.saveConfigurationTx(ctx, tx, commit.Configuration, nil, seq)
		if err != nil {
			return err
		}
		commit.Configuration = savedCfg
		if commit.RoutingPolicy != nil && routingOwnerID != "" {
			sealed, err := w.sealRoutingValue(commit.RoutingPolicy.ID, "routing_policy", *commit.RoutingPolicy)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE routing_policy SET payload=? WHERE id=?`, sealed, commit.RoutingPolicy.ID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE object_identity SET owner_id=? WHERE id=?`, routingOwnerID, commit.RoutingPolicy.ID); err != nil {
				return err
			}
		}
		if commit.DnsPolicy != nil && dnsOwnerID != "" {
			sealed, err := w.sealRoutingValue(commit.DnsPolicy.ID, "dns_policy", *commit.DnsPolicy)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE dns_policy SET payload=? WHERE id=?`, sealed, commit.DnsPolicy.ID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE object_identity SET owner_id=? WHERE id=?`, dnsOwnerID, commit.DnsPolicy.ID); err != nil {
				return err
			}
		}
		return nil
	})
	return commit, err
}

type ConfigurationRefreshCommit struct {
	RequirePrivatePolicies bool
	Configuration          resources.Configuration
	PrevConfiguration      *resources.Configuration
	RoutingPolicy          *resources.RoutingPolicy
	PrevRoutingPolicy      *resources.RoutingPolicy
	DependentRouting       []RoutingPolicyUpdate
	DnsPolicy              *resources.DnsPolicy
	PrevDnsPolicy          *resources.DnsPolicy
	SaveRuleSets           []resources.RuleSet
	PrevRuleSets           map[string]*resources.RuleSet
	DeleteRuleSetIDs       []string
}

type RoutingPolicyUpdate struct {
	Policy   resources.RoutingPolicy
	Previous resources.RoutingPolicy
}

var ErrSharedRepairPolicy = errors.New("cannot repair a policy referenced by another configuration")

func (w *PolicyRepo) CommitConfigurationRefresh(ctx context.Context, commit ConfigurationRefreshCommit) (resources.Configuration, error) {
	var saved resources.Configuration
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		var seq int64
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 RETURNING change_seq`).Scan(&seq); err != nil {
			return err
		}
		if commit.RequirePrivatePolicies {
			for _, policy := range []struct{ id, owner string }{
				repairRoutingOwner(commit.RoutingPolicy),
				repairDNSOwner(commit.DnsPolicy),
			} {
				if policy.id == "" {
					continue
				}
				var shared bool
				err := tx.QueryRowContext(ctx, `SELECT EXISTS(
					SELECT 1 FROM configuration_reference WHERE ref_id=? AND config_id<>?
				)`, policy.id, commit.Configuration.ID).Scan(&shared)
				if err != nil {
					return err
				}
				if shared || (policy.owner != "" && policy.owner != commit.Configuration.ID) {
					return ErrSharedRepairPolicy
				}
			}
		}
		for _, set := range commit.SaveRuleSets {
			var prev *resources.RuleSet
			if commit.PrevRuleSets != nil {
				prev = commit.PrevRuleSets[set.ID]
			}
			if _, err := w.saveRuleSetTx(ctx, tx, set, prev, seq); err != nil {
				return err
			}
		}
		for _, id := range commit.DeleteRuleSetIDs {
			if err := deleteSealedPolicyObjectTx(ctx, tx, "rule_set", "rule_set", id); err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
		}
		if commit.RoutingPolicy != nil {
			if _, err := w.saveRoutingPolicyTx(ctx, tx, *commit.RoutingPolicy, commit.PrevRoutingPolicy, seq); err != nil {
				return err
			}
		}
		for _, update := range commit.DependentRouting {
			if _, err := w.saveRoutingPolicyTx(ctx, tx, update.Policy, &update.Previous, seq); err != nil {
				return err
			}
		}
		if commit.DnsPolicy != nil {
			if _, err := w.saveDnsPolicyTx(ctx, tx, *commit.DnsPolicy, commit.PrevDnsPolicy, seq); err != nil {
				return err
			}
		}
		var err error
		saved, err = w.saveConfigurationTx(ctx, tx, commit.Configuration, commit.PrevConfiguration, seq)
		return err
	})
	return saved, err
}

func repairRoutingOwner(policy *resources.RoutingPolicy) (owner struct{ id, owner string }) {
	if policy != nil {
		owner.id, owner.owner = policy.ID, policy.ConfigID
	}
	return
}

func repairDNSOwner(policy *resources.DnsPolicy) (owner struct{ id, owner string }) {
	if policy != nil {
		owner.id, owner.owner = policy.ID, policy.ConfigID
	}
	return
}

func (w *Workspace) saveConfigurationTx(ctx context.Context, tx *sql.Tx, config resources.Configuration, previous *resources.Configuration, seq int64) (resources.Configuration, error) {
	config.Revision = strconv.FormatInt(seq, 10)
	if previous == nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind) VALUES (?,'configuration')`, config.ID); err != nil {
			return config, err
		}
	} else {
		var payload []byte
		if err := tx.QueryRowContext(ctx, `SELECT payload FROM configuration WHERE id=?`, config.ID).Scan(&payload); err != nil {
			return config, err
		}
		stored, err := w.openConfiguration(config.ID, payload)
		if err != nil {
			return config, err
		}
		if stored.Revision != previous.Revision {
			return config, ErrRevisionConflict
		}
	}
	sealed, err := w.sealRoutingValue(config.ID, "configuration", sealedConfiguration{Configuration: config, Private: config.Snapshot})
	if err != nil {
		return config, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO configuration VALUES (?,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload`, config.ID, sealed); err != nil {
		return config, err
	}
	if err := w.saveTargetIdentities(ctx, tx, config); err != nil {
		return config, err
	}
	if err := removeRevokedGeneration(ctx, tx); err != nil {
		return config, err
	}
	if err := removeRevokedSubscriptions(ctx, tx); err != nil {
		return config, err
	}
	if err := w.saveConfigurationReferences(ctx, tx, config); err != nil {
		return config, err
	}
	return config, nil
}
