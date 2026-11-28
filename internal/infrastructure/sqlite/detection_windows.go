package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	detectionapp "relayloom/internal/application/detection"
	"relayloom/internal/domain/detection"
)

const detectionSchema = `
	CREATE TABLE IF NOT EXISTS detection_task (
		id TEXT PRIMARY KEY, request_id TEXT NOT NULL UNIQUE, state TEXT NOT NULL,
		task BLOB NOT NULL, inputs BLOB NOT NULL
	) STRICT;
	CREATE INDEX IF NOT EXISTS active_detection_tasks ON detection_task(state);
	CREATE TABLE IF NOT EXISTS detection_result (
		definition_id TEXT NOT NULL, params_fingerprint TEXT NOT NULL, endpoint_id TEXT NOT NULL,
		checked_at TEXT NOT NULL, payload BLOB NOT NULL,
		PRIMARY KEY(definition_id,params_fingerprint,endpoint_id)
	) STRICT;`

func (w *Workspace) EnsureDetection(ctx context.Context) error {
	_, err := w.db.ExecContext(ctx, detectionSchema)
	return err
}

func (w *Workspace) PutDetectionTask(ctx context.Context, task detectionapp.Task, inputs detectionapp.Inputs) error {
	data, err := w.sealRoutingValue(task.ID, "detection-task", task)
	if err != nil {
		return err
	}
	args, err := w.sealRoutingValue(task.ID, "detection-input", inputs)
	if err != nil {
		return err
	}
	return inTransaction(ctx, w.db, func(tx *sql.Tx) error {
		var active int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM detection_task WHERE state IN ('queued','running')`).Scan(&active); err != nil {
			return err
		}
		if active >= 128 {
			return errors.New("detection queue full")
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO detection_task VALUES (?,?,?,?,?)`, task.ID, inputs.Request.RequestID, task.State, data, args)
		return err
	})
}

func (w *Workspace) ReadDetectionTask(ctx context.Context, key string, byRequest bool) (detectionapp.Task, detectionapp.Inputs, error) {
	var task detectionapp.Task
	var inputs detectionapp.Inputs
	var id string
	var data, args []byte
	column := "id"
	if byRequest {
		column = "request_id"
	}
	if err := w.db.QueryRowContext(ctx, `SELECT id,task,inputs FROM detection_task WHERE `+column+`=?`, key).Scan(&id, &data, &args); err != nil {
		return task, inputs, err
	}
	err := w.openDetectionJSON(id, "detection-task", data, &task)
	if err == nil {
		err = w.openDetectionJSON(id, "detection-input", args, &inputs)
	}
	return task, inputs, err
}

func (w *Workspace) ListDetectionTasks(ctx context.Context, state string, limit int) ([]detectionapp.Task, error) {
	if limit <= 0 || limit > 256 {
		limit = 256
	}
	rows, err := w.db.QueryContext(ctx, `SELECT id,task FROM detection_task WHERE (?='' OR state=?)
		ORDER BY CASE WHEN ?='queued' THEN rowid ELSE -rowid END LIMIT ?`, state, state, state, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tasks := []detectionapp.Task{}
	for rows.Next() {
		var id string
		var sealed []byte
		var task detectionapp.Task
		if err := rows.Scan(&id, &sealed); err != nil {
			return nil, err
		}
		if err := w.openDetectionJSON(id, "detection-task", sealed, &task); err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

func (w *Workspace) UpdateDetectionTask(ctx context.Context, task detectionapp.Task, expected string) error {
	sealed, err := w.sealRoutingValue(task.ID, "detection-task", task)
	if err != nil {
		return err
	}
	updated, err := w.db.ExecContext(ctx, `UPDATE detection_task SET state=?,task=? WHERE id=? AND state=?`, task.State, sealed, task.ID, expected)
	if err != nil {
		return err
	}
	if count, err := updated.RowsAffected(); err != nil || count != 1 {
		return ErrRevisionConflict
	}
	return nil
}

func (w *Workspace) SaveDetectionResult(ctx context.Context, result detection.Result) error {
	key := result.DefinitionID + "/" + result.Fingerprint + "/" + result.EndpointID
	payload, err := w.sealRoutingValue(key, "detection-result", result)
	if err != nil {
		return err
	}
	_, err = w.db.ExecContext(ctx, `INSERT INTO detection_result VALUES (?,?,?,?,?)
		ON CONFLICT(definition_id,params_fingerprint,endpoint_id) DO UPDATE SET
		checked_at=excluded.checked_at,payload=excluded.payload WHERE excluded.checked_at>=checked_at`,
		result.DefinitionID, result.Fingerprint, result.EndpointID, result.CheckedAt, payload)
	return err
}

func (w *Workspace) DetectionResults(ctx context.Context, definitions map[string]string) ([]detection.Result, error) {
	rows, err := w.db.QueryContext(ctx, `SELECT definition_id,params_fingerprint,endpoint_id,payload FROM detection_result
		ORDER BY definition_id,endpoint_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	results := []detection.Result{}
	for rows.Next() {
		var id, fingerprint, endpoint string
		var sealed []byte
		if err := rows.Scan(&id, &fingerprint, &endpoint, &sealed); err != nil {
			return nil, err
		}
		if definitions[id] != fingerprint {
			continue
		}
		var result detection.Result
		if err := w.openDetectionJSON(id+"/"+fingerprint+"/"+endpoint, "detection-result", sealed, &result); err != nil {
			return nil, err
		}
		results = append(results, result)
	}
	return results, rows.Err()
}

func (w *Workspace) openDetectionJSON(id, kind string, sealed []byte, target any) error {
	payload, err := w.OpenPayload(PayloadIdentity{ObjectID: id, Kind: kind, Version: 1}, sealed)
	if err != nil {
		return err
	}
	defer clear(payload)
	return json.Unmarshal(payload, target)
}
