package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"

	"relayloom/internal/domain/resources"
)

func (w *Workspace) RuleGraph(ctx context.Context) (resources.RuleGraph, error) {
	graph := resources.RuleGraph{Nodes: make(map[string]resources.RuleNode), Sets: make(map[string]resources.RuleSet), Identities: make(map[string]resources.Identity)}
	err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id,kind,COALESCE(owner_id,''),tombstone FROM object_identity
			WHERE kind IN ('rule_node','rule_set','routing_policy','dns_policy')`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			var identity resources.Identity
			if err := rows.Scan(&id, &identity.Kind, &identity.Owner, &identity.Missing); err != nil {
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
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='rule_resource' AND type='table')`).Scan(&exists); err != nil || !exists {
			return err
		}
		rows, err = tx.QueryContext(ctx, `SELECT r.id,o.kind,r.payload FROM rule_resource r JOIN object_identity o ON r.id=o.id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, kind string
			var sealed []byte
			if err := rows.Scan(&id, &kind, &sealed); err != nil {
				return err
			}
			plain, err := w.OpenPayload(PayloadIdentity{ObjectID: id, Kind: kind, Version: 1}, sealed)
			if err != nil {
				return err
			}
			if kind == "rule_node" {
				var node resources.RuleNode
				err = json.Unmarshal(plain, &node)
				graph.Nodes[id] = node
			} else {
				var set resources.RuleSet
				err = json.Unmarshal(plain, &set)
				graph.Sets[id] = set
			}
			clear(plain)
			if err != nil {
				return err
			}
		}
		return rows.Err()
	})
	return graph, err
}

func (w *Workspace) SaveRuleNode(ctx context.Context, node resources.RuleNode, create bool) (resources.RuleNode, error) {
	err := w.saveRule(ctx, node.ID, "rule_node", "", nil, create, func(seq string) ([]byte, error) {
		node.Revision = seq
		return json.Marshal(node)
	})
	return node, err
}

func (w *Workspace) SaveRuleSet(ctx context.Context, set resources.RuleSet, create bool) (resources.RuleSet, error) {
	err := w.saveRule(ctx, set.ID, "rule_set", set.Owner, set.Members, create, func(seq string) ([]byte, error) {
		set.Revision = seq
		return json.Marshal(set)
	})
	return set, err
}

func (w *Workspace) saveRule(ctx context.Context, id, kind, owner string, members []resources.Ref, create bool, encode func(string) ([]byte, error)) error {
	return inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		var seq int64
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 RETURNING change_seq`).Scan(&seq); err != nil {
			return err
		}
		plain, err := encode(strconv.FormatInt(seq, 10))
		if err != nil {
			return err
		}
		defer clear(plain)
		sealed, err := w.SealPayload(PayloadIdentity{ObjectID: id, Kind: kind, Version: 1}, plain)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS rule_resource (
			id TEXT PRIMARY KEY REFERENCES object_identity(id), payload BLOB NOT NULL
		) STRICT;
		CREATE TABLE IF NOT EXISTS rule_member (
			set_id TEXT NOT NULL REFERENCES rule_resource(id) ON DELETE CASCADE,
			position INTEGER NOT NULL, ref_id TEXT NOT NULL REFERENCES object_identity(id),
			PRIMARY KEY(set_id,position)
		) STRICT;
		CREATE INDEX IF NOT EXISTS rule_member_reference ON rule_member(ref_id);`); err != nil {
			return err
		}
		if create {
			if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind,owner_id) VALUES (?,?,NULLIF(?,''))`, id, kind, owner); err != nil {
				return err
			}
		} else if _, err := tx.ExecContext(ctx, `UPDATE object_identity SET owner_id=NULLIF(?,'') WHERE id=? AND kind=? AND tombstone=0`, owner, id, kind); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO rule_resource VALUES (?,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload`, id, sealed); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM rule_member WHERE set_id=?`, id); err != nil {
			return err
		}
		for position, member := range members {
			if _, err := tx.ExecContext(ctx, `INSERT INTO rule_member VALUES (?,?,?)`, id, position, member.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

func (w *Workspace) DeleteRule(ctx context.Context, id string, expectedSeq int64) (string, error) {
	var seq int64
	err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 AND change_seq=? RETURNING change_seq`, expectedSeq).Scan(&seq); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM rule_resource WHERE id=?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE object_identity SET tombstone=1 WHERE id=?`, id)
		return err
	})
	return strconv.FormatInt(seq, 10), err
}
