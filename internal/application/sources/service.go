// Package sources holds the source use cases: import, refresh and the provider
// reconciliation the desktop transport calls between them. It depends on narrow
// ports and never imports Wails, SQLite, a subscription adapter or a system API.
package sources

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"relayloom/internal/domain/source"
)

// Dependencies wire one shared use-case instance. The transport supplies the
// workspace lock, the subscription adapter and the host effects; tests supply
// fakes.
type Dependencies struct {
	Ports     Ports
	Fetcher   Fetcher
	Effects   Effects
	Lock      sync.Locker
	NewID     func() (string, error)
	Normalize func(string) string
	Now       func() time.Time
}

// Service owns the import, refresh and reconciliation rules for one workspace.
// It holds the pending import token and the per-entry refresh guard, so callers
// do not reimplement confirmation, expiry or duplicate-refresh behaviour.
type Service struct {
	ports     Ports
	fetcher   Fetcher
	effects   Effects
	lock      sync.Locker
	newID     func() (string, error)
	normalize func(string) string
	now       func() time.Time

	importMu  sync.Mutex
	pending   *pendingImport
	lastToken string
	last      Receipt

	refreshMu  sync.Mutex
	refreshing map[string]bool
	slots      chan struct{}
}

// NewService wires the use cases. Normalize and Now fall back to identity and
// wall-clock time so a caller does not have to supply trivia.
func NewService(deps Dependencies) *Service {
	normalize := deps.Normalize
	if normalize == nil {
		normalize = func(value string) string { return value }
	}
	now := deps.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		ports:      deps.Ports,
		fetcher:    deps.Fetcher,
		effects:    deps.Effects,
		lock:       deps.Lock,
		newID:      deps.NewID,
		normalize:  normalize,
		now:        now,
		refreshing: make(map[string]bool),
		slots:      make(chan struct{}, RefreshConcurrency),
	}
}

// storedSourceInput is the persisted provider payload; only the parsed input
// takes part in reconciliation.
type storedSourceInput struct {
	Input source.Input
}

// Graph recomputes the identity graph of a source after replacing one entry
// with payload (payload may be empty when an entry is being removed). Callers
// that also write must hold the workspace lock.
func (s *Service) Graph(ctx context.Context, sourceID, replacing string, payload []byte) ([]byte, source.Reconciliation, error) {
	prior, err := s.readGraph(ctx, sourceID)
	if err != nil {
		return nil, source.Reconciliation{}, err
	}
	entries, err := s.ports.SourceEntries(ctx, sourceID, false)
	if err != nil {
		return nil, source.Reconciliation{}, err
	}
	key, err := s.ports.SourceRequestKey(ctx)
	if err != nil {
		return nil, source.Reconciliation{}, err
	}
	defer clear(key)
	var observations []source.Observation
	appendEntry := func(id string, encoded []byte) error {
		var saved storedSourceInput
		if err := json.Unmarshal(encoded, &saved); err != nil {
			return err
		}
		for _, row := range saved.Input.Records {
			if row.Connection == nil || row.State != source.Complete {
				continue
			}
			fingerprint, err := source.ConnectionFingerprint(key, *row.Connection)
			if err != nil {
				return err
			}
			observations = append(observations, source.Observation{
				EntryID: id, Index: row.Index, Name: s.normalize(row.Name), Fingerprint: fingerprint,
			})
		}
		return nil
	}
	for _, entry := range entries {
		if entry.ID == replacing {
			continue
		}
		value, err := s.ports.ReadSourceInput(ctx, entry.ID)
		if err != nil {
			return nil, source.Reconciliation{}, err
		}
		err = appendEntry(entry.ID, value)
		clear(value)
		if err != nil {
			return nil, source.Reconciliation{}, err
		}
	}
	if len(payload) != 0 {
		if err := appendEntry(replacing, payload); err != nil {
			return nil, source.Reconciliation{}, err
		}
	}
	graph, err := source.Reconcile(prior.State, observations, s.newID)
	if err != nil {
		return nil, source.Reconciliation{}, err
	}
	encoded, err := json.Marshal(graph)
	return encoded, graph, err
}

func (s *Service) readGraph(ctx context.Context, sourceID string) (source.Reconciliation, error) {
	var graph source.Reconciliation
	encoded, err := s.ports.ReadSourceGraph(ctx, sourceID)
	if err != nil || len(encoded) == 0 {
		return graph, err
	}
	defer clear(encoded)
	err = json.Unmarshal(encoded, &graph)
	return graph, err
}

func (s *Service) notifyDetection(ctx context.Context, sourceID string, prior, next source.IdentityState) {
	if s.effects != nil {
		s.effects.Detection(ctx, sourceID, prior, next)
	}
}
