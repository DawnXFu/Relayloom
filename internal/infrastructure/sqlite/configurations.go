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

func (w *ConfigRepo) TargetOwner(ctx context.Context, id string) (string, error) {
	var owner string
	err := w.db.QueryRowContext(ctx, `SELECT owner_id FROM object_identity WHERE id=? AND kind='target' AND tombstone=0`, id).Scan(&owner)
	return owner, notFound(err)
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
func (w *ConfigRepo) TargetFormat(ctx context.Context, targetID string) (string, error) {
	format, _, err := w.TargetDescriptor(ctx, targetID)
	return format, err
}

// TargetDescriptor resolves the target format and owning configuration name.
func (w *ConfigRepo) TargetDescriptor(ctx context.Context, targetID string) (string, string, error) {
	var id string
	var payload []byte
	err := w.db.QueryRowContext(ctx, `SELECT c.id,c.payload FROM object_identity AS t JOIN configuration AS c ON c.id=t.owner_id
		WHERE t.id=? AND t.kind='target' AND t.tombstone=0`, targetID).Scan(&id, &payload)
	if err != nil {
		return "", "", notFound(err)
	}
	cfg, err := w.openConfiguration(id, payload)
	if err != nil {
		return "", "", err
	}
	for _, target := range cfg.Targets {
		if target.ID == targetID {
			return target.Format, cfg.Name, nil
		}
	}
	return "", "", fmt.Errorf("target identity has no definition")
}

func (w *ConfigRepo) Configurations(ctx context.Context) ([]resources.Configuration, error) {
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

// ConfigurationByID reads and decrypts a single configuration by its ID. A
// missing row surfaces as ErrNotFound so callers can distinguish an absent
// configuration from a read or decryption failure.
func (w *ConfigRepo) ConfigurationByID(ctx context.Context, id string) (resources.Configuration, error) {
	var sealed []byte
	if err := w.db.QueryRowContext(ctx, `SELECT payload FROM configuration WHERE id=?`, id).Scan(&sealed); err != nil {
		return resources.Configuration{}, notFound(err)
	}
	return w.openConfiguration(id, sealed)
}

func (w *ConfigRepo) SaveConfiguration(ctx context.Context, config resources.Configuration, previous *resources.Configuration) (resources.Configuration, error) {
	err := w.changeTransaction(ctx, func(tx *sql.Tx) error {
		var seq int64
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 RETURNING change_seq`).Scan(&seq); err != nil {
			return err
		}
		var err error
		config, err = w.saveConfigurationTx(ctx, tx, config, previous, seq)
		return err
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
	var strictRefs []string
	if config.RoutingPolicyRef != "" {
		strictRefs = append(strictRefs, config.RoutingPolicyRef)
	}
	if config.DnsPolicyRef != "" {
		strictRefs = append(strictRefs, config.DnsPolicyRef)
	}
	for _, ref := range strictRefs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO configuration_reference VALUES (?,?) ON CONFLICT DO NOTHING`, config.ID, ref); err != nil {
			return err
		}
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
	for _, preference := range config.ConnectionPreferences {
		refs = append(refs, preference.NodeID, preference.DefinitionID)
	}
	seen := make(map[string]bool, len(refs))
	for _, ref := range refs {
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		if config.Snapshot != nil {
			var known bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM object_identity WHERE id=?)`, ref).Scan(&known); err != nil {
				return err
			}
			if !known {
				continue
			}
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

func (w *ConfigRepo) DeleteConfiguration(ctx context.Context, id string, expectedSeq int64) (string, error) {
	policies, err := w.RoutingPolicies(ctx)
	if err != nil {
		return "", err
	}
	var seq int64
	err = w.changeTransaction(ctx, func(tx *sql.Tx) error {
		if err := advanceConfirmedChange(ctx, tx, expectedSeq, &seq); err != nil {
			return err
		}
		for _, policy := range policies {
			if policy.ConfigID == id || !policy.ExplicitUpstream || policy.Origin == nil ||
				policy.Origin.SourceConfigID != id || len(policy.SubscriptionRules) == 0 {
				continue
			}
			missing := policy
			missing.SubscriptionRules = nil
			missing.UpstreamRevision = ""
			if _, err := w.saveRoutingPolicyTx(ctx, tx, missing, &policy, seq); err != nil {
				return err
			}
		}
		return w.deleteOwnership(ctx, tx, id, "configuration")
	})
	return strconv.FormatInt(seq, 10), err
}
