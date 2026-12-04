// Package sources holds the source use cases: provider reconciliation and the
// queries the desktop transport needs to describe a source.
package sources

import (
	"context"
	"encoding/json"

	"relayloom/internal/domain/source"
)

// EntryRef identifies a stored provider entry taking part in reconciliation.
type EntryRef struct{ ID string }

// Ports are the persistence capabilities reconciliation needs.
type Ports interface {
	ReadSourceGraph(ctx context.Context, sourceID string) ([]byte, error)
	SourceEntries(ctx context.Context, sourceID string) ([]EntryRef, error)
	SourceRequestKey(ctx context.Context) ([]byte, error)
	ReadSourceInput(ctx context.Context, entryID string) ([]byte, error)
}

// Service reconciles a source's stored entries into one identity graph.
type Service struct {
	ports     Ports
	newID     func() (string, error)
	normalize func(string) string
}

// NewService wires the use case. normalize lets the transport supply the
// Unicode normalization the workspace stores names in.
func NewService(ports Ports, newID func() (string, error), normalize func(string) string) *Service {
	return &Service{ports: ports, newID: newID, normalize: normalize}
}

// storedSourceInput is the persisted provider payload; only the parsed input
// takes part in reconciliation.
type storedSourceInput struct {
	Input source.Input
}

// Graph recomputes the identity graph of a source after replacing one entry
// with payload (payload may be empty when an entry is being removed).
func (s *Service) Graph(ctx context.Context, sourceID, replacing string, payload []byte) ([]byte, source.Reconciliation, error) {
	prior, err := s.readGraph(ctx, sourceID)
	if err != nil {
		return nil, source.Reconciliation{}, err
	}
	entries, err := s.ports.SourceEntries(ctx, sourceID)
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
