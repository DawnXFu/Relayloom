package generation

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

// ErrNotFound reports a referenced policy or record that no longer exists.
var ErrNotFound = errors.New("generation: not found")

// Ports are the persistence and settings capabilities the generation use case
// needs. The infrastructure layer implements them; the application layer never
// touches a database handle directly.
type Ports interface {
	WorkspaceCatalog(ctx context.Context) (resources.WorkspaceCatalog, error)
	RoutingPolicy(ctx context.Context, id string) (resources.RoutingPolicy, error)
	DnsPolicy(ctx context.Context, id string) (resources.DnsPolicy, error)
	RuleSets(ctx context.Context) ([]resources.RuleSet, error)
	ReadSourceGraph(ctx context.Context, sourceID string) ([]byte, error)
	ReadSourceInput(ctx context.Context, entryID string) ([]byte, error)
	GeoSettings(ctx context.Context) (GeoSettings, error)
}

// Service resolves effective nodes, binds policies and renders target
// artifacts through the registered compiler for each output format.
type Service struct {
	ports     Ports
	compilers *CompilerRegistry
}

func NewService(ports Ports, compilers *CompilerRegistry) *Service {
	return &Service{ports: ports, compilers: compilers}
}

// Compiler returns the compiler for a format, defaulting to mihomo for
// unknown formats the way the desktop has always rendered them.
func (s *Service) Compiler(format string) TargetCompiler {
	compiler, ok := s.compilers.For(format)
	if !ok {
		compiler, _ = s.compilers.For("mihomo")
	}
	return compiler
}

// Render compiles a fully resolved snapshot into target bytes.
func (s *Service) Render(full FullSnapshot) ([]byte, []Diagnostic, error) {
	return s.Compiler(full.Target.Format).Compile(full)
}

// DependencyHash hashes the resolved target inputs together with the registered
// compiler's output version, so an adapter upgrade republishes only its own
// previously stored artifacts.
func (s *Service) DependencyHash(full FullSnapshot, config resources.Configuration, issues []Diagnostic) (string, error) {
	return DependencyHash(full, config, issues, s.compilers.OutputVersion(full.Target.Format))
}

// Compile resolves and renders one target. An artifact is only produced when
// resolution reported no blocking issue.
func (s *Service) Compile(ctx context.Context, config resources.Configuration, target resources.Target, previous map[string]string) (Snapshot, []byte, []Diagnostic, error) {
	full, issues, err := s.Target(ctx, config, target, previous)
	if err != nil || len(issues) > 0 {
		return full.Snapshot, nil, issues, err
	}
	data, issues, err := s.Render(full)
	return full.Snapshot, data, issues, err
}

// Target resolves a target and binds its routing and DNS policies.
func (s *Service) Target(ctx context.Context, config resources.Configuration, target resources.Target, previous map[string]string) (FullSnapshot, []Diagnostic, error) {
	snapshot, issues, err := s.Nodes(ctx, config, target, previous, s.Compiler(target.Format).Compatible)
	full := FullSnapshot{Snapshot: snapshot}
	if target.Format == "uri_base64" || err != nil ||
		(len(issues) == 1 && issues[0].Code == resources.ExpansionLimit) {
		return full, issues, err
	}
	catalog, err := s.catalog(ctx, config)
	if err != nil {
		return full, nil, err
	}
	if config.Snapshot != nil {
		config, _ = ProjectMembers(config, target)
	}
	rp, err := s.routingPolicy(ctx, config.RoutingPolicyRef)
	if err != nil {
		return full, nil, err
	}
	dp, err := s.dnsPolicy(ctx, config.DnsPolicyRef)
	if err != nil {
		return full, nil, err
	}
	setsList, err := s.ports.RuleSets(ctx)
	if err != nil {
		return full, nil, err
	}
	ruleSets := make(map[string]resources.RuleSet, len(setsList))
	for _, set := range setsList {
		ruleSets[set.ID] = set
	}
	full, policyIssues := ResolvePolicies(config, rp, dp, ruleSets, snapshot, resources.ExpandScope(catalog, config), catalog)
	geo, err := s.ports.GeoSettings(ctx)
	if err != nil {
		return full, nil, err
	}
	full.Geo = geo
	return full, append(issues, policyIssues...), nil
}

func (s *Service) catalog(ctx context.Context, config resources.Configuration) (resources.WorkspaceCatalog, error) {
	if config.Snapshot != nil {
		return config.Snapshot.Catalog(), nil
	}
	return s.ports.WorkspaceCatalog(ctx)
}

func (s *Service) routingPolicy(ctx context.Context, id string) (*resources.RoutingPolicy, error) {
	if id == "" {
		return nil, nil
	}
	got, err := s.ports.RoutingPolicy(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &got, nil
}

func (s *Service) dnsPolicy(ctx context.Context, id string) (*resources.DnsPolicy, error) {
	if id == "" {
		return nil, nil
	}
	got, err := s.ports.DnsPolicy(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &got, nil
}

// ProjectMembers drops group membership edges invalidated by a refresh and
// reports one MISSING_REFERENCE diagnostic per dropped edge.
func ProjectMembers(config resources.Configuration, target resources.Target) (resources.Configuration, []Diagnostic) {
	type edgeKey struct {
		groupID string
		ref     resources.Ref
	}
	missing := make(map[edgeKey]bool)
	var issues []Diagnostic
	for _, edge := range config.Snapshot.Edges {
		if edge.InvalidatedAt != "" {
			missing[edgeKey{edge.GroupID, edge.Target}] = true
			issues = append(issues, Diagnostic{
				Code: "MISSING_REFERENCE", SubjectID: string(edge.ID), TargetID: target.ID, Field: "groups/" + edge.GroupID + "/members",
			})
		}
	}
	if len(missing) == 0 {
		return config, issues
	}
	config.Groups = slices.Clone(config.Groups)
	for i := range config.Groups {
		group := &config.Groups[i]
		group.Members = slices.DeleteFunc(slices.Clone(group.Members), func(ref resources.Ref) bool {
			return missing[edgeKey{group.ID, ref}]
		})
	}
	return config, issues
}

// Nodes resolves the definitions each target node can use. For a configuration
// with a frozen snapshot it reads the snapshot only; otherwise it loads the
// workspace graph and stored provider payloads through the ports.
func (s *Service) Nodes(ctx context.Context, config resources.Configuration, target resources.Target, previous map[string]string, compatible func(source.Connection) bool) (Snapshot, []Diagnostic, error) {
	if config.Snapshot != nil {
		catalog := config.Snapshot.Catalog()
		config, invalid := ProjectMembers(config, target)
		scope := resources.ExpandScope(catalog, config)
		if target.Format == "uri_base64" {
			scope.Missing = nil
			invalid = nil
		}
		nodes := make(map[string]Node)
		wanted := make(map[string]bool, len(scope.Nodes))
		for _, id := range scope.Nodes {
			wanted[id] = true
		}
		for _, item := range config.Snapshot.Sources {
			for _, node := range item.Nodes {
				id := string(node.ID)
				if wanted[id] {
					nodes[id] = Node{Definitions: []Definition{{
						ID: node.DefinitionID, Name: node.Name, Connection: node.Connection,
					}}}
				}
			}
		}
		resolved, issues := Resolve(config, target, scope, nodes, previous, compatible)
		return resolved, append(issues, invalid...), nil
	}
	catalog, err := s.ports.WorkspaceCatalog(ctx)
	if err != nil {
		return Snapshot{}, nil, err
	}
	scope := resources.ExpandScope(catalog, config)
	if scope.Limited {
		snapshot, issues := Resolve(config, target, scope, nil, previous, compatible)
		return snapshot, issues, nil
	}
	owners := make(map[string][]string)
	for _, id := range scope.Nodes {
		owner := catalog.Identities[id].Owner
		owners[owner] = append(owners[owner], id)
	}
	for _, id := range scope.Sources {
		if _, known := owners[id]; !known {
			owners[id] = nil
		}
	}
	sourceIDs := make([]string, 0, len(owners))
	for id := range owners {
		sourceIDs = append(sourceIDs, id)
	}
	slices.Sort(sourceIDs)
	nodes := make(map[string]Node)
	var issues []Diagnostic
	for _, id := range sourceIDs {
		dynamic := slices.Contains(scope.Sources, id)
		unresolved, err := s.readSourceNodes(ctx, id, owners[id], nodes)
		if err != nil {
			return Snapshot{}, nil, err
		}
		if dynamic && (unresolved || len(owners[id]) == 0) {
			code := "EMPTY_SOURCE"
			if unresolved {
				code = "IDENTITY_CONFLICT"
			}
			issues = append(issues, Diagnostic{Code: code, SubjectID: id, TargetID: target.ID, Field: "scope"})
		}
	}
	for _, preference := range config.ConnectionPreferences {
		if preference.TargetID == target.ID && catalog.Identities[preference.DefinitionID].Missing {
			issues = append(issues, Diagnostic{Code: "MISSING_REFERENCE", SubjectID: preference.DefinitionID, TargetID: target.ID, Field: "connectionPreferences"})
		}
	}
	snapshot, selectionIssues := Resolve(config, target, scope, nodes, previous, compatible)
	return snapshot, append(selectionIssues, issues...), nil
}

// SourceNodes loads the definitions a source contributes for the requested
// node identities and reports whether any observation stayed unresolved.
func (s *Service) SourceNodes(ctx context.Context, sourceID string, ids []string, nodes map[string]Node) (bool, error) {
	return s.readSourceNodes(ctx, sourceID, ids, nodes)
}

// storedSourceInput is the persisted provider payload; only the parsed input
// is read here.
type storedSourceInput struct {
	Input source.Input
}

func (s *Service) readSourceNodes(ctx context.Context, sourceID string, ids []string, nodes map[string]Node) (bool, error) {
	encoded, err := s.ports.ReadSourceGraph(ctx, sourceID)
	if err != nil || len(encoded) == 0 {
		return false, err
	}
	var graph source.Reconciliation
	err = json.Unmarshal(encoded, &graph)
	clear(encoded)
	if err != nil {
		return false, err
	}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	byEntry := make(map[string][]source.ObservationLink)
	var unresolved bool
	for _, link := range graph.Links {
		unresolved = unresolved || link.Conflict && link.NodeID == ""
		if wanted[link.NodeID] {
			byEntry[link.EntryID] = append(byEntry[link.EntryID], link)
		}
	}
	entries := make([]string, 0, len(byEntry))
	for id := range byEntry {
		entries = append(entries, id)
	}
	slices.Sort(entries)
	seen := make(map[string]bool)
	for _, entry := range entries {
		payload, err := s.ports.ReadSourceInput(ctx, entry)
		if err != nil {
			return false, err
		}
		var saved storedSourceInput
		err = json.Unmarshal(payload, &saved)
		clear(payload)
		if err != nil {
			return false, err
		}
		for _, link := range byEntry[entry] {
			node := nodes[link.NodeID]
			node.Conflict = node.Conflict || link.Conflict
			if !seen[link.DefinitionID] && link.Index > 0 && link.Index <= len(saved.Input.Records) {
				row := saved.Input.Records[link.Index-1]
				if row.Index == link.Index && row.State == source.Complete && row.Connection != nil {
					node.Definitions = append(node.Definitions, Definition{ID: link.DefinitionID, Name: row.Name, Connection: *row.Connection})
					seen[link.DefinitionID] = true
				}
			}
			nodes[link.NodeID] = node
		}
	}
	return unresolved, nil
}
