package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"

	"relayloom/internal/domain/resources"
)

func (w *Workspace) DNSPolicies(ctx context.Context) ([]resources.DNSPolicy, error) {
	var exists bool
	if err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='dns_policy')`).Scan(&exists); err != nil || !exists {
		return nil, err
	}
	rows, err := w.db.QueryContext(ctx, `SELECT id,payload FROM dns_policy ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]resources.DNSPolicy, 0)
	for rows.Next() {
		var id string
		var sealed []byte
		if err := rows.Scan(&id, &sealed); err != nil {
			return nil, err
		}
		plain, err := w.OpenPayload(PayloadIdentity{ObjectID: id, Kind: "dns-policy", Version: 1}, sealed)
		if err != nil {
			return nil, err
		}
		var policy resources.DNSPolicy
		err = json.Unmarshal(plain, &policy)
		clear(plain)
		if err != nil {
			return nil, err
		}
		items = append(items, policy)
	}
	return items, rows.Err()
}

func (w *Workspace) SaveDNSPolicy(ctx context.Context, policy resources.DNSPolicy, previous *resources.DNSPolicy, copies []resources.RuleSet) (resources.DNSPolicy, error) {
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		var seq int64
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 RETURNING change_seq`).Scan(&seq); err != nil {
			return err
		}
		policy.Revision = strconv.FormatInt(seq, 10)
		if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS dns_policy (
			id TEXT PRIMARY KEY REFERENCES object_identity(id), payload BLOB NOT NULL
		) STRICT;
		CREATE TABLE IF NOT EXISTS dns_rule_reference (
			policy_id TEXT NOT NULL REFERENCES dns_policy(id) ON DELETE CASCADE,
			rule_set_id TEXT NOT NULL REFERENCES object_identity(id), PRIMARY KEY(policy_id,rule_set_id)
		) STRICT;
		CREATE INDEX IF NOT EXISTS dns_rule_reference_target ON dns_rule_reference(rule_set_id);`); err != nil {
			return err
		}
		if previous == nil {
			if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind) VALUES (?,'dns_policy')`, policy.ID); err != nil {
				return err
			}
		}
		if err := w.insertOwnedRuleSets(ctx, tx, policy.ID, policy.Revision, copies); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE object_identity SET tombstone=1 WHERE owner_id=? AND kind IN ('dns_resolver','dns_requirement')`, policy.ID); err != nil {
			return err
		}
		for _, resolver := range policy.Resolvers {
			if err := saveDNSIdentity(ctx, tx, policy.ID, resolver.ID, "dns_resolver"); err != nil {
				return err
			}
		}
		for _, requirement := range policy.Requirements {
			if err := saveDNSIdentity(ctx, tx, policy.ID, requirement.ID, "dns_requirement"); err != nil {
				return err
			}
		}
		sealed, err := w.sealRoutingValue(policy.ID, "dns-policy", policy)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO dns_policy VALUES (?,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload`, policy.ID, sealed); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM dns_rule_reference WHERE policy_id=?`, policy.ID); err != nil {
			return err
		}
		for _, item := range policy.Matches {
			if _, err := tx.ExecContext(ctx, `INSERT INTO dns_rule_reference VALUES (?,?) ON CONFLICT DO NOTHING`, policy.ID, item.RuleSetID); err != nil {
				return err
			}
		}
		return nil
	})
	return policy, err
}

func saveDNSIdentity(ctx context.Context, tx *sql.Tx, owner, id, kind string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind,owner_id) VALUES (?,?,?)
		ON CONFLICT(id) DO UPDATE SET tombstone=0 WHERE owner_id=excluded.owner_id AND kind=excluded.kind`, id, kind, owner)
	return err
}

func (w *Workspace) DeleteDNSPolicy(ctx context.Context, id string, expectedSeq int64) (string, error) {
	var seq int64
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 AND change_seq=? RETURNING change_seq`, expectedSeq).Scan(&seq); err != nil {
			return err
		}
		var rules bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='rule_resource')`).Scan(&rules); err != nil {
			return err
		}
		if rules {
			if _, err := tx.ExecContext(ctx, `DELETE FROM rule_resource WHERE id IN (SELECT id FROM object_identity WHERE owner_id=? AND kind='rule_set')`, id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM dns_policy WHERE id=?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE object_identity SET tombstone=1 WHERE id=? OR owner_id=?`, id, id)
		return err
	})
	return strconv.FormatInt(seq, 10), err
}
