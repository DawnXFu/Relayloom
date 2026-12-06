package sqlite

import (
	"context"
	"database/sql"
	"fmt"
)

// schemaDDL is the single definition of the version-4 workspace schema.
// Every table and index is created here, once, when a workspace is created or
// opened, so read and write paths never have to probe sqlite_schema or create
// tables lazily mid-transaction.
const schemaDDL = `
CREATE TABLE IF NOT EXISTS workspace_meta (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	workspace_id TEXT NOT NULL UNIQUE,
	wrapped_key BLOB NOT NULL,
	change_seq INTEGER NOT NULL DEFAULT 0 CHECK (change_seq >= 0)
) STRICT;
CREATE TABLE IF NOT EXISTS object_identity (
	id TEXT PRIMARY KEY,
	kind TEXT NOT NULL,
	owner_id TEXT REFERENCES object_identity(id),
	tombstone INTEGER NOT NULL DEFAULT 0 CHECK (tombstone IN (0, 1)),
	name_redacted TEXT
) STRICT;
CREATE TABLE IF NOT EXISTS rule_set (
	id TEXT PRIMARY KEY REFERENCES object_identity(id), payload BLOB NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS routing_policy (
	id TEXT PRIMARY KEY REFERENCES object_identity(id), payload BLOB NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS dns_policy (
	id TEXT PRIMARY KEY REFERENCES object_identity(id), payload BLOB NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS configuration (
	id TEXT PRIMARY KEY REFERENCES object_identity(id), payload BLOB NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS configuration_reference (
	config_id TEXT NOT NULL REFERENCES configuration(id) ON DELETE CASCADE,
	ref_id TEXT NOT NULL REFERENCES object_identity(id), PRIMARY KEY(config_id,ref_id)
) STRICT;
CREATE INDEX IF NOT EXISTS configuration_reference_target ON configuration_reference(ref_id);
CREATE TABLE IF NOT EXISTS proxy_source (
	id TEXT PRIMARY KEY REFERENCES object_identity(id),
	name_payload BLOB NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS source_entry (
	id TEXT PRIMARY KEY REFERENCES object_identity(id),
	source_id TEXT NOT NULL REFERENCES proxy_source(id),
	input_kind TEXT NOT NULL CHECK(input_kind IN ('url','file','text')),
	input_payload BLOB NOT NULL,
	imported_at TEXT NOT NULL
) STRICT;
CREATE INDEX IF NOT EXISTS source_entry_source ON source_entry(source_id);
CREATE TABLE IF NOT EXISTS manual_source (
	source_id TEXT PRIMARY KEY REFERENCES proxy_source(id)
) STRICT;
CREATE TABLE IF NOT EXISTS source_graph (
	source_id TEXT PRIMARY KEY REFERENCES proxy_source(id), graph_payload BLOB NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS target_subscription (
	id TEXT PRIMARY KEY REFERENCES object_identity(id), token BLOB NOT NULL, digest BLOB NOT NULL UNIQUE, enabled INTEGER NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS generation_schedule (
	id TEXT PRIMARY KEY REFERENCES object_identity(id),
	desired_epoch INTEGER NOT NULL, applied_epoch INTEGER NOT NULL,
	observed_seq INTEGER NOT NULL, dependency_hash TEXT NOT NULL,
	first_dirty_at INTEGER NOT NULL, last_dirty_at INTEGER NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS target_generation (
	id TEXT PRIMARY KEY REFERENCES object_identity(id), state_payload BLOB NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS detection_task (
	id TEXT PRIMARY KEY, request_id TEXT NOT NULL UNIQUE, state TEXT NOT NULL,
	task BLOB NOT NULL, inputs BLOB NOT NULL
) STRICT;
CREATE INDEX IF NOT EXISTS active_detection_tasks ON detection_task(state);
CREATE TABLE IF NOT EXISTS detection_result (
	definition_id TEXT NOT NULL, params_fingerprint TEXT NOT NULL, endpoint_id TEXT NOT NULL,
	checked_at TEXT NOT NULL, payload BLOB NOT NULL,
	PRIMARY KEY(definition_id,params_fingerprint,endpoint_id)
) STRICT;
CREATE TABLE IF NOT EXISTS workspace_settings (
	id INTEGER PRIMARY KEY CHECK (id=1),
	refresh_minutes INTEGER NOT NULL CHECK (refresh_minutes>=15)
) STRICT;
CREATE TABLE IF NOT EXISTS delivery_settings (
	id INTEGER PRIMARY KEY CHECK (id=1), port INTEGER NOT NULL CHECK (port BETWEEN 1024 AND 65535)
) STRICT;
CREATE TABLE IF NOT EXISTS runtime_settings (
	id INTEGER PRIMARY KEY CHECK(id=1), payload BLOB NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS display_order (
	scope TEXT NOT NULL,
	item_id TEXT NOT NULL REFERENCES object_identity(id) ON DELETE CASCADE,
	position INTEGER NOT NULL,
	PRIMARY KEY(scope, item_id)
) STRICT;
CREATE INDEX IF NOT EXISTS display_order_scope_pos ON display_order(scope, position, item_id);
`

// applySchema creates any missing schema objects. It is idempotent, so it runs
// both when a workspace file is initialized and whenever an existing workspace
// is opened.
func applySchema(ctx context.Context, exec interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}) error {
	if _, err := exec.ExecContext(ctx, schemaDDL); err != nil {
		return fmt.Errorf("initialize workspace schema: %w", err)
	}
	return nil
}

// ensureSchema applies the schema inside a transaction and stamps identity and
// version pragmas for a freshly created database.
func ensureSchema(ctx context.Context, tx *sql.Tx) error {
	if err := applySchema(ctx, tx); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA application_id = %d; PRAGMA user_version = %d;`, applicationID, schemaVersion))
	return err
}
