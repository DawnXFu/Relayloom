package source

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
)

type Observation struct {
	EntryID     string
	Index       int
	Name        string
	Fingerprint string
}

type DefinitionAnchor struct {
	ID          string
	NodeID      string
	Fingerprint string
	Present     bool
}

type NodeAnchor struct {
	ID      string
	Names   []string
	Present bool
}

type IdentityState struct {
	Nodes       []NodeAnchor
	Definitions []DefinitionAnchor
}

type ObservationLink struct {
	Observation
	NodeID       string
	DefinitionID string
	Conflict     bool
}

type Reconciliation struct {
	State     IdentityState
	Links     []ObservationLink
	Added     int
	Removed   int
	Changed   int
	Conflicts int
}

func ConnectionFingerprint(key []byte, connection Connection) (string, error) {
	if len(key) < 32 {
		return "", errors.New("invalid fingerprint key")
	}
	encoded, err := json.Marshal(connection)
	if err != nil {
		return "", err
	}
	defer clear(encoded)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("relayloom:connection-fingerprint:v1\x00"))
	mac.Write(encoded)
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// Reconcile operates on the complete set of effective observations of one source.
// Failed entries contribute their previous observations through their snapshot.
func Reconcile(previous IdentityState, observations []Observation, allocate func() (string, error)) (Reconciliation, error) {
	result := Reconciliation{
		State: IdentityState{
			Nodes: slices.Clone(previous.Nodes), Definitions: slices.Clone(previous.Definitions),
		},
		Links: make([]ObservationLink, len(observations)),
	}
	nodes := make(map[string]int)
	historicalNames := make(map[string][]string)
	definitions := make(map[string]int)
	originalDefinitions := make(map[string]map[string]struct{})
	for i, node := range result.State.Nodes {
		nodes[node.ID] = i
		result.State.Nodes[i].Present = false
		result.State.Nodes[i].Names = slices.Clone(node.Names)
		for _, name := range node.Names {
			historicalNames[name] = append(historicalNames[name], node.ID)
		}
	}
	for i, definition := range result.State.Definitions {
		definitions[definition.Fingerprint] = i
		result.State.Definitions[i].Present = false
		if definition.Present {
			if originalDefinitions[definition.NodeID] == nil {
				originalDefinitions[definition.NodeID] = make(map[string]struct{})
			}
			originalDefinitions[definition.NodeID][definition.Fingerprint] = struct{}{}
		}
	}

	parent := make([]int, len(observations))
	for i := range parent {
		parent[i] = i
		result.Links[i].Observation = observations[i]
	}
	byName, byFingerprint := make(map[string]int), make(map[string]int)
	for i, row := range observations {
		joinObservation(parent, byFingerprint, row.Fingerprint, i)
		if row.Name != "" {
			joinObservation(parent, byName, row.Name, i)
		}
	}
	groups := make(map[int][]int)
	var orderedRoots []int
	for i := range observations {
		root := findObservation(parent, i)
		if _, found := groups[root]; !found {
			orderedRoots = append(orderedRoots, root)
		}
		groups[root] = append(groups[root], i)
	}
	for _, root := range orderedRoots {
		members := groups[root]
		anchors := make(map[string]struct{})
		for _, member := range members {
			row := observations[member]
			if definition, known := definitions[row.Fingerprint]; known {
				anchors[result.State.Definitions[definition].NodeID] = struct{}{}
			}
			for _, id := range historicalNames[row.Name] {
				anchors[id] = struct{}{}
			}
		}
		if len(anchors) > 1 {
			result.Conflicts += len(members)
			for _, member := range members {
				result.Links[member].Conflict = true
				if index, known := definitions[observations[member].Fingerprint]; known {
					definition := &result.State.Definitions[index]
					definition.Present = true
					result.State.Nodes[nodes[definition.NodeID]].Present = true
					result.Links[member].NodeID, result.Links[member].DefinitionID = definition.NodeID, definition.ID
				}
			}
			continue
		}
		var nodeID string
		for id := range anchors {
			nodeID = id
		}
		if nodeID == "" {
			id, err := allocate()
			if err != nil {
				return Reconciliation{}, err
			}
			nodeID = id
			nodes[id] = len(result.State.Nodes)
			result.State.Nodes = append(result.State.Nodes, NodeAnchor{ID: id})
		}
		node := &result.State.Nodes[nodes[nodeID]]
		node.Present = true
		for _, member := range members {
			row := observations[member]
			if row.Name != "" && !slices.Contains(node.Names, row.Name) {
				node.Names = append(node.Names, row.Name)
			}
			index, known := definitions[row.Fingerprint]
			if !known {
				id, err := allocate()
				if err != nil {
					return Reconciliation{}, err
				}
				index = len(result.State.Definitions)
				definitions[row.Fingerprint] = index
				result.State.Definitions = append(result.State.Definitions, DefinitionAnchor{
					ID: id, NodeID: nodeID, Fingerprint: row.Fingerprint,
				})
			}
			definition := &result.State.Definitions[index]
			definition.Present = true
			result.Links[member].NodeID, result.Links[member].DefinitionID = nodeID, definition.ID
		}
	}
	newDefinitions := make(map[string]map[string]struct{})
	for _, definition := range result.State.Definitions {
		if definition.Present {
			if newDefinitions[definition.NodeID] == nil {
				newDefinitions[definition.NodeID] = make(map[string]struct{})
			}
			newDefinitions[definition.NodeID][definition.Fingerprint] = struct{}{}
		}
	}
	for _, node := range result.State.Nodes {
		before, after := originalDefinitions[node.ID], newDefinitions[node.ID]
		switch {
		case len(before) == 0 && node.Present:
			result.Added++
		case len(before) != 0 && !node.Present:
			result.Removed++
		case node.Present && !sameFingerprintSet(before, after):
			result.Changed++
		}
	}
	return result, nil
}

func findObservation(parent []int, i int) int {
	for parent[i] != i {
		parent[i] = parent[parent[i]]
		i = parent[i]
	}
	return i
}

func joinObservation(parent []int, index map[string]int, key string, i int) {
	if prior, ok := index[key]; ok {
		parent[findObservation(parent, i)] = findObservation(parent, prior)
		return
	}
	index[key] = i
}

func sameFingerprintSet(left, right map[string]struct{}) bool {
	if len(left) != len(right) {
		return false
	}
	for key := range left {
		if _, found := right[key]; !found {
			return false
		}
	}
	return true
}
