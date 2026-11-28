package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"

	"relayloom/internal/domain/resources"
)

func (w *Workspace) RoutingPolicies(ctx context.Context) ([]resources.RoutingPolicy, error) {
	var exists bool
	if err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='routing_policy' AND type='table')`).Scan(&exists); err != nil || !exists {
		return nil, err
	}
	rows, err := w.db.QueryContext(ctx, `SELECT id,payload FROM routing_policy ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var policies []resources.RoutingPolicy
	for rows.Next() {
		var id string
		var sealed []byte
		if err := rows.Scan(&id, &sealed); err != nil {
			return nil, err
		}
		plain, err := w.OpenPayload(PayloadIdentity{ObjectID: id, Kind: "routing-policy", Version: 1}, sealed)
		if err != nil {
			return nil, err
		}
		var policy resources.RoutingPolicy
		err = json.Unmarshal(plain, &policy)
		clear(plain)
		if err != nil {
			return nil, err
		}
		policies = append(policies, policy)
	}
	return policies, rows.Err()
}

func (w *Workspace) SaveRoutingPolicy(ctx context.Context, policy resources.RoutingPolicy, previous *resources.RoutingPolicy, copies []resources.RuleSet) (resources.RoutingPolicy, error) {
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		var seq int64
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 RETURNING change_seq`).Scan(&seq); err != nil {
			return err
		}
		policy.Revision = strconv.FormatInt(seq, 10)
		if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS routing_policy (
			id TEXT PRIMARY KEY REFERENCES object_identity(id),payload BLOB NOT NULL
		) STRICT;
		CREATE TABLE IF NOT EXISTS routing_rule_reference (
			policy_id TEXT NOT NULL REFERENCES routing_policy(id) ON DELETE CASCADE,
			classification_id TEXT NOT NULL REFERENCES object_identity(id),
			rule_set_id TEXT NOT NULL REFERENCES object_identity(id),
			PRIMARY KEY(classification_id,rule_set_id)
		) STRICT;
		CREATE INDEX IF NOT EXISTS routing_rule_reference_target ON routing_rule_reference(rule_set_id);`); err != nil {
			return err
		}
		if previous == nil {
			if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind) VALUES (?,'routing_policy')`, policy.ID); err != nil {
				return err
			}
		}
		if err := w.insertOwnedRuleSets(ctx, tx, policy.ID, policy.Revision, copies); err != nil {
			return err
		}
		sealed, err := w.sealRoutingValue(policy.ID, "routing-policy", policy)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO routing_policy VALUES (?,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload`, policy.ID, sealed); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM routing_rule_reference WHERE policy_id=?`, policy.ID); err != nil {
			return err
		}
		retained := make(map[string]bool)
		for _, row := range policy.Classifications {
			retained[row.ID] = true
			if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind,owner_id) VALUES (?,'classification',?) ON CONFLICT(id) DO NOTHING`, row.ID, policy.ID); err != nil {
				return err
			}
			for _, ref := range row.RuleSetIDs {
				if _, err := tx.ExecContext(ctx, `INSERT INTO routing_rule_reference VALUES (?,?,?)`, policy.ID, row.ID, ref); err != nil {
					return err
				}
			}
		}
		if previous != nil {
			for _, row := range previous.Classifications {
				if !retained[row.ID] {
					if _, err := tx.ExecContext(ctx, `UPDATE object_identity SET tombstone=1 WHERE id=?`, row.ID); err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
	return policy, err
}

func (w *Workspace) insertOwnedRuleSets(ctx context.Context, tx *sql.Tx, policyID, revision string, copies []resources.RuleSet) error {
	for _, set := range copies {
		if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind,owner_id) VALUES (?,'rule_set',?)`, set.ID, policyID); err != nil {
			return err
		}
	}
	for _, set := range copies {
		set.Revision = revision
		sealed, err := w.sealRoutingValue(set.ID, "rule_set", set)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO rule_resource VALUES (?,?)`, set.ID, sealed); err != nil {
			return err
		}
		for position, member := range set.Members {
			if _, err := tx.ExecContext(ctx, `INSERT INTO rule_member VALUES (?,?,?)`, set.ID, position, member.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (w *Workspace) sealRoutingValue(id, kind string, value any) ([]byte, error) {
	plain, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	return w.SealPayload(PayloadIdentity{ObjectID: id, Kind: kind, Version: 1}, plain)
}

func (w *Workspace) DeleteRoutingPolicy(ctx context.Context, id string, expectedSeq int64) (string, error) {
	var seq int64
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 AND change_seq=? RETURNING change_seq`, expectedSeq).Scan(&seq); err != nil {
			return err
		}
		var hasRules bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='rule_resource' AND type='table')`).Scan(&hasRules); err != nil {
			return err
		}
		if hasRules {
			if _, err := tx.ExecContext(ctx, `DELETE FROM rule_resource WHERE id IN (SELECT id FROM object_identity WHERE owner_id=? AND kind='rule_set')`, id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM routing_policy WHERE id=?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE object_identity SET tombstone=1 WHERE id=? OR owner_id=?`, id, id)
		return err
	})
	return strconv.FormatInt(seq, 10), err
}

func (w *Workspace) RoutingRuleDependents(ctx context.Context, ruleID string) ([]string, error) {
	var exists bool
	if err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='routing_rule_reference' AND type='table')`).Scan(&exists); err != nil || !exists {
		return nil, err
	}
	rows, err := w.db.QueryContext(ctx, `SELECT DISTINCT policy_id FROM routing_rule_reference WHERE rule_set_id=? ORDER BY policy_id`, ruleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
