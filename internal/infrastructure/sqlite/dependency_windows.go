package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"

	"relayloom/internal/domain/resources"
)

type SourceDeletionImpact struct {
	EntryCount       int
	NodeCount        int
	ConfigurationIDs []string
}

func (w *Workspace) WorkspaceCatalog(ctx context.Context) (resources.WorkspaceCatalog, error) {
	catalog := resources.WorkspaceCatalog{
		Identities:  make(map[string]resources.Identity),
		SourceNodes: make(map[string][]string),
	}
	err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		identities, err := readIdentities(ctx, tx)
		if err != nil {
			return err
		}
		catalog.Identities = identities
		for id, identity := range identities {
			if identity.Kind == "proxy_node" && !identity.Missing && identity.Owner != "" {
				catalog.SourceNodes[identity.Owner] = append(catalog.SourceNodes[identity.Owner], id)
			}
		}
		for owner, nodes := range catalog.SourceNodes {
			slices.Sort(nodes)
			catalog.SourceNodes[owner] = nodes
		}
		return nil
	})
	return catalog, err
}

func (w *Workspace) SourceImpact(ctx context.Context, sourceID string) (SourceDeletionImpact, error) {
	var impact SourceDeletionImpact
	err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		identity, err := readIdentity(ctx, tx, sourceID)
		if err != nil {
			return err
		}
		if identity.Missing || identity.Kind != "source" {
			return sql.ErrNoRows
		}
		identities, err := readIdentities(ctx, tx)
		if err != nil {
			return err
		}
		owned := ownershipCascade(identities, sourceID)
		ids := make([]string, 0, len(owned))
		for _, item := range owned {
			ids = append(ids, item.ID)
			switch item.Kind {
			case "source_entry":
				impact.EntryCount++
			case "proxy_node":
				impact.NodeCount++
			}
		}
		refs, err := readReferencingConfigurations(ctx, tx, ids)
		if err != nil {
			return err
		}
		impact.ConfigurationIDs = refs
		return nil
	})
	return impact, err
}

func (w *Workspace) ReferencingConfigurations(ctx context.Context, ids ...string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	var refs []string
	err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		var err error
		refs, err = readReferencingConfigurations(ctx, tx, ids)
		return err
	})
	return refs, err
}

func readReferencingConfigurations(ctx context.Context, tx *sql.Tx, ids []string) ([]string, error) {
	exists, err := dependencyTableExists(ctx, tx, "configuration_reference")
	if err != nil || !exists || len(ids) == 0 {
		return []string{}, err
	}
	selection, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT r.config_id FROM configuration_reference r
		JOIN object_identity o ON o.id=r.config_id
		WHERE o.tombstone=0 AND r.ref_id IN (SELECT value FROM json_each(?))
		ORDER BY r.config_id`, string(selection))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	configs := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		configs = append(configs, id)
	}
	return configs, rows.Err()
}

func ownershipCascade(identities map[string]resources.Identity, roots ...string) []resources.Ref {
	children := make(map[string][]string)
	for id, identity := range identities {
		if identity.Owner != "" && !identity.Missing {
			children[identity.Owner] = append(children[identity.Owner], id)
		}
	}
	var result []resources.Ref
	seen := make(map[string]bool)
	queue := slices.Clone(roots)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		identity, exists := identities[id]
		if !exists || identity.Missing || seen[id] {
			continue
		}
		seen[id] = true
		result = append(result, resources.Ref{Kind: identity.Kind, ID: id})
		queue = append(queue, children[id]...)
	}
	return result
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

// DeleteOwnedObjects removes a confirmed ownership subtree.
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
	owned := ownershipCascade(identities, id)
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
	payloads := []struct{ kind, table, key string }{
		{"source_entry", "source_entry", "id"},
		{"source", "manual_source", "source_id"},
		{"source", "source_graph", "source_id"},
		{"source", "proxy_source", "id"},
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
	if err := removeRevokedGeneration(ctx, tx); err != nil {
		return err
	}
	return removeRevokedSubscriptions(ctx, tx)
}
