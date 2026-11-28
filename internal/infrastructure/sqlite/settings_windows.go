package sqlite

import (
	"context"
	"database/sql"
	"errors"
)

const DefaultRefreshMinutes = 24 * 60

var ErrRevisionConflict = errors.New("workspace revision conflict")

type Settings struct {
	RefreshMinutes int
	Revision       int64
}

func (w *Workspace) Settings(ctx context.Context) (Settings, error) {
	result := Settings{RefreshMinutes: DefaultRefreshMinutes}
	err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT change_seq FROM workspace_meta WHERE id=1`).Scan(&result.Revision); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='workspace_settings' AND type='table')`).Scan(&exists); err != nil {
			return err
		}
		if exists {
			err := tx.QueryRowContext(ctx, `SELECT refresh_minutes FROM workspace_settings WHERE id=1`).Scan(&result.RefreshMinutes)
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		return nil
	})
	return result, err
}

func (w *Workspace) UpdateSettings(ctx context.Context, settings Settings) (int64, error) {
	if settings.RefreshMinutes < 15 {
		return 0, errors.New("refresh interval is below 15 minutes")
	}
	var revision int64
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `
			UPDATE workspace_meta SET change_seq=change_seq+1
			WHERE id=1 AND change_seq=? RETURNING change_seq`, settings.Revision).Scan(&revision)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrRevisionConflict
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			CREATE TABLE IF NOT EXISTS workspace_settings (
				id INTEGER PRIMARY KEY CHECK (id=1),
				refresh_minutes INTEGER NOT NULL CHECK (refresh_minutes>=15)
			) STRICT`); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO workspace_settings VALUES (1, ?)
			ON CONFLICT(id) DO UPDATE SET refresh_minutes=excluded.refresh_minutes`, settings.RefreshMinutes)
		return err
	})
	return revision, err
}
