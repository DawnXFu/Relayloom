package sqlite

import (
	"context"
	"database/sql"
	"errors"
)

type Subscription struct {
	Token   []byte
	Enabled bool
}

func (w *ConfigRepo) Subscription(ctx context.Context, targetID string) (Subscription, error) {
	var result Subscription
	var sealed []byte
	err := w.db.QueryRowContext(ctx, `SELECT token, enabled FROM target_subscription JOIN object_identity USING(id) WHERE id=? AND tombstone=0`, targetID).Scan(&sealed, &result.Enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	result.Token, err = w.OpenPayload(PayloadIdentity{ObjectID: targetID, Kind: "subscription-token", Version: 1}, sealed)
	return result, err
}

func (w *ConfigRepo) SaveSubscription(ctx context.Context, targetID string, value Subscription, digest []byte) error {
	sealed, err := w.SealPayload(PayloadIdentity{ObjectID: targetID, Kind: "subscription-token", Version: 1}, value.Token)
	if err != nil {
		return err
	}
	return inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM object_identity WHERE id=? AND kind='target' AND tombstone=0)`, targetID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO target_subscription VALUES (?,?,?,?) ON CONFLICT(id) DO UPDATE SET token=excluded.token,digest=excluded.digest,enabled=excluded.enabled`, targetID, sealed, digest, value.Enabled)
		return err
	})
}

func (w *ConfigRepo) SubscriptionTarget(ctx context.Context, digest []byte) (string, error) {
	var id string
	err := w.db.QueryRowContext(ctx, `SELECT id FROM target_subscription JOIN object_identity USING(id) WHERE digest=? AND enabled=1 AND tombstone=0`, digest).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

func removeRevokedSubscriptions(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM target_subscription WHERE id IN (SELECT id FROM object_identity WHERE kind='target' AND tombstone=1)`)
	return err
}
