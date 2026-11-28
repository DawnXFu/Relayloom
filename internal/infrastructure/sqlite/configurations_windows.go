package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"

	"relayloom/internal/domain/resources"
)

// TargetFormat resolves only the owning configuration and rejects tombstones.
func (w *Workspace) TargetFormat(ctx context.Context, targetID string) (string, error) {
	var id string
	var payload []byte
	err := w.db.QueryRowContext(ctx, `SELECT c.id,c.payload FROM object_identity AS t JOIN configuration AS c ON c.id=t.owner_id
		WHERE t.id=? AND t.kind='target' AND t.tombstone=0`, targetID).Scan(&id, &payload)
	if err != nil {
		return "", err
	}
	plain, err := w.OpenPayload(PayloadIdentity{ObjectID: id, Kind: "configuration", Version: 1}, payload)
	if err != nil {
		return "", err
	}
	defer clear(plain)
	var cfg resources.Configuration
	if err := json.Unmarshal(plain, &cfg); err != nil {
		return "", err
	}
	for _, target := range cfg.Targets {
		if target.ID == targetID {
			return target.Format, nil
		}
	}
	return "", fmt.Errorf("target identity has no definition")
}

func (w *Workspace) Configurations(ctx context.Context) ([]resources.Configuration, error) {
	var exists bool
	if err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='configuration')`).Scan(&exists); err != nil || !exists {
		return nil, err
	}
	rows, err := w.db.QueryContext(ctx, `SELECT id,payload FROM configuration ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]resources.Configuration, 0)
	for rows.Next() {
		var id string
		var sealed []byte
		if err := rows.Scan(&id, &sealed); err != nil {
			return nil, err
		}
		plain, err := w.OpenPayload(PayloadIdentity{ObjectID: id, Kind: "configuration", Version: 1}, sealed)
		if err != nil {
			return nil, err
		}
		var config resources.Configuration
		err = json.Unmarshal(plain, &config)
		clear(plain)
		if err != nil {
			return nil, err
		}
		items = append(items, config)
	}
	return items, rows.Err()
}

func (w *Workspace) SaveConfiguration(ctx context.Context, config resources.Configuration, previous *resources.Configuration, groups []resources.Group) (resources.Configuration, error) {
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		var seq int64
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 RETURNING change_seq`).Scan(&seq); err != nil {
			return err
		}
		config.Revision = strconv.FormatInt(seq, 10)
		if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS configuration (
			id TEXT PRIMARY KEY REFERENCES object_identity(id), payload BLOB NOT NULL
		) STRICT;
		CREATE TABLE IF NOT EXISTS configuration_reference (
			config_id TEXT NOT NULL REFERENCES configuration(id) ON DELETE CASCADE,
			ref_id TEXT NOT NULL REFERENCES object_identity(id), PRIMARY KEY(config_id,ref_id)
		) STRICT;
		CREATE INDEX IF NOT EXISTS configuration_reference_target ON configuration_reference(ref_id);`); err != nil {
			return err
		}
		if previous == nil {
			if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind) VALUES (?,'configuration')`, config.ID); err != nil {
				return err
			}
		}
		for _, group := range groups {
			if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind,owner_id) VALUES (?,'proxy_group',?)`, group.ID, config.ID); err != nil {
				return err
			}
		}
		for _, group := range groups {
			group.Revision = config.Revision
			if err := w.writeGroup(ctx, tx, group); err != nil {
				return err
			}
		}
		sealed, err := w.sealRoutingValue(config.ID, "configuration", config)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO configuration VALUES (?,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload`, config.ID, sealed); err != nil {
			return err
		}
		if err := w.saveTargetIdentities(ctx, tx, config); err != nil {
			return err
		}
		if err := removeRevokedGeneration(ctx, tx); err != nil {
			return err
		}
		if err := removeRevokedSubscriptions(ctx, tx); err != nil {
			return err
		}
		return w.saveConfigurationReferences(ctx, tx, config)
	})
	return config, err
}

func (w *Workspace) saveTargetIdentities(ctx context.Context, tx *sql.Tx, config resources.Configuration) error {
	if _, err := tx.ExecContext(ctx, `UPDATE object_identity SET tombstone=1 WHERE owner_id=? AND kind='target'`, config.ID); err != nil {
		return err
	}
	for _, target := range config.Targets {
		if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind,owner_id) VALUES (?,'target',?)
			ON CONFLICT(id) DO UPDATE SET tombstone=0 WHERE owner_id=excluded.owner_id AND kind='target'`, target.ID, config.ID); err != nil {
			return err
		}
	}
	return nil
}

func (w *Workspace) saveConfigurationReferences(ctx context.Context, tx *sql.Tx, config resources.Configuration) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM configuration_reference WHERE config_id=?`, config.ID); err != nil {
		return err
	}
	refs := []string{config.RoutingPolicyID, config.DNSPolicyID}
	for _, ref := range config.Scope {
		refs = append(refs, ref.ID)
	}
	for _, binding := range append(append([]resources.Binding(nil), config.RoutingBindings...), config.DNSBindings...) {
		refs = append(refs, binding.RequirementID)
		if binding.Outbound.Kind != "builtin" {
			refs = append(refs, binding.Outbound.ID)
		}
	}
	for _, preference := range config.ConnectionPreferences {
		refs = append(refs, preference.NodeID, preference.DefinitionID)
	}
	for _, ref := range refs {
		if ref == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO configuration_reference VALUES (?,?) ON CONFLICT DO NOTHING`, config.ID, ref); err != nil {
			return err
		}
	}
	return nil
}

func (w *Workspace) DeleteConfiguration(ctx context.Context, id string, expectedSeq int64) (string, error) {
	var seq int64
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 AND change_seq=? RETURNING change_seq`, expectedSeq).Scan(&seq); err != nil {
			return err
		}
		var groups bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='proxy_group')`).Scan(&groups); err != nil {
			return err
		}
		if groups {
			if _, err := tx.ExecContext(ctx, `DELETE FROM proxy_group WHERE id IN (SELECT id FROM object_identity WHERE owner_id=? AND kind='proxy_group')`, id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM configuration WHERE id=?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE object_identity SET tombstone=1 WHERE id=? OR owner_id=?`, id, id); err != nil {
			return err
		}
		if err := removeRevokedGeneration(ctx, tx); err != nil {
			return err
		}
		return removeRevokedSubscriptions(ctx, tx)
	})
	return strconv.FormatInt(seq, 10), err
}

func (w *Workspace) ConfigurationDependents(ctx context.Context, id string) ([]string, error) {
	ids := []string{}
	var exists bool
	if err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='configuration_reference' AND type='table')`).Scan(&exists); err != nil || !exists {
		return ids, err
	}
	rows, err := w.db.QueryContext(ctx, `SELECT config_id FROM configuration_reference WHERE ref_id=? ORDER BY config_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var configID string
		if err := rows.Scan(&configID); err != nil {
			return nil, err
		}
		ids = append(ids, configID)
	}
	return ids, rows.Err()
}
