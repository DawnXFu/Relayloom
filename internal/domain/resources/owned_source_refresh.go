package resources

import (
	"errors"
	"reflect"
	"slices"
)

type SourceChanges struct {
	Added      int
	Removed    int
	Changed    int
	Suppressed int
	NodeIDs    map[NodeID]NodeID
}

var ErrUpstreamNodeUnavailable = errors.New("upstream node is missing or ambiguous")

// ReconcileOwnedSource applies a complete successful source snapshot. Failed
// fetches and parses never reach this function. Suppressed and inactive nodes
// remain as matching anchors; only live nodes participate in dynamic groups.
func ReconcileOwnedSource(previous, incoming OwnedSource, allocate func() (string, error)) (OwnedSource, SourceChanges, error) {
	return reconcileOwnedSource(previous, incoming, "", allocate)
}

// RestoreOwnedNode explicitly returns a node to upstream management. A prior
// suppression or takeover is cleared only if the same node can be identified.
func RestoreOwnedNode(previous, incoming OwnedSource, nodeID NodeID, allocate func() (string, error)) (OwnedSource, SourceChanges, error) {
	if nodeID == "" {
		return OwnedSource{}, SourceChanges{}, ErrUpstreamNodeUnavailable
	}
	return reconcileOwnedSource(previous, incoming, nodeID, allocate)
}

func reconcileOwnedSource(previous, incoming OwnedSource, restore NodeID, allocate func() (string, error)) (OwnedSource, SourceChanges, error) {
	changes := SourceChanges{NodeIDs: make(map[NodeID]NodeID, len(incoming.Nodes))}
	owners := func(nodes []OwnedNode) []UpstreamIdentity {
		out := make([]UpstreamIdentity, len(nodes))
		for i, node := range nodes {
			out[i] = UpstreamIdentity{Key: node.UpstreamKey, Fingerprint: node.Fingerprint}
		}
		return out
	}
	matches := MatchUpstream(owners(previous.Nodes), owners(incoming.Nodes))
	if restore != "" && !slices.ContainsFunc(matches, func(index int) bool {
		return index >= 0 && previous.Nodes[index].ID == restore && (previous.Nodes[index].Suppressed || !previous.Nodes[index].Managed)
	}) {
		return OwnedSource{}, SourceChanges{}, ErrUpstreamNodeUnavailable
	}

	result := incoming
	if previous.ID != "" {
		if previous.Suppressed && restore == "" {
			result = previous
			result.Nodes = slices.Clone(previous.Nodes)
			if incoming.Raw != nil {
				result.Raw = slices.Clone(incoming.Raw)
			}
			return result, changes, nil
		}
		result.ID = previous.ID
		if previous.Suppressed || !previous.Managed {
			result = previous
			result.Raw = incoming.Raw
		}
	}
	result.Nodes = make([]OwnedNode, 0, len(incoming.Nodes)+len(previous.Nodes))
	kept := make([]bool, len(previous.Nodes))
	for i, fresh := range incoming.Nodes {
		draftID := fresh.ID
		if oldIndex := matches[i]; oldIndex >= 0 {
			kept[oldIndex] = true
			prior := previous.Nodes[oldIndex]
			updated, err := refreshMatchedNode(prior, fresh, restore, allocate, &changes)
			if err != nil {
				return OwnedSource{}, SourceChanges{}, err
			}
			fresh = updated
		} else if previous.ID != "" && previous.UpstreamKey != "" && !previous.Managed && previous.URL == "" && restore == "" {
			continue
		} else {
			id, err := allocate()
			if err != nil {
				return OwnedSource{}, SourceChanges{}, err
			}
			definition, err := allocate()
			if err != nil {
				return OwnedSource{}, SourceChanges{}, err
			}
			fresh.ID, fresh.DefinitionID, fresh.Managed = NodeID(id), definition, true
			changes.Added++
		}
		result.Nodes = append(result.Nodes, fresh)
		if draftID != "" {
			changes.NodeIDs[draftID] = fresh.ID
		}
	}
	for i, node := range previous.Nodes {
		if kept[i] {
			continue
		}
		if node.Managed && !node.Missing && !node.Suppressed {
			node.Missing = true
			changes.Removed++
		}
		result.Nodes = append(result.Nodes, node)
	}
	return result, changes, nil
}

func refreshMatchedNode(prior, fresh OwnedNode, restore NodeID, allocate func() (string, error), changes *SourceChanges) (OwnedNode, error) {
	if prior.ID != restore {
		if prior.Suppressed {
			prior.UpstreamKey, prior.Fingerprint = fresh.UpstreamKey, fresh.Fingerprint
			changes.Suppressed++
			return prior, nil
		}
		if !prior.Managed {
			return prior, nil
		}
	}
	fresh.ID, fresh.DefinitionID, fresh.Managed = prior.ID, prior.DefinitionID, true
	connectionChanged := !reflect.DeepEqual(prior.Connection, fresh.Connection)
	if connectionChanged {
		id, err := allocate()
		if err != nil {
			return OwnedNode{}, err
		}
		fresh.DefinitionID = id
	}
	if prior.Missing || prior.Suppressed {
		changes.Added++
	} else if connectionChanged || prior.Name != fresh.Name {
		changes.Changed++
	}
	return fresh, nil
}

// InvalidateMemberEdges records the first time that a retained membership
// loses its target. A returning node cannot revive the edge implicitly.
func InvalidateMemberEdges(edges []MemberEdge, missing map[Ref]bool, at string) []MemberEdge {
	result := slices.Clone(edges)
	for i := range result {
		edge := &result[i]
		if edge.InvalidatedAt == "" && missing[edge.Target] {
			edge.InvalidatedAt = at
			edge.Reason = "MISSING_REFERENCE"
		}
	}
	return result
}
