package desktop

import (
	"context"
	"errors"

	detectionapp "relayloom/internal/application/detection"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

// detectionStoreError translates the one repository sentinel the queue selects
// on, so the application layer never imports the SQLite package for it.
func detectionStoreError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, sqlite.ErrNotFound):
		return detectionapp.ErrNotFound
	default:
		return err
	}
}

// detectionPort adapts the SQLite workspace to the detection use-case ports.
// Every method is a plain store call: the queue owns the workspace lock.
type detectionPort struct{ workspace *WorkspaceService }

func (p detectionPort) ReadTask(ctx context.Context, key string, byRequest bool) (detectionapp.Task, detectionapp.Inputs, error) {
	task, inputs, err := p.workspace.workspace.ReadDetectionTask(ctx, key, byRequest)
	return task, inputs, detectionStoreError(err)
}

func (p detectionPort) ListTasks(ctx context.Context, state string, limit int) ([]detectionapp.Task, error) {
	return p.workspace.workspace.ListDetectionTasks(ctx, state, limit)
}

func (p detectionPort) PutTask(ctx context.Context, task detectionapp.Task, inputs detectionapp.Inputs) error {
	return p.workspace.workspace.PutDetectionTask(ctx, task, inputs)
}

func (p detectionPort) UpdateTask(ctx context.Context, task detectionapp.Task, expectedState string) error {
	return p.workspace.workspace.UpdateDetectionTask(ctx, task, expectedState)
}

func (p detectionPort) SaveResult(ctx context.Context, result detection.Result) error {
	return p.workspace.workspace.SaveDetectionResult(ctx, result)
}

func (p detectionPort) Results(ctx context.Context, fingerprints map[string]string) ([]detection.Result, error) {
	return p.workspace.workspace.DetectionResults(ctx, fingerprints)
}

func (p detectionPort) Configurations(ctx context.Context) ([]resources.Configuration, error) {
	return p.workspace.workspace.Configurations(ctx)
}

func (p detectionPort) WorkspaceCatalog(ctx context.Context) (resources.WorkspaceCatalog, error) {
	return p.workspace.workspace.WorkspaceCatalog(ctx)
}

func (p detectionPort) ReadSourceGraph(ctx context.Context, sourceID string) ([]byte, error) {
	return p.workspace.workspace.ReadSourceGraph(ctx, sourceID)
}

// Connections resolves the stored connections of the nodes one source graph
// still holds. The generation service owns the node read, so the queue never
// re-implements the resolution graph.
func (p detectionPort) Connections(ctx context.Context, sourceID string, nodeIDs []string) ([]detectionapp.NodeConnection, error) {
	nodes := make(map[string]generation.Node)
	if _, err := p.workspace.config().readTargetNodes(ctx, sourceID, nodeIDs, nodes); err != nil {
		return nil, err
	}
	connections := make([]detectionapp.NodeConnection, 0, len(nodes))
	for _, node := range nodes {
		for _, definition := range node.Definitions {
			connections = append(connections, detectionapp.NodeConnection{DefinitionID: definition.ID, Connection: definition.Connection})
		}
	}
	return connections, nil
}

// Endpoint resolves the one effective probe target from the runtime settings.
// The legacy single-URL and selectable-target migrations stay in the host,
// because they read and write the encrypted runtime payload.
func (p detectionPort) Endpoint(ctx context.Context) (detection.Endpoint, error) {
	runtime, err := loadRuntimeSettings(ctx, p.workspace.workspace)
	if err != nil {
		return detection.Endpoint{}, err
	}
	return runtime.detectionEndpoint(), nil
}

// Epoch reports the workspace generation a restore advances. The caller holds
// the workspace lock.
func (p detectionPort) Epoch() uint64 { return p.workspace.generation }
