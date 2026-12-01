package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

// TombstoneLabel is the display name kept for an object after it was deleted.
// Labels live outside the payload tables so they survive the cascade and can
// be shown in place of a raw identifier in the user interface.
type TombstoneLabel struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"name"`
}

const tombstoneLabelPayloadKind = "tombstone_label"

func (w *Workspace) ensureTombstoneLabels(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS tombstone_label (
		id TEXT PRIMARY KEY REFERENCES object_identity(id), payload BLOB NOT NULL
	) STRICT`)
	return err
}

// recordTombstoneLabel stores the user-facing name for a deleted object. It is
// best-effort: a label must never block the actual deletion.
func (w *Workspace) recordTombstoneLabel(ctx context.Context, tx *sql.Tx, id, kind, name string) error {
	name = strings.TrimSpace(name)
	if id == "" || kind == "" || name == "" {
		return nil
	}
	plain, err := json.Marshal(struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	}{Kind: kind, Name: name})
	if err != nil {
		return err
	}
	defer clear(plain)
	sealed, err := w.SealPayload(PayloadIdentity{ObjectID: id, Kind: tombstoneLabelPayloadKind, Version: 1}, plain)
	if err != nil {
		return err
	}
	if err := w.ensureTombstoneLabels(ctx, tx); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO tombstone_label VALUES (?,?)
		ON CONFLICT(id) DO UPDATE SET payload=excluded.payload`, id, sealed)
	return err
}

// recordOwnedTombstones captures display names before any payload row is
// removed. It reads payloads directly from the transaction because the
// workspace keeps a single SQLite connection.
func (w *Workspace) recordOwnedTombstones(ctx context.Context, tx *sql.Tx, identities map[string]resources.Identity, owned []resources.Ref) error {
	graphs := make(map[string]source.Reconciliation)
	for _, ref := range owned {
		var name string
		switch ref.Kind {
		case "rule_set":
			name = w.ruleResourceName(ctx, tx, ref.ID)
		case "routing_policy":
			name = w.sealedPayloadName(ctx, tx, "routing_policy", ref.ID, "routing-policy")
		case "dns_policy":
			name = w.sealedPayloadName(ctx, tx, "dns_policy", ref.ID, "dns-policy")
		case "proxy_group":
			name = w.sealedPayloadName(ctx, tx, "proxy_group", ref.ID, "proxy-group")
		case "configuration":
			name = w.sealedPayloadName(ctx, tx, "configuration", ref.ID, "configuration")
		case "source":
			name = w.sourceName(ctx, tx, ref.ID)
		case "proxy_node":
			name = w.proxyNodeName(ctx, tx, identities, graphs, ref.ID)
		default:
			continue
		}
		if err := w.recordTombstoneLabel(ctx, tx, ref.ID, ref.Kind, name); err != nil {
			return err
		}
	}
	return nil
}

func (w *Workspace) ruleResourceName(ctx context.Context, tx *sql.Tx, id string) string {
	exists, err := dependencyTableExists(ctx, tx, "rule_resource")
	if err != nil || !exists {
		return ""
	}
	var sealed []byte
	if err := tx.QueryRowContext(ctx, `SELECT payload FROM rule_resource WHERE id=?`, id).Scan(&sealed); err != nil {
		return ""
	}
	plain, err := w.OpenPayload(PayloadIdentity{ObjectID: id, Kind: "rule_set", Version: 1}, sealed)
	if err != nil {
		return ""
	}
	defer clear(plain)
	var value struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(plain, &value) != nil {
		return ""
	}
	return value.Name
}

func (w *Workspace) sealedPayloadName(ctx context.Context, tx *sql.Tx, table, id, payloadKind string) string {
	exists, err := dependencyTableExists(ctx, tx, table)
	if err != nil || !exists {
		return ""
	}
	var sealed []byte
	if err := tx.QueryRowContext(ctx, "SELECT payload FROM "+table+" WHERE id=?", id).Scan(&sealed); err != nil {
		return ""
	}
	plain, err := w.OpenPayload(PayloadIdentity{ObjectID: id, Kind: payloadKind, Version: 1}, sealed)
	if err != nil {
		return ""
	}
	defer clear(plain)
	var value struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(plain, &value) != nil {
		return ""
	}
	return value.Name
}

func (w *Workspace) sourceName(ctx context.Context, tx *sql.Tx, id string) string {
	exists, err := dependencyTableExists(ctx, tx, "proxy_source")
	if err != nil || !exists {
		return ""
	}
	var sealed []byte
	if err := tx.QueryRowContext(ctx, `SELECT name_payload FROM proxy_source WHERE id=?`, id).Scan(&sealed); err != nil {
		return ""
	}
	plain, err := w.OpenPayload(PayloadIdentity{ObjectID: id, Kind: "source-name", Version: 1}, sealed)
	if err != nil {
		return ""
	}
	defer clear(plain)
	return string(plain)
}

func (w *Workspace) proxyNodeName(ctx context.Context, tx *sql.Tx, identities map[string]resources.Identity, graphs map[string]source.Reconciliation, id string) string {
	sourceID := identities[id].Owner
	if sourceID == "" {
		return ""
	}
	graph, cached := graphs[sourceID]
	if !cached {
		exists, err := dependencyTableExists(ctx, tx, "source_graph")
		if err != nil || !exists {
			return ""
		}
		var sealed []byte
		if err := tx.QueryRowContext(ctx, `SELECT graph_payload FROM source_graph WHERE source_id=?`, sourceID).Scan(&sealed); err != nil {
			return ""
		}
		plain, err := w.OpenPayload(PayloadIdentity{ObjectID: sourceID, Kind: "source-graph", Version: 1}, sealed)
		if err != nil {
			return ""
		}
		err = json.Unmarshal(plain, &graph)
		clear(plain)
		if err != nil {
			return ""
		}
		graphs[sourceID] = graph
	}
	for _, node := range graph.State.Nodes {
		if node.ID != id {
			continue
		}
		for _, name := range node.Names {
			if name = strings.TrimSpace(name); name != "" {
				return name
			}
		}
	}
	return ""
}

// TombstoneLabels returns every saved label sorted by object id. A workspace
// created before the label table existed simply returns an empty list.
func (w *Workspace) TombstoneLabels(ctx context.Context) ([]TombstoneLabel, error) {
	labels := make([]TombstoneLabel, 0)
	err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		exists, err := dependencyTableExists(ctx, tx, "tombstone_label")
		if err != nil || !exists {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT l.id,o.kind,l.payload FROM tombstone_label l
			JOIN object_identity o ON l.id=o.id
   WHERE o.kind IN ('rule_set','routing_policy','dns_policy','proxy_group','configuration','source','proxy_node') ORDER BY l.id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, identityKind string
			var sealed []byte
			if err := rows.Scan(&id, &identityKind, &sealed); err != nil {
				return err
			}
			plain, err := w.OpenPayload(PayloadIdentity{ObjectID: id, Kind: tombstoneLabelPayloadKind, Version: 1}, sealed)
			if err != nil {
				return err
			}
			var value struct {
				Kind string `json:"kind"`
				Name string `json:"name"`
			}
			err = json.Unmarshal(plain, &value)
			clear(plain)
			if err != nil {
				return err
			}
			if value.Kind == "" {
				value.Kind = identityKind
			}
			labels = append(labels, TombstoneLabel{ID: id, Kind: value.Kind, Name: value.Name})
		}
		return rows.Err()
	})
	return labels, err
}
