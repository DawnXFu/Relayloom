package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"relayloom/internal/domain/source"
)

// OrderRepo persists pure presentation order for workspace catalogs
// (such as proxy sources and rule sets) without mutating encrypted payloads
// or triggering artifact invalidation.
type OrderRepo struct {
	*Workspace
}

// SaveDisplayOrder replaces the stored display positions for scope with the
// given ordered IDs (0, 1, 2, ...).
func (w *OrderRepo) SaveDisplayOrder(ctx context.Context, scope string, orderedIDs []string) error {
	if scope == "" {
		return errors.New("display order scope required")
	}
	seen := make(map[string]bool, len(orderedIDs))
	for _, id := range orderedIDs {
		if id == "" || seen[id] {
			return errors.New("invalid or duplicate display order id")
		}
		seen[id] = true
	}
	return inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM display_order WHERE scope=?`, scope); err != nil {
			return err
		}
		for pos, id := range orderedIDs {
			if _, err := tx.ExecContext(ctx, `INSERT INTO display_order(scope, item_id, position) VALUES (?, ?, ?)`, scope, id, pos); err != nil {
				return err
			}
		}
		return nil
	})
}

// ReorderDisplaySubset rewrites only the slot positions occupied by
// subsetOrderedIDs within allIDsInCurrentOrder, preserving the relative slots
// of all other items in scope (e.g. intra-category rule-set reordering).
func (w *OrderRepo) ReorderDisplaySubset(ctx context.Context, scope string, allIDsInCurrentOrder []string, subsetOrderedIDs []string) error {
	if len(subsetOrderedIDs) == 0 {
		return nil
	}
	subsetSet := make(map[string]bool, len(subsetOrderedIDs))
	for _, id := range subsetOrderedIDs {
		if id == "" || subsetSet[id] {
			return errors.New("invalid or duplicate subset id")
		}
		subsetSet[id] = true
	}
	merged := slices.Clone(allIDsInCurrentOrder)
	slots := make([]int, 0, len(subsetOrderedIDs))
	for i, id := range merged {
		if subsetSet[id] {
			slots = append(slots, i)
		}
	}
	if len(slots) != len(subsetOrderedIDs) {
		return ErrNotFound
	}
	for i, slot := range slots {
		merged[slot] = subsetOrderedIDs[i]
	}
	return w.SaveDisplayOrder(ctx, scope, merged)
}

// SaveSourceGraphOrder atomically persists a reordered source_graph payload
// and advances the workspace change sequence so dependent artifacts recompile.
func (w *SourceRepo) SaveSourceGraphOrder(ctx context.Context, sourceID string, graph []byte, identity source.IdentityState) (int64, error) {
	var revision int64
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 RETURNING change_seq`).Scan(&revision); err != nil {
			return err
		}
		return w.writeSourceGraph(ctx, tx, sourceID, graph, identity)
	})
	return revision, err
}
