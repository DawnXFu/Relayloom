package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"relayloom/internal/application/generation"
)

type GenerationPlan struct {
	DesiredEpoch, AppliedEpoch, ObservedSeq int64
	DependencyHash                          string
	FirstDirtyAt, LastDirtyAt               int64
}

const createGenerationSchedule = `CREATE TABLE IF NOT EXISTS generation_schedule (
	id TEXT PRIMARY KEY REFERENCES object_identity(id),
	desired_epoch INTEGER NOT NULL, applied_epoch INTEGER NOT NULL,
	observed_seq INTEGER NOT NULL, dependency_hash TEXT NOT NULL,
	first_dirty_at INTEGER NOT NULL, last_dirty_at INTEGER NOT NULL
) STRICT`

func (w *Workspace) ReadGenerationPlan(ctx context.Context, targetID string) (GenerationPlan, error) {
	var plan GenerationPlan
	var exists bool
	if err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='generation_schedule')`).Scan(&exists); err != nil || !exists {
		return plan, err
	}
	err := scanGenerationPlan(w.db.QueryRowContext(ctx, `SELECT desired_epoch,applied_epoch,observed_seq,dependency_hash,first_dirty_at,last_dirty_at
		FROM generation_schedule JOIN object_identity USING(id) WHERE id=? AND tombstone=0`, targetID), &plan)
	if errors.Is(err, sql.ErrNoRows) {
		return plan, nil
	}
	return plan, err
}

func scanGenerationPlan(row *sql.Row, plan *GenerationPlan) error {
	return row.Scan(&plan.DesiredEpoch, &plan.AppliedEpoch, &plan.ObservedSeq, &plan.DependencyHash, &plan.FirstDirtyAt, &plan.LastDirtyAt)
}

func (w *Workspace) PlanGeneration(ctx context.Context, targetID string, sequence int64, hash string, now int64) (GenerationPlan, error) {
	var plan GenerationPlan
	err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		var eligible bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM object_identity,workspace_meta
			WHERE object_identity.id=? AND kind='target' AND tombstone=0 AND workspace_meta.id=1 AND change_seq=?)`,
			targetID, sequence).Scan(&eligible); err != nil {
			return err
		}
		if !eligible {
			return ErrRevisionConflict
		}
		if _, err := tx.ExecContext(ctx, createGenerationSchedule); err != nil {
			return err
		}
		return scanGenerationPlan(tx.QueryRowContext(ctx, `
			INSERT INTO generation_schedule VALUES (?,1,0,?,?,?,?)
			ON CONFLICT(id) DO UPDATE SET
				observed_seq=excluded.observed_seq,
				desired_epoch=desired_epoch+(dependency_hash<>excluded.dependency_hash),
				first_dirty_at=CASE WHEN dependency_hash<>excluded.dependency_hash AND desired_epoch=applied_epoch THEN excluded.first_dirty_at ELSE first_dirty_at END,
				last_dirty_at=CASE WHEN dependency_hash<>excluded.dependency_hash THEN excluded.last_dirty_at ELSE last_dirty_at END,
				dependency_hash=excluded.dependency_hash
			RETURNING desired_epoch,applied_epoch,observed_seq,dependency_hash,first_dirty_at,last_dirty_at
		`, targetID, sequence, hash, now, now), &plan)
	})
	return plan, err
}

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

func (w *Workspace) SaveGeneration(ctx context.Context, targetID string, plan GenerationPlan, state generation.State) error {
	if len(state.Artifact) > generation.MaxArtifactBytes {
		return errors.New("artifact exceeds size limit")
	}
	payload, err := w.sealRoutingValue(targetID, "target-generation", state)
	if err != nil {
		return err
	}
	return inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE generation_schedule SET applied_epoch=desired_epoch
			WHERE id=? AND desired_epoch=? AND dependency_hash=? AND applied_epoch<desired_epoch
			AND observed_seq=(SELECT change_seq FROM workspace_meta WHERE id=1)
			AND EXISTS(SELECT 1 FROM object_identity WHERE id=? AND kind='target' AND tombstone=0)`,
			targetID, plan.DesiredEpoch, plan.DependencyHash, targetID)
		if err != nil {
			return err
		}
		if updated, err := result.RowsAffected(); err != nil || updated != 1 {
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
	for _, table := range []string{"generation_schedule", "target_generation"} {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name=?)`, table).Scan(&exists); err != nil {
			return err
		}
		if exists {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE id IN (SELECT id FROM object_identity WHERE kind='target' AND tombstone=1)`); err != nil {
				return err
			}
		}
	}
	return nil
}
