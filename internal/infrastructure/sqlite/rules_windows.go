package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"

	"relayloom/internal/domain/resources"
)

func (w *Workspace) RuleGraph(ctx context.Context) (resources.RuleGraph, error) {
	graph := resources.RuleGraph{Sets: make(map[string]resources.RuleSet), Identities: make(map[string]resources.Identity)}
	err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id,kind,tombstone FROM object_identity
   WHERE kind IN ('rule_set','routing_policy','dns_policy')`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			var identity resources.Identity
			if err := rows.Scan(&id, &identity.Kind, &identity.Missing); err != nil {
				rows.Close()
				return err
			}
			graph.Identities[id] = identity
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		exists, err := dependencyTableExists(ctx, tx, "rule_resource")
		if err != nil || !exists {
			return err
		}
		rows, err = tx.QueryContext(ctx, `SELECT r.id,r.payload FROM rule_resource r JOIN object_identity o ON r.id=o.id
   WHERE o.kind='rule_set' AND o.tombstone=0`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var sealed []byte
			if err := rows.Scan(&id, &sealed); err != nil {
				return err
			}
			plain, err := w.OpenPayload(PayloadIdentity{ObjectID: id, Kind: "rule_set", Version: 1}, sealed)
			if err != nil {
				return err
			}
			var set resources.RuleSet
			err = json.Unmarshal(plain, &set)
			clear(plain)
			if err != nil {
				return err
			}
			// A pre-0037 composite has no source kind. Treat its ID as unavailable.
			if set.SourceKind == "" {
				graph.Identities[id] = resources.Identity{Kind: "rule_set", Missing: true}
				continue
			}
			graph.Sets[id] = set
		}
		return rows.Err()
	})
	return graph, err
}

func (w *Workspace) SaveRuleSet(ctx context.Context, set resources.RuleSet, create bool) (resources.RuleSet, error) {
	sets := []resources.RuleSet{set}
	err := w.saveRuleSets(ctx, sets, create)
	return sets[0], err
}

// CreateRuleSets publishes an imported pack selection in a single change.
func (w *Workspace) CreateRuleSets(ctx context.Context, sets []resources.RuleSet) error {
	if len(sets) == 0 {
		return nil
	}
	return w.saveRuleSets(ctx, sets, true)
}

func (w *Workspace) saveRuleSets(ctx context.Context, sets []resources.RuleSet, create bool) error {
	return w.changeTransaction(ctx, func(tx *sql.Tx) error {
		var seq int64
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 RETURNING change_seq`).Scan(&seq); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS rule_resource (
   id TEXT PRIMARY KEY REFERENCES object_identity(id), payload BLOB NOT NULL
  ) STRICT`); err != nil {
			return err
		}
		revision := strconv.FormatInt(seq, 10)
		for i := range sets {
			set := &sets[i]
			set.Revision = revision
			if create {
				if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind) VALUES (?,'rule_set')`, set.ID); err != nil {
					return err
				}
			} else {
				identity, err := readIdentity(ctx, tx, set.ID)
				if err != nil {
					return err
				}
				if identity.Missing || identity.Kind != "rule_set" {
					return sql.ErrNoRows
				}
			}
			plain, err := json.Marshal(set)
			if err != nil {
				return err
			}
			sealed, err := w.SealPayload(PayloadIdentity{ObjectID: set.ID, Kind: "rule_set", Version: 1}, plain)
			clear(plain)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO rule_resource VALUES (?,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload`, set.ID, sealed); err != nil {
				return err
			}
		}
		return nil
	})
}

func (w *Workspace) DeleteRule(ctx context.Context, id string, expectedSeq int64) (string, error) {
	return w.BatchDeleteRules(ctx, []string{id}, expectedSeq)
}
