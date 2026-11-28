package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"

	"relayloom/internal/domain/resources"
)

func (w *Workspace) GroupGraph(ctx context.Context) (resources.GroupGraph, error) {
	graph := resources.GroupGraph{
		Groups: make(map[string]resources.Group), Identities: make(map[string]resources.Identity), SourceNodes: make(map[string][]string),
	}
	err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id,kind,COALESCE(owner_id,''),tombstone FROM object_identity ORDER BY id`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			var identity resources.Identity
			if err := rows.Scan(&id, &identity.Kind, &identity.Owner, &identity.Missing); err != nil {
				rows.Close()
				return err
			}
			graph.Identities[id] = identity
			if identity.Kind == "proxy_node" && !identity.Missing {
				graph.SourceNodes[identity.Owner] = append(graph.SourceNodes[identity.Owner], id)
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='proxy_group' AND type='table')`).Scan(&exists); err != nil || !exists {
			return err
		}
		rows, err = tx.QueryContext(ctx, `SELECT id,payload FROM proxy_group`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var sealed []byte
			if err := rows.Scan(&id, &sealed); err != nil {
				return err
			}
			plain, err := w.OpenPayload(PayloadIdentity{ObjectID: id, Kind: "proxy-group", Version: 1}, sealed)
			if err != nil {
				return err
			}
			var group resources.Group
			err = json.Unmarshal(plain, &group)
			clear(plain)
			if err != nil {
				return err
			}
			graph.Groups[id] = group
		}
		return rows.Err()
	})
	return graph, err
}

func (w *Workspace) SaveGroup(ctx context.Context, group resources.Group, create bool) (resources.Group, error) {
	err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		var seq int64
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 RETURNING change_seq`).Scan(&seq); err != nil {
			return err
		}
		group.Revision = strconv.FormatInt(seq, 10)
		plain, err := json.Marshal(group)
		if err != nil {
			return err
		}
		defer clear(plain)
		sealed, err := w.SealPayload(PayloadIdentity{ObjectID: group.ID, Kind: "proxy-group", Version: 1}, plain)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS proxy_group (
			id TEXT PRIMARY KEY REFERENCES object_identity(id), payload BLOB NOT NULL
		) STRICT;
		CREATE TABLE IF NOT EXISTS proxy_group_member (
			group_id TEXT NOT NULL REFERENCES proxy_group(id) ON DELETE CASCADE,
			position INTEGER NOT NULL, kind TEXT NOT NULL,
			ref_id TEXT REFERENCES object_identity(id), builtin TEXT,
			PRIMARY KEY (group_id, position), CHECK ((ref_id IS NULL) != (builtin IS NULL))
		) STRICT;
		CREATE INDEX IF NOT EXISTS group_member_reference ON proxy_group_member(ref_id);`); err != nil {
			return err
		}
		if create {
			if _, err := tx.ExecContext(ctx, `INSERT INTO object_identity(id,kind,owner_id) VALUES (?, 'proxy_group', NULLIF(?,''))`, group.ID, group.Owner); err != nil {
				return err
			}
		} else if _, err := tx.ExecContext(ctx, `UPDATE object_identity SET owner_id=NULLIF(?,'') WHERE id=? AND kind='proxy_group' AND tombstone=0`, group.Owner, group.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO proxy_group VALUES (?,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload`, group.ID, sealed); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM proxy_group_member WHERE group_id=?`, group.ID); err != nil {
			return err
		}
		for order, member := range group.Members {
			var id, builtin any
			if member.Kind == "builtin" {
				builtin = member.ID
			} else {
				id = member.ID
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO proxy_group_member VALUES (?,?,?,?,?)`, group.ID, order, member.Kind, id, builtin); err != nil {
				return err
			}
		}
		return nil
	})
	return group, err
}

func (w *Workspace) DeleteGroup(ctx context.Context, id string, expectedSeq int64) (string, error) {
	var seq int64
	err := inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `UPDATE workspace_meta SET change_seq=change_seq+1 WHERE id=1 AND change_seq=? RETURNING change_seq`, expectedSeq).Scan(&seq); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM proxy_group WHERE id=?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE object_identity SET tombstone=1 WHERE id=?`, id)
		return err
	})
	return strconv.FormatInt(seq, 10), err
}
