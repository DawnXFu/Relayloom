package configurations_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"relayloom/internal/application/configurations"
	"relayloom/internal/domain/generation"
	"relayloom/internal/domain/resources"
)

type savedDefinition struct {
	config   resources.Configuration
	previous *resources.Configuration
}

type fakeDraftPorts struct {
	configs     map[string]resources.Configuration
	policies    map[string]resources.RoutingPolicy
	dns         map[string]resources.DnsPolicy
	policyList  []resources.RoutingPolicy
	catalog     resources.WorkspaceCatalog
	revision    int64
	saveErr     error
	deleteErr   error
	catalogErr  error
	saved       []savedDefinition
	committed   []configurations.ConfigurationImportCommit
	deleted     []string
	deleteSeen  int64
	nextSavedID string
}

func newFakeDraftPorts() *fakeDraftPorts {
	return &fakeDraftPorts{
		configs:     map[string]resources.Configuration{},
		policies:    map[string]resources.RoutingPolicy{},
		dns:         map[string]resources.DnsPolicy{},
		catalog:     resources.WorkspaceCatalog{Identities: map[string]resources.Identity{}, SourceNodes: map[string][]string{}},
		nextSavedID: "100",
	}
}

func (p *fakeDraftPorts) Configurations(context.Context) ([]resources.Configuration, error) {
	items := make([]resources.Configuration, 0, len(p.configs))
	for _, item := range p.configs {
		items = append(items, item)
	}
	return items, nil
}

func (p *fakeDraftPorts) WorkspaceCatalog(context.Context) (resources.WorkspaceCatalog, error) {
	if p.catalogErr != nil {
		return resources.WorkspaceCatalog{}, p.catalogErr
	}
	return p.catalog, nil
}

func (p *fakeDraftPorts) RuleSets(context.Context) ([]resources.RuleSet, error) { return nil, nil }

func (p *fakeDraftPorts) RuleSetExists(context.Context, string) (bool, error) { return false, nil }

func (p *fakeDraftPorts) RoutingPolicy(_ context.Context, id string) (resources.RoutingPolicy, error) {
	policy, ok := p.policies[id]
	if !ok {
		return resources.RoutingPolicy{}, configurations.ErrNotFound
	}
	return policy, nil
}

func (p *fakeDraftPorts) DnsPolicy(_ context.Context, id string) (resources.DnsPolicy, error) {
	policy, ok := p.dns[id]
	if !ok {
		return resources.DnsPolicy{}, configurations.ErrNotFound
	}
	return policy, nil
}

func (p *fakeDraftPorts) GenerationState(context.Context, string) (generation.State, error) {
	return generation.State{}, nil
}

func (p *fakeDraftPorts) Configuration(_ context.Context, id string) (resources.Configuration, error) {
	config, ok := p.configs[id]
	if !ok {
		return resources.Configuration{}, configurations.ErrNotFound
	}
	return config, nil
}

func (p *fakeDraftPorts) RoutingPolicies(context.Context) ([]resources.RoutingPolicy, error) {
	return p.policyList, nil
}

func (p *fakeDraftPorts) Revision(context.Context) (int64, error) { return p.revision, nil }

func (p *fakeDraftPorts) SaveConfiguration(_ context.Context, config resources.Configuration, previous *resources.Configuration) (resources.Configuration, error) {
	if p.saveErr != nil {
		return resources.Configuration{}, p.saveErr
	}
	config.Revision = p.nextSavedID
	p.configs[config.ID] = config
	p.saved = append(p.saved, savedDefinition{config: config, previous: previous})
	return config, nil
}

func (p *fakeDraftPorts) CommitConfigurationImport(_ context.Context, commit configurations.ConfigurationImportCommit) (resources.Configuration, error) {
	if p.saveErr != nil {
		return resources.Configuration{}, p.saveErr
	}
	p.committed = append(p.committed, commit)
	config := commit.Configuration
	config.Revision = p.nextSavedID
	p.configs[config.ID] = config
	return config, nil
}

func (p *fakeDraftPorts) DeleteConfiguration(_ context.Context, id string, expectedSeq int64) (string, error) {
	if p.deleteErr != nil {
		return "", p.deleteErr
	}
	p.deleted = append(p.deleted, id)
	p.deleteSeen = expectedSeq
	delete(p.configs, id)
	return "9", nil
}

func newDraftService(ports *fakeDraftPorts, refreshing func(string) bool) *configurations.DraftService {
	counter := 0
	return configurations.NewDraftService(ports, func() (string, error) {
		counter++
		return fmt.Sprintf("id-%d", counter), nil
	}, refreshing)
}

func TestSaveCreatesDefinitionAndKeepsTargetOrder(t *testing.T) {
	ports := newFakeDraftPorts()
	service := newDraftService(ports, nil)
	saved, failed := service.Save(t.Context(), resources.Configuration{
		Name:    "Main",
		Targets: []resources.Target{{Format: "mihomo"}, {Format: "uri_base64"}},
	}, "", false)
	if failed != nil {
		t.Fatalf("unexpected failure: %+v", failed)
	}
	if saved.ID != "id-1" || saved.Revision != "100" {
		t.Fatalf("unexpected identity or revision: %+v", saved)
	}
	if len(saved.Targets) != 2 || saved.Targets[0].ID != "id-2" || saved.Targets[1].ID != "id-3" ||
		saved.Targets[0].Format != "mihomo" || saved.Targets[1].Format != "uri_base64" {
		t.Fatalf("target identity or order changed: %+v", saved.Targets)
	}
	if saved.Snapshot == nil {
		t.Fatal("new definition without a scope did not get a snapshot")
	}
	if len(ports.saved) != 1 || ports.saved[0].previous != nil {
		t.Fatalf("unexpected write: %+v", ports.saved)
	}
}

func TestSaveRejectsStaleRevisionUnknownTargetAndManagedEdit(t *testing.T) {
	ports := newFakeDraftPorts()
	old := resources.Configuration{
		ID: "cfg-1", Name: "Stored", Revision: "5",
		Groups:  []resources.Group{{ID: "g1", Name: "Managed"}},
		Targets: []resources.Target{{ID: "t1", Format: "mihomo"}},
	}
	ports.configs[old.ID] = old
	service := newDraftService(ports, nil)

	stale := old
	if _, failed := service.Save(t.Context(), stale, "4", false); failed == nil || failed.Kind != configurations.FailureRevisionConflict {
		t.Fatalf("stale revision was accepted: %+v", failed)
	}

	unknown := old
	unknown.Targets = []resources.Target{{ID: "t9", Format: "mihomo"}}
	if _, failed := service.Save(t.Context(), unknown, "5", false); failed == nil || failed.Kind != configurations.FailureInvalidTarget {
		t.Fatalf("unknown target was accepted: %+v", failed)
	}

	ports.configs[old.ID] = resources.Configuration{
		ID: "cfg-1", Name: "Stored", Revision: "5",
		Groups: []resources.Group{{ID: "g1", Name: "Managed"}},
		Snapshot: &resources.ConfigurationSnapshot{
			Bindings: []resources.UpstreamBinding{{Kind: "group", LocalID: "g1", Managed: true}},
		},
		Targets: []resources.Target{{ID: "t1", Format: "mihomo"}},
	}
	managed := ports.configs[old.ID]
	managed.Groups = []resources.Group{{ID: "g1", Name: "Renamed"}}
	if _, failed := service.Save(t.Context(), managed, "5", false); failed == nil || failed.Kind != configurations.FailureTakeOver {
		t.Fatalf("managed group edit was accepted: %+v", failed)
	}
}

func TestSaveConfirmationDropsRemovedTargetsAndOrphanPreferences(t *testing.T) {
	ports := newFakeDraftPorts()
	old := resources.Configuration{
		ID: "cfg-1", Name: "Stored", Revision: "5",
		Targets: []resources.Target{{ID: "t1", Format: "mihomo"}, {ID: "t2", Format: "singbox"}},
		ConnectionPreferences: []resources.ConnectionPreference{
			{TargetID: "t1", NodeID: "n1", DefinitionID: "d1"},
			{TargetID: "t2", NodeID: "n2", DefinitionID: "d2"},
		},
	}
	ports.configs[old.ID] = old
	service := newDraftService(ports, nil)
	draft := old
	draft.Targets = []resources.Target{{ID: "t2", Format: "singbox"}}

	if _, failed := service.Save(t.Context(), draft, "5", false); failed == nil || failed.Kind != configurations.FailureConfirmationRequired {
		t.Fatalf("target removal did not require confirmation: %+v", failed)
	}
	saved, failed := service.Save(t.Context(), draft, "5", true)
	if failed != nil {
		t.Fatalf("confirmed save failed: %+v", failed)
	}
	if len(saved.Targets) != 1 || saved.Targets[0].ID != "t2" {
		t.Fatalf("target order or removal changed: %+v", saved.Targets)
	}
	if len(saved.ConnectionPreferences) != 1 || saved.ConnectionPreferences[0].TargetID != "t2" {
		t.Fatalf("confirmed save kept the wrong preferences: %+v", saved.ConnectionPreferences)
	}

	draft = saved
	draft.Targets = nil
	saved, failed = service.Save(t.Context(), draft, "100", true)
	if failed != nil {
		t.Fatalf("confirmed full target removal failed: %+v", failed)
	}
	if len(saved.ConnectionPreferences) != 0 {
		t.Fatalf("orphan preferences survived: %+v", saved.ConnectionPreferences)
	}
}

func TestSaveRejectsMissingPolicyReferenceAndReportsWriteFailure(t *testing.T) {
	ports := newFakeDraftPorts()
	service := newDraftService(ports, nil)
	draft := resources.Configuration{Name: "Main", RoutingPolicyRef: "rp-missing"}
	if _, failed := service.Save(t.Context(), draft, "", false); failed == nil ||
		failed.Kind != configurations.FailureInvalidReference || failed.Field != "routingPolicyRef" {
		t.Fatalf("missing routing policy was accepted: %+v", failed)
	}
	ports.policies["rp-1"] = resources.RoutingPolicy{ID: "rp-1", Name: "Policy"}
	ports.saveErr = errors.New("synthetic write failure")
	if _, failed := service.Save(t.Context(), resources.Configuration{Name: "Main", RoutingPolicyRef: "rp-1"}, "", false); failed == nil ||
		failed.Kind != configurations.FailureWrite {
		t.Fatalf("write failure was not reported: %+v", failed)
	}
}

func TestSaveReportsValidationIssues(t *testing.T) {
	ports := newFakeDraftPorts()
	service := newDraftService(ports, nil)
	if _, failed := service.Save(t.Context(), resources.Configuration{Name: ""}, "", false); failed == nil ||
		failed.Kind != configurations.FailureValidation || failed.Validation == nil || failed.Validation.Code() != "INVALID_INPUT" {
		t.Fatalf("invalid definition was accepted: %+v", failed)
	}
}

func TestSaveRejectsWhileRefreshIsInFlight(t *testing.T) {
	ports := newFakeDraftPorts()
	old := resources.Configuration{ID: "cfg-1", Name: "Stored", Revision: "5"}
	ports.configs[old.ID] = old
	service := newDraftService(ports, func(id string) bool { return id == "cfg-1" })
	if _, failed := service.Save(t.Context(), old, "5", false); failed == nil ||
		failed.Kind != configurations.FailureUpdating || failed.Revision != "5" {
		t.Fatalf("in-flight refresh was not reported: %+v", failed)
	}
}

func TestPreviewImpactAndDeleteUseTheStoredAggregate(t *testing.T) {
	ports := newFakeDraftPorts()
	old := resources.Configuration{
		ID: "cfg-1", Name: "Stored", Revision: "5",
		Groups:  []resources.Group{{ID: "g1", Name: "Group", Members: []resources.Ref{{Kind: "builtin", ID: "DIRECT"}}}},
		Targets: []resources.Target{{ID: "t1", Format: "mihomo"}, {ID: "t2", Format: "singbox"}},
	}
	ports.configs[old.ID] = old
	ports.policyList = []resources.RoutingPolicy{
		{ID: "rp-own", ConfigID: "cfg-1", ExplicitUpstream: true, Origin: &resources.PolicyOrigin{SourceConfigID: "cfg-1"}},
		{ID: "rp-child", ConfigID: "cfg-2", ExplicitUpstream: true, Origin: &resources.PolicyOrigin{SourceConfigID: "cfg-1"}},
	}
	service := newDraftService(ports, nil)

	next := old
	next.Targets = nil
	impact, failed := service.PreviewImpact(t.Context(), next, "5")
	if failed != nil {
		t.Fatalf("impact preview failed: %+v", failed)
	}
	if !slices.Equal(impact.RemovedTargets, []string{"t1", "t2"}) {
		t.Fatalf("unexpected impact: %+v", impact)
	}

	deletion, failed := service.PreviewDelete(t.Context(), "cfg-1", "5")
	if failed != nil {
		t.Fatalf("delete preview failed: %+v", failed)
	}
	if !slices.Equal(deletion.Dependents, []string{"cfg-2"}) || !slices.Equal(deletion.RemovedTargets, []string{"t1", "t2"}) {
		t.Fatalf("unexpected delete impact: %+v", deletion)
	}
	if deletion.Definition.ID != "cfg-1" || deletion.Definition.Revision != "5" {
		t.Fatalf("delete preview did not carry the stored definition: %+v", deletion.Definition)
	}
}

func TestDeleteUsesCurrentRevisionAndReportsFailures(t *testing.T) {
	ports := newFakeDraftPorts()
	ports.revision = 7
	service := newDraftService(ports, nil)
	sequence, failed := service.Delete(t.Context(), "cfg-1")
	if failed != nil || sequence != "9" || ports.deleteSeen != 7 || !slices.Equal(ports.deleted, []string{"cfg-1"}) {
		t.Fatalf("delete did not confirm against the current revision: %+v %v", ports, failed)
	}
	ports.deleteErr = errors.New("synthetic delete failure")
	if _, failed := service.Delete(t.Context(), "cfg-1"); failed == nil || failed.Kind != configurations.FailureDeleteWrite {
		t.Fatalf("delete failure was not reported: %+v", failed)
	}
}

func TestEffectiveScopeAndBindingPreviewShareOneExpansion(t *testing.T) {
	ports := newFakeDraftPorts()
	ports.catalog.Identities["n1"] = resources.Identity{Kind: "proxy_node"}
	ports.configs["cfg-1"] = resources.Configuration{
		ID: "cfg-1", Name: "Stored", Revision: "5",
		Scope:  []resources.Ref{{Kind: "node", ID: "n1"}},
		Groups: []resources.Group{{ID: "g1", Name: "Group", Members: []resources.Ref{{Kind: "node", ID: "n1"}}}},
	}
	service := newDraftService(ports, nil)
	scope, failed := service.EffectiveScope(t.Context(), "cfg-1")
	if failed != nil {
		t.Fatalf("scope read failed: %+v", failed)
	}
	if !slices.Equal(scope.Nodes, []string{"n1"}) || !slices.Contains(scope.Groups, "g1") {
		t.Fatalf("unexpected scope: %+v", scope)
	}
	candidates, failed := service.PreviewBindings(t.Context(), "cfg-1", []resources.Ref{{Kind: "node", ID: "n1"}}, nil)
	if failed != nil {
		t.Fatalf("binding preview failed: %+v", failed)
	}
	for _, want := range []resources.Ref{{Kind: "builtin", ID: "DIRECT"}, {Kind: "builtin", ID: "REJECT"}, {Kind: "node", ID: "n1"}} {
		if !slices.Contains(candidates, want) {
			t.Fatalf("binding preview omitted %v: %v", want, candidates)
		}
	}
	if _, failed := service.PreviewBindings(t.Context(), "cfg-1", []resources.Ref{{Kind: "node", ID: "missing"}}, nil); failed == nil ||
		failed.Kind != configurations.FailureValidation {
		t.Fatalf("invalid draft scope was accepted: %+v", failed)
	}
}

func TestNormalizeTargetIDsIsSharedAndKeepsOrder(t *testing.T) {
	previous := &resources.Configuration{Targets: []resources.Target{{ID: "t1", Format: "mihomo"}}}
	targets := []resources.Target{{ID: "t1", Format: "mihomo"}, {Format: "singbox"}, {Format: "uri_base64"}}
	next := 0
	if err := configurations.NormalizeTargetIDs(targets, previous, func() (string, error) {
		next++
		return fmt.Sprintf("new-%d", next), nil
	}); err != nil {
		t.Fatal(err)
	}
	if targets[0].ID != "t1" || targets[1].ID != "new-1" || targets[2].ID != "new-2" ||
		targets[0].Format != "mihomo" || targets[1].Format != "singbox" || targets[2].Format != "uri_base64" {
		t.Fatalf("shared normalization changed identity or order: %+v", targets)
	}
	if err := configurations.NormalizeTargetIDs([]resources.Target{{ID: "unknown", Format: "mihomo"}}, previous,
		func() (string, error) { return "", nil }); !errors.Is(err, configurations.ErrInvalidTargetIdentity) {
		t.Fatalf("unknown target was accepted: %v", err)
	}
	if err := configurations.NormalizeTargetIDs([]resources.Target{{Format: "mihomo"}}, previous,
		func() (string, error) { return "", errors.New("no identity") }); !errors.Is(err, configurations.ErrTargetIdentityAllocate) {
		t.Fatalf("allocation failure was not reported: %v", err)
	}
}

func TestStoredReadFailureIsNotNotFound(t *testing.T) {
	ports := newFakeDraftPorts()
	ports.configs["cfg-1"] = resources.Configuration{ID: "cfg-1", Name: "Stored", Revision: "5"}
	service := newDraftService(ports, nil)
	if _, failed := service.PreviewImpact(t.Context(), resources.Configuration{ID: "missing", Name: "Draft"}, "5"); failed == nil ||
		failed.Kind != configurations.FailureNotFound {
		t.Fatalf("missing definition was not reported: %+v", failed)
	}
	if _, failed := service.PreviewImpact(t.Context(), resources.Configuration{ID: "cfg-1", Name: "Draft"}, "4"); failed == nil ||
		failed.Kind != configurations.FailureRevisionConflict {
		t.Fatalf("stale preview revision was not reported: %+v", failed)
	}
}
