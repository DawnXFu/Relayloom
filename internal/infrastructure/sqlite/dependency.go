package sqlite

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"

	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

type SourceDeletionImpact struct {
	EntryCount       int
	NodeCount        int
	ConfigurationIDs []string
}

func (w *GenerationRepo) WorkspaceCatalog(ctx context.Context) (resources.WorkspaceCatalog, error) {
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
			rank := sourceNodeOrder(ctx, w.Workspace, tx, owner)
			slices.SortFunc(nodes, func(a, b string) int {
				ra, oka := rank[a]
				rb, okb := rank[b]
				if oka && okb {
					return cmp.Compare(ra, rb)
				}
				if oka != okb {
					if oka {
						return -1
					}
					return 1
				}
				return cmp.Compare(a, b)
			})
			catalog.SourceNodes[owner] = nodes
		}
		return nil
	})
	return catalog, err
}

func sourceNodeOrder(ctx context.Context, w *Workspace, tx *sql.Tx, sourceID string) map[string]int {
	var sealed []byte
	if err := tx.QueryRowContext(ctx, `SELECT graph_payload FROM source_graph WHERE source_id=?`, sourceID).Scan(&sealed); err != nil {
		return nil
	}
	plain, err := w.OpenPayload(PayloadIdentity{ObjectID: sourceID, Kind: "source-graph", Version: 1}, sealed)
	if err != nil {
		return nil
	}
	defer clear(plain)
	var graph source.Reconciliation
	if err := json.Unmarshal(plain, &graph); err != nil {
		return nil
	}
	rank := make(map[string]int, len(graph.Links))
	for _, link := range graph.Links {
		if link.NodeID != "" {
			if _, exists := rank[link.NodeID]; !exists {
				rank[link.NodeID] = len(rank)
			}
		}
	}
	return rank
}

func (w *GenerationRepo) SourceImpact(ctx context.Context, sourceID string) (SourceDeletionImpact, error) {
	var impact SourceDeletionImpact
	err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		identity, err := readIdentity(ctx, tx, sourceID)
		if err != nil {
			return err
		}
		if identity.Missing || identity.Kind != "source" {
			return ErrNotFound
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

func (w *GenerationRepo) ReferencingConfigurations(ctx context.Context, ids ...string) ([]string, error) {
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
	if len(ids) == 0 {
		return []string{}, nil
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

// DeleteOwnedObjects removes a confirmed ownership subtree.
func (w *GenerationRepo) DeleteOwnedObjects(ctx context.Context, id string, expectedSeq int64, kinds ...string) (string, error) {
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

// advanceConfirmedChange claims the next change sequence for a confirmed
// operation. A stale expectation leaves the row untouched and reports
// ErrNotFound, the sentinel every caller treats as a stale confirmation.
func advanceConfirmedChange(ctx context.Context, tx *sql.Tx, expectedSeq int64, seq *int64) error {
	err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1
		WHERE id=1 AND change_seq=? RETURNING change_seq`, expectedSeq).Scan(seq)
	return notFound(err)
}

func (w *Workspace) deleteOwnership(ctx context.Context, tx *sql.Tx, id string, kinds ...string) error {
	identities, err := readIdentities(ctx, tx)
	if err != nil {
		return err
	}
	root := identities[id]
	if root.Missing || !slices.Contains(kinds, root.Kind) {
		return ErrNotFound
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
		{"routing_policy", "routing_policy", "id"},
		{"dns_policy", "dns_policy", "id"},
		{"configuration", "configuration", "id"},
	}
	for _, row := range payloads {
		if !ownedKinds[row.kind] {
			continue
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+row.table+" WHERE "+row.key+" IN (SELECT value FROM json_each(?))", string(selection)); err != nil {
			return err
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
