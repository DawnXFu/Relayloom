package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"

	"relayloom/internal/domain/resources"
)

type sealedConfiguration struct {
	resources.Configuration
	Private *resources.ConfigurationSnapshot `json:"private,omitempty"`
}

func (w *Workspace) TargetOwner(ctx context.Context, id string) (string, error) {
	var owner string
	err := w.db.QueryRowContext(ctx, `SELECT owner_id FROM object_identity WHERE id=? AND kind='target' AND tombstone=0`, id).Scan(&owner)
	return owner, err
}

func (w *Workspace) openConfiguration(id string, sealed []byte) (resources.Configuration, error) {
	plain, err := w.OpenPayload(PayloadIdentity{ObjectID: id, Kind: "configuration", Version: 1}, sealed)
	if err != nil {
		return resources.Configuration{}, err
	}
	defer clear(plain)
	var stored sealedConfiguration
	if err := json.Unmarshal(plain, &stored); err != nil {
		return resources.Configuration{}, err
	}
	stored.Configuration.Snapshot = stored.Private
	return stored.Configuration, nil
}

// TargetFormat resolves only the owning configuration and rejects tombstones.
func (w *Workspace) TargetFormat(ctx context.Context, targetID string) (string, error) {
	var id string
	var payload []byte
	err := w.db.QueryRowContext(ctx, `SELECT c.id,c.payload FROM object_identity AS t JOIN configuration AS c ON c.id=t.owner_id
		WHERE t.id=? AND t.kind='target' AND t.tombstone=0`, targetID).Scan(&id, &payload)
	if err != nil {
		return "", err
	}
	cfg, err := w.openConfiguration(id, payload)
	if err != nil {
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
		config, err := w.openConfiguration(id, sealed)
		if err != nil {
			return nil, err
		}
		items = append(items, config)
	}
	return items, rows.Err()
}

func (w *Workspace) SaveConfiguration(ctx context.Context, config resources.Configuration, previous *resources.Configuration) (resources.Configuration, error) {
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
		} else {
			var payload []byte
			if err := tx.QueryRowContext(ctx, `SELECT payload FROM configuration WHERE id=?`, config.ID).Scan(&payload); err != nil {
				return err
			}
			stored, err := w.openConfiguration(config.ID, payload)
			if err != nil {
				return err
			}
			if stored.Revision != previous.Revision {
				return ErrRevisionConflict
			}
		}
		sealed, err := w.sealRoutingValue(config.ID, "configuration", sealedConfiguration{Configuration: config, Private: config.Snapshot})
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
	if config.Snapshot != nil {
		return nil
	}
	var refs []string
	addRef := func(ref resources.Ref) {
		if ref.Kind == "source" || ref.Kind == "node" {
			refs = append(refs, ref.ID)
		}
	}
	for _, ref := range config.Scope {
		addRef(ref)
	}
	for _, group := range config.Groups {
		for _, member := range group.Members {
			addRef(member)
		}
	}
	for _, rule := range config.Routing.Rules {
		addRef(rule.Outbound)
	}
	if config.DNS.Enabled {
		for _, resolver := range config.DNS.Resolvers {
			addRef(resolver.Outbound)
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

func (w *Workspace) sealRoutingValue(id, kind string, value any) ([]byte, error) {
	plain, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	return w.SealPayload(PayloadIdentity{ObjectID: id, Kind: kind, Version: 1}, plain)
}

func (w *Workspace) DeleteConfiguration(ctx context.Context, id string, expectedSeq int64) (string, error) {
	return w.DeleteOwnedObjects(ctx, id, expectedSeq, "configuration")
}
