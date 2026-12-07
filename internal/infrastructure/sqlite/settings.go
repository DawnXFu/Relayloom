package sqlite

import (
	"context"
	"database/sql"
	"errors"
)

const DefaultRefreshMinutes = 24 * 60

// DefaultSubscriptionPort stays in the unassigned 25000-39000 band: above
// common local proxy/dev ports and below both the 40000-49151 range where
// Windows HNS/WSL2 reserves 4096-port NAT blocks and the 49152-65535 ephemeral
// range.
const DefaultSubscriptionPort = 27891

var ErrRevisionConflict = errors.New("workspace revision conflict")

type Settings struct {
	RefreshMinutes   int
	SubscriptionPort int
	Revision         int64
	Runtime          []byte
}

func (w *SettingsRepo) Settings(ctx context.Context) (Settings, error) {
	result := Settings{RefreshMinutes: DefaultRefreshMinutes, SubscriptionPort: DefaultSubscriptionPort}
	err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT change_seq FROM workspace_meta WHERE id=1`).Scan(&result.Revision); err != nil {
			return err
		}
		err := tx.QueryRowContext(ctx, `SELECT refresh_minutes FROM workspace_settings WHERE id=1`).Scan(&result.RefreshMinutes)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		err = tx.QueryRowContext(ctx, `SELECT port FROM delivery_settings WHERE id=1`).Scan(&result.SubscriptionPort)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		return nil
	})
	return result, err
}

func (w *SettingsRepo) UpdateSettings(ctx context.Context, settings Settings) (int64, error) {
	if settings.RefreshMinutes < 15 {
		return 0, errors.New("refresh interval is below 15 minutes")
	}
	if settings.SubscriptionPort != 0 && (settings.SubscriptionPort < 1024 || settings.SubscriptionPort > 65535) {
		return 0, errors.New("invalid subscription port")
	}
	var revision int64
	var runtime []byte
	if settings.Runtime != nil {
		var err error
		runtime, err = w.SealPayload(PayloadIdentity{ObjectID: w.id, Kind: "runtime-settings", Version: 1}, settings.Runtime)
		if err != nil {
			return 0, err
		}
	}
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
		_, err = tx.ExecContext(ctx, `
			INSERT INTO workspace_settings VALUES (1, ?)
			ON CONFLICT(id) DO UPDATE SET refresh_minutes=excluded.refresh_minutes`, settings.RefreshMinutes)
		if err != nil {
			return err
		}
		if settings.SubscriptionPort != 0 {
			if _, err := tx.ExecContext(ctx, `INSERT INTO delivery_settings VALUES (1,?) ON CONFLICT(id) DO UPDATE SET port=excluded.port`, settings.SubscriptionPort); err != nil {
				return err
			}
		}
		if runtime != nil {
			_, err = tx.ExecContext(ctx, `INSERT INTO runtime_settings VALUES (1,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload`, runtime)
			return err
		}
		return nil
	})
	return revision, err
}

func (w *SettingsRepo) RuntimeSettings(ctx context.Context) ([]byte, error) {
	var payload []byte
	err := w.db.QueryRowContext(ctx, `SELECT payload FROM runtime_settings WHERE id=1`).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return w.OpenPayload(PayloadIdentity{ObjectID: w.id, Kind: "runtime-settings", Version: 1}, payload)
}
