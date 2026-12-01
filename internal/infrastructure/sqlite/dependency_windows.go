package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"

	"relayloom/internal/domain/resources"
)

// The persisted reference indexes contain only edges. Explicit payload fields
// are maintained by the corresponding save operations in the same transaction.
var dependencyIndexes = []struct{ table, dependent, target string }{
	{"proxy_group_member", "group_id", "ref_id"},
	{"routing_rule_reference", "policy_id", "rule_set_id"},
	{"dns_rule_reference", "policy_id", "rule_set_id"},
	{"configuration_reference", "config_id", "ref_id"},
}

func (w *Workspace) DependencyGraph(ctx context.Context) (resources.DependencyGraph, error) {
	var graph resources.DependencyGraph
	err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		var err error
		graph.Identities, err = readIdentities(ctx, tx)
		if err != nil {
			return err
		}
		for _, index := range dependencyIndexes {
			exists, err := dependencyTableExists(ctx, tx, index.table)
			if err != nil {
				return err
			}
			if !exists {
				continue
			}
			rows, err := tx.QueryContext(ctx, "SELECT "+index.dependent+","+index.target+" FROM "+index.table+" WHERE "+index.target+" IS NOT NULL")
			if err != nil {
				return err
			}
			err = scanReferences(rows, &graph)
			rows.Close()
			if err != nil {
				return err
			}
		}
		return nil
	})
	return graph, err
}

func scanReferences(rows *sql.Rows, graph *resources.DependencyGraph) error {
	for rows.Next() {
		var edge resources.Reference
		if err := rows.Scan(&edge.Dependent, &edge.Target); err != nil {
			return err
		}
		graph.References = append(graph.References, edge)
	}
	return rows.Err()
}

func readIdentities(ctx context.Context, tx *sql.Tx) (map[string]resources.Identity, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,kind,COALESCE(owner_id,''),tombstone FROM object_identity`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	identities := make(map[string]resources.Identity)
	for rows.Next() {
		var id string
		var identity resources.Identity
		if err := rows.Scan(&id, &identity.Kind, &identity.Owner, &identity.Missing); err != nil {
			return nil, err
		}
		identities[id] = identity
	}
	return identities, rows.Err()
}

func dependencyTableExists(ctx context.Context, tx *sql.Tx, table string) (bool, error) {
	var exists bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name=? AND type='table')`, table).Scan(&exists)
	return exists, err
}

// DeleteOwnedObjects removes a confirmed ownership subtree. Incoming references
// continue to point to tombstones and never participate in the delete.
func (w *Workspace) DeleteOwnedObjects(ctx context.Context, id string, expectedSeq int64, kinds ...string) (string, error) {
	var seq int64
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		if err := advanceConfirmedChange(ctx, tx, expectedSeq, &seq); err != nil {
			return err
		}
		return w.deleteOwnership(ctx, tx, id, kinds...)
	})
	return strconv.FormatInt(seq, 10), err
}

// BatchDeleteRules removes selected rule sets in one transaction and preserves incoming references.
func (w *Workspace) BatchDeleteRules(ctx context.Context, ids []string, expectedSeq int64) (string, error) {
	if len(ids) == 0 {
		return "", sql.ErrNoRows
	}
	var seq int64
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		if err := advanceConfirmedChange(ctx, tx, expectedSeq, &seq); err != nil {
			return err
		}
		for _, id := range ids {
			identity, err := readIdentity(ctx, tx, id)
			if err != nil {
				return err
			}
			if identity.Missing || identity.Kind != "rule_set" {
				return sql.ErrNoRows
			}
			if err := w.recordTombstoneLabel(ctx, tx, id, "rule_set", w.ruleResourceName(ctx, tx, id)); err != nil {
				return err
			}
		}
		selection, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		exists, err := dependencyTableExists(ctx, tx, "rule_resource")
		if err != nil {
			return err
		}
		if exists {
			if _, err := tx.ExecContext(ctx, `DELETE FROM rule_resource WHERE id IN (SELECT value FROM json_each(?))`, string(selection)); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE object_identity SET tombstone=1 WHERE id IN (SELECT value FROM json_each(?))`, string(selection))
		return err
	})
	return strconv.FormatInt(seq, 10), err
}

func readIdentity(ctx context.Context, tx *sql.Tx, id string) (resources.Identity, error) {
	var identity resources.Identity
	err := tx.QueryRowContext(ctx, `SELECT kind,COALESCE(owner_id,''),tombstone FROM object_identity WHERE id=?`, id).
		Scan(&identity.Kind, &identity.Owner, &identity.Missing)
	return identity, err
}

func advanceConfirmedChange(ctx context.Context, tx *sql.Tx, expectedSeq int64, seq *int64) error {
	return tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1
		WHERE id=1 AND change_seq=? RETURNING change_seq`, expectedSeq).Scan(seq)
}

func (w *Workspace) deleteOwnership(ctx context.Context, tx *sql.Tx, id string, kinds ...string) error {
	identities, err := readIdentities(ctx, tx)
	if err != nil {
		return err
	}
	root := identities[id]
	if root.Missing || !slices.Contains(kinds, root.Kind) {
		return sql.ErrNoRows
	}
	owned := (resources.DependencyGraph{Identities: identities}).OwnershipCascade(id)
	if err := w.recordOwnedTombstones(ctx, tx, identities, owned); err != nil {
		return err
	}
	ids := make([]string, 0, len(owned))
	ownedKinds := make(map[string]bool)
	for _, item := range owned {
		ids = append(ids, item.ID)
		ownedKinds[item.Kind] = true
	}
	selection, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	// Entries and graph payloads reference the source row. Reference index
	// rows belong to their dependent payload and are removed by foreign keys.
	payloads := []struct{ kind, table, key string }{
		{"source_entry", "source_entry", "id"},
		{"source", "manual_source", "source_id"},
		{"source", "source_graph", "source_id"},
		{"source", "proxy_source", "id"},
		{"rule_set", "rule_resource", "id"},
		{"routing_policy", "routing_policy", "id"},
		{"dns_policy", "dns_policy", "id"},
		{"proxy_group", "proxy_group", "id"},
		{"configuration", "configuration", "id"},
	}
	for _, row := range payloads {
		if !ownedKinds[row.kind] {
			continue
		}
		exists, err := dependencyTableExists(ctx, tx, row.table)
		if err != nil {
			return err
		}
		if exists {
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+row.table+" WHERE "+row.key+" IN (SELECT value FROM json_each(?))", string(selection)); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE object_identity SET tombstone=1 WHERE id IN (SELECT value FROM json_each(?))`, string(selection)); err != nil {
		return err
	}
	if !ownedKinds["target"] {
		return nil
	}
	if err := removeRevokedGeneration(ctx, tx); err != nil {
		return err
	}
	return removeRevokedSubscriptions(ctx, tx)
}
