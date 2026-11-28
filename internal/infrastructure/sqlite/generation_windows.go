package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"relayloom/internal/application/generation"
)

func (w *Workspace) GenerationState(ctx context.Context, targetID string) (generation.State, error) {
	var state generation.State
	var exists bool
	if err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='target_generation')`).Scan(&exists); err != nil || !exists {
		return state, err
	}
	var payload []byte
	err := w.db.QueryRowContext(ctx, `SELECT state_payload FROM target_generation JOIN object_identity USING(id) WHERE id=? AND tombstone=0`, targetID).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	plain, err := w.OpenPayload(PayloadIdentity{ObjectID: targetID, Kind: "target-generation", Version: 1}, payload)
	if err != nil {
		return state, err
	}
	defer clear(plain)
	return generation.DecodeState(plain)
}

func (w *Workspace) SaveGeneration(ctx context.Context, targetID string, state generation.State) error {
	payload, err := w.sealRoutingValue(targetID, "target-generation", state)
	if err != nil {
		return err
	}
	return inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		var eligible bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM object_identity,workspace_meta WHERE object_identity.id=? AND kind='target' AND tombstone=0 AND workspace_meta.id=1 AND change_seq=?)`, targetID, state.Sequence).Scan(&eligible)
		if err != nil {
			return err
		}
		if !eligible {
			return ErrRevisionConflict
		}
		if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS target_generation (id TEXT PRIMARY KEY REFERENCES object_identity(id), state_payload BLOB NOT NULL) STRICT`); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO target_generation VALUES (?,?) ON CONFLICT(id) DO UPDATE SET state_payload=excluded.state_payload`, targetID, payload)
		return err
	})
}

func removeRevokedGeneration(ctx context.Context, tx *sql.Tx) error {
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='target_generation')`).Scan(&exists); err != nil || !exists {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM target_generation WHERE id IN (SELECT id FROM object_identity WHERE kind='target' AND tombstone=1)`)
	return err
}
