package resources

import (
	"slices"

	"relayloom/internal/domain/source"
)

type ConfigurationID string
type OriginID string
type SourceID string
type NodeID string
type MemberID string

type InputOrigin struct {
	ID            OriginID
	URL           string
	UserAgent     string
	Accept        string
	Authorization string
	Raw           []byte
}

type OwnedSource struct {
	ID             SourceID
	Name           string
	URL            string
	UserAgent      string
	Accept         string
	Authorization  string
	UpstreamKey    string
	RefreshSeconds int
	LastRefresh    string
	Raw            []byte
	Nodes          []OwnedNode
	Managed        bool
	Missing        bool
	Suppressed     bool
}

type OwnedNode struct {
	ID           NodeID
	DefinitionID string
	UpstreamKey  string
	Fingerprint  string
	Name         string
	Connection   source.Connection
	Managed      bool
	Missing      bool
	Suppressed   bool
}

type MemberEdge struct {
	ID            MemberID `json:"id"`
	GroupID       string   `json:"groupId"`
	Target        Ref      `json:"target"`
	Position      int      `json:"position"`
	InvalidatedAt string   `json:"invalidatedAt,omitempty"`
	Reason        string   `json:"reason,omitempty"`
}

type UpstreamBinding struct {
	Kind        string
	UpstreamKey string
	LocalID     string
	Fingerprint string
	Managed     bool
	Suppressed  bool
}

type ConfigurationSnapshot struct {
	Origin   *InputOrigin
	Sources  []OwnedSource
	Bindings []UpstreamBinding
	Edges    []MemberEdge
	Routing  *ImportedRoutingSnapshot `json:",omitempty"`
}

// ImportedRoutingSnapshot is the last successfully parsed routing definition
// of a complete input, independent of the source configuration's active policy.
type ImportedRoutingSnapshot struct {
	OriginID OriginID
	Revision string
	Rules    []RoutingRule
}

func (s *ConfigurationSnapshot) Catalog() WorkspaceCatalog {
	catalog := WorkspaceCatalog{
		Identities:  make(map[string]Identity),
		SourceNodes: make(map[string][]string),
	}
	for _, owner := range s.Sources {
		sourceID := string(owner.ID)
		catalog.Identities[sourceID] = Identity{Kind: "source", Missing: owner.Missing || owner.Suppressed}
		for _, node := range owner.Nodes {
			nodeID := string(node.ID)
			missing := node.Missing || node.Suppressed || owner.Suppressed
			catalog.Identities[nodeID] = Identity{Kind: "proxy_node", Owner: sourceID, Missing: missing}
			catalog.Identities[node.DefinitionID] = Identity{Kind: "connection_definition", Owner: nodeID, Missing: missing}
			if !missing && !owner.Missing {
				catalog.SourceNodes[sourceID] = append(catalog.SourceNodes[sourceID], nodeID)
			}
		}
	}
	return catalog
}

// SyncMemberEdges keeps retained membership identities through ordinary edits.
// An explicit replacement is the only way to clear a retained invalidation.
func (s *ConfigurationSnapshot) SyncMemberEdges(groups []Group, replaceGroup string, allocate func() string) {
	type key struct {
		group string
		ref   Ref
	}
	prior := make(map[key]MemberEdge, len(s.Edges))
	for _, edge := range s.Edges {
		prior[key{edge.GroupID, edge.Target}] = edge
	}
	var edges []MemberEdge
	for _, group := range groups {
		for position, ref := range group.Members {
			edge := prior[key{group.ID, ref}]
			if edge.ID == "" || (group.ID == replaceGroup && edge.InvalidatedAt != "") {
				edge = MemberEdge{ID: MemberID(allocate()), GroupID: group.ID, Target: ref}
			}
			edge.Position = position
			edges = append(edges, edge)
		}
	}
	s.Edges = edges
}

func (s *ConfigurationSnapshot) SourceIndex(id SourceID) int {
	return slices.IndexFunc(s.Sources, func(item OwnedSource) bool { return item.ID == id })
}

func (s *ConfigurationSnapshot) BindingIndex(kind, id string) int {
	return slices.IndexFunc(s.Bindings, func(item UpstreamBinding) bool {
		return item.Kind == kind && item.LocalID == id
	})
}
