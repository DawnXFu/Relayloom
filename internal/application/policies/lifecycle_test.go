package policies_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"testing"

	"relayloom/internal/application/policies"
	"relayloom/internal/domain/resources"
)

type fakeRepos struct {
	configs     map[string]resources.Configuration
	routing     map[string]resources.RoutingPolicy
	dns         map[string]resources.DnsPolicy
	ruleSets    map[string]resources.RuleSet
	catalog     resources.WorkspaceCatalog
	saveRouting error
	saveDns     error
	saveSet     error
	// saveSetRefuse rejects one specific rule-set write, so a batch can fail
	// after its earlier members already committed.
	saveSetRefuse func(resources.RuleSet) error
	saveConfig    error
	deleteErr     error
	savedConfig   []resources.Configuration
	deleted       []string
	sequence      int
}

func newFakeRepos() *fakeRepos {
	return &fakeRepos{
		configs:  map[string]resources.Configuration{},
		routing:  map[string]resources.RoutingPolicy{},
		dns:      map[string]resources.DnsPolicy{},
		ruleSets: map[string]resources.RuleSet{},
		catalog:  resources.WorkspaceCatalog{Identities: map[string]resources.Identity{}, SourceNodes: map[string][]string{}},
	}
}

func (r *fakeRepos) Configurations(context.Context) ([]resources.Configuration, error) {
	ids := make([]string, 0, len(r.configs))
	for id := range r.configs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]resources.Configuration, 0, len(ids))
	for _, id := range ids {
		out = append(out, r.configs[id])
	}
	return out, nil
}

func (r *fakeRepos) ConfigurationByID(_ context.Context, id string) (resources.Configuration, error) {
	cfg, ok := r.configs[id]
	if !ok {
		return resources.Configuration{}, policies.ErrNotFound
	}
	return cfg, nil
}

func (r *fakeRepos) SaveConfiguration(_ context.Context, config resources.Configuration, _ *resources.Configuration) (resources.Configuration, error) {
	if r.saveConfig != nil {
		return resources.Configuration{}, r.saveConfig
	}
	config.Revision = fmt.Sprintf("cfg-%d", r.next())
	r.configs[config.ID] = config
	r.savedConfig = append(r.savedConfig, config)
	return config, nil
}

func (r *fakeRepos) WorkspaceCatalog(context.Context) (resources.WorkspaceCatalog, error) {
	return r.catalog, nil
}

func (r *fakeRepos) RoutingPolicies(context.Context) ([]resources.RoutingPolicy, error) {
	ids := make([]string, 0, len(r.routing))
	for id := range r.routing {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]resources.RoutingPolicy, 0, len(ids))
	for _, id := range ids {
		out = append(out, r.routing[id])
	}
	return out, nil
}

func (r *fakeRepos) RoutingPolicy(_ context.Context, id string) (resources.RoutingPolicy, error) {
	item, ok := r.routing[id]
	if !ok {
		return resources.RoutingPolicy{}, policies.ErrNotFound
	}
	return item, nil
}

func (r *fakeRepos) SaveRoutingPolicy(_ context.Context, policy resources.RoutingPolicy, _ *resources.RoutingPolicy) (resources.RoutingPolicy, error) {
	if r.saveRouting != nil {
		return resources.RoutingPolicy{}, r.saveRouting
	}
	policy.Revision = fmt.Sprintf("rp-%d", r.next())
	r.routing[policy.ID] = policy
	return policy, nil
}

func (r *fakeRepos) DeleteRoutingPolicy(_ context.Context, id string, _ int64) (string, error) {
	if r.deleteErr != nil {
		return "", r.deleteErr
	}
	delete(r.routing, id)
	r.deleted = append(r.deleted, id)
	return fmt.Sprintf("del-%d", r.next()), nil
}

func (r *fakeRepos) DnsPolicies(context.Context) ([]resources.DnsPolicy, error) {
	ids := make([]string, 0, len(r.dns))
	for id := range r.dns {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]resources.DnsPolicy, 0, len(ids))
	for _, id := range ids {
		out = append(out, r.dns[id])
	}
	return out, nil
}

func (r *fakeRepos) DnsPolicy(_ context.Context, id string) (resources.DnsPolicy, error) {
	item, ok := r.dns[id]
	if !ok {
		return resources.DnsPolicy{}, policies.ErrNotFound
	}
	return item, nil
}

func (r *fakeRepos) SaveDnsPolicy(_ context.Context, policy resources.DnsPolicy, _ *resources.DnsPolicy) (resources.DnsPolicy, error) {
	if r.saveDns != nil {
		return resources.DnsPolicy{}, r.saveDns
	}
	policy.Revision = fmt.Sprintf("dns-%d", r.next())
	r.dns[policy.ID] = policy
	return policy, nil
}

func (r *fakeRepos) DeleteDnsPolicy(_ context.Context, id string, _ int64) (string, error) {
	if r.deleteErr != nil {
		return "", r.deleteErr
	}
	delete(r.dns, id)
	r.deleted = append(r.deleted, id)
	return fmt.Sprintf("del-%d", r.next()), nil
}

func (r *fakeRepos) RuleSets(context.Context) ([]resources.RuleSet, error) {
	ids := make([]string, 0, len(r.ruleSets))
	for id := range r.ruleSets {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]resources.RuleSet, 0, len(ids))
	for _, id := range ids {
		out = append(out, r.ruleSets[id])
	}
	return out, nil
}

func (r *fakeRepos) RuleSetByID(_ context.Context, id string) (resources.RuleSet, error) {
	item, ok := r.ruleSets[id]
	if !ok {
		return resources.RuleSet{}, policies.ErrNotFound
	}
	return item, nil
}

func (r *fakeRepos) SaveRuleSet(_ context.Context, set resources.RuleSet, _ *resources.RuleSet) (resources.RuleSet, error) {
	if r.saveSet != nil {
		return resources.RuleSet{}, r.saveSet
	}
	if r.saveSetRefuse != nil {
		if err := r.saveSetRefuse(set); err != nil {
			return resources.RuleSet{}, err
		}
	}
	set.Revision = fmt.Sprintf("rs-%d", r.next())
	r.ruleSets[set.ID] = set
	return set, nil
}

func (r *fakeRepos) DeleteRuleSet(_ context.Context, id string, _ int64) (string, error) {
	if r.deleteErr != nil {
		return "", r.deleteErr
	}
	delete(r.ruleSets, id)
	r.deleted = append(r.deleted, id)
	return fmt.Sprintf("del-%d", r.next()), nil
}

func (r *fakeRepos) next() int {
	r.sequence++
	return r.sequence
}

func newPolicyService(repos *fakeRepos) *policies.Service {
	ids := 0
	return policies.NewService(repos, func() string {
		ids++
		return fmt.Sprintf("id-%d", ids)
	})
}

func directRef() resources.Ref { return resources.Ref{Kind: "builtin", ID: "DIRECT"} }

func routingRule(name string, ruleSets ...string) resources.RoutingRule {
	return resources.RoutingRule{Name: name, RuleSetIDs: ruleSets, Outbound: directRef()}
}

func finalRule() resources.RoutingRule {
	return resources.RoutingRule{Name: "Final", Final: true, Outbound: directRef()}
}

func TestSaveRoutingPolicyCreateAttachesOwnerAndPreservesRuleOrder(t *testing.T) {
	repos := newFakeRepos()
	repos.ruleSets["rs1"] = resources.RuleSet{ID: "rs1", Name: "One", SourceKind: "manual"}
	repos.ruleSets["rs2"] = resources.RuleSet{ID: "rs2", Name: "Two", SourceKind: "manual"}
	repos.configs["cfg-1"] = resources.Configuration{ID: "cfg-1", Name: "Owner", Revision: "cfg-old"}
	service := newPolicyService(repos)

	saved, failure := service.SaveRoutingPolicy(t.Context(), resources.RoutingPolicy{
		ConfigID: "cfg-1", Name: "  Main  ", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{routingRule("A", "rs1", "rs2"), finalRule()},
	}, "", true)
	if failure != nil {
		t.Fatalf("save failed: %+v", failure)
	}
	if saved.Policy.ID != "id-1" || saved.Policy.Name != "Main" || saved.Policy.Revision == "" {
		t.Fatalf("unexpected saved policy: %+v", saved.Policy)
	}
	if len(saved.Policy.LocalRules) != 2 || saved.Policy.LocalRules[0].Name != "A" ||
		saved.Policy.LocalRules[0].ID != "id-2" || saved.Policy.LocalRules[1].ID != "id-3" ||
		!saved.Policy.LocalRules[1].Final {
		t.Fatalf("rule order or identity changed: %+v", saved.Policy.LocalRules)
	}
	if !slices.Equal(saved.Policy.LocalRules[0].RuleSetIDs, []string{"rs1", "rs2"}) {
		t.Fatalf("rule-set order changed: %+v", saved.Policy.LocalRules[0].RuleSetIDs)
	}
	if saved.OwnerConfiguration == nil || saved.OwnerConfiguration.RoutingPolicyRef != saved.Policy.ID {
		t.Fatalf("owner configuration was not re-pointed: %+v", saved.OwnerConfiguration)
	}
	if repos.configs["cfg-1"].RoutingPolicyRef != saved.Policy.ID {
		t.Fatal("owner configuration was not stored")
	}
}

func TestSaveRoutingPolicyReportsConflictAndValidation(t *testing.T) {
	repos := newFakeRepos()
	repos.ruleSets["rs1"] = resources.RuleSet{ID: "rs1", Name: "One", SourceKind: "manual"}
	existing := resources.RoutingPolicy{ID: "rp-1", Name: "Stored", Revision: "rp-old", Mode: resources.RoutingReplace, LocalRules: []resources.RoutingRule{withID("r1", finalRule())}}
	repos.routing[existing.ID] = existing
	service := newPolicyService(repos)

	if _, failure := service.SaveRoutingPolicy(t.Context(), existing, "wrong", false); failure == nil ||
		failure.Code != policies.CodeRevisionConflict || failure.CurrentRevision != "rp-old" {
		t.Fatalf("stale revision was accepted: %+v", failure)
	}
	if _, failure := service.SaveRoutingPolicy(t.Context(), resources.RoutingPolicy{
		Name: "No final", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{routingRule("A", "rs1")},
	}, "", true); failure == nil || failure.Validation == nil || failure.Validation.Code() != "FINAL_CLASSIFICATION_REQUIRED" {
		t.Fatalf("missing fallback rule was accepted: %+v", failure)
	}
	if _, failure := service.SaveRoutingPolicy(t.Context(), resources.RoutingPolicy{
		Name: "Missing ref", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{routingRule("A", "rs-missing"), finalRule()},
	}, "", true); failure == nil || failure.Validation == nil || failure.Validation.Code() != "INVALID_REFERENCE" {
		t.Fatalf("missing rule set was accepted: %+v", failure)
	}
	repos.saveRouting = policies.ErrRevisionConflict
	if _, failure := service.SaveRoutingPolicy(t.Context(), existing, "rp-old", false); failure == nil ||
		failure.Code != policies.CodeRevisionConflict || failure.CurrentRevision != "" {
		t.Fatalf("write-time conflict shape changed: %+v", failure)
	}
}

func TestSaveDnsPolicyKeepsMultiRuleSetMatchesAndRejectsMissingReference(t *testing.T) {
	repos := newFakeRepos()
	repos.ruleSets["rs1"] = resources.RuleSet{ID: "rs1", Name: "One", SourceKind: "manual"}
	repos.ruleSets["rs2"] = resources.RuleSet{ID: "rs2", Name: "Two", SourceKind: "manual"}
	service := newPolicyService(repos)
	policy := func(matches ...resources.DNSMatch) resources.DnsPolicy {
		return resources.DnsPolicy{
			Name: "DNS", Mode: resources.DNSLocal,
			LocalDNS: resources.DNSDefinition{
				Enabled: true, DefaultResolverID: "r1",
				Resolvers: []resources.DNSResolver{{ID: "r1", Name: "Primary", Protocol: "udp", Address: "1.1.1.1", Outbound: ptr(directRef())}},
				Matches:   matches,
			},
		}
	}
	saved, failure := service.SaveDnsPolicy(t.Context(), policy(
		resources.DNSMatch{RuleSetIDs: []string{"rs1", "rs2"}, ResolverID: "r1"},
	), "", true)
	if failure != nil {
		t.Fatalf("dns save failed: %+v", failure)
	}
	if len(saved.Policy.LocalDNS.Matches) != 1 || !slices.Equal(saved.Policy.LocalDNS.Matches[0].RuleSetIDs, []string{"rs1", "rs2"}) {
		t.Fatalf("multi rule-set match lost its order: %+v", saved.Policy.LocalDNS.Matches)
	}
	if saved.Policy.LocalDNS.Resolvers[0].ID != "r1" {
		t.Fatalf("stored resolver identity changed: %+v", saved.Policy.LocalDNS.Resolvers)
	}
	if _, failure := service.SaveDnsPolicy(t.Context(), policy(
		resources.DNSMatch{RuleSetIDs: []string{"rs-missing"}, ResolverID: "r1"},
	), "", true); failure == nil || failure.Validation == nil || failure.Validation.Code() != "INVALID_REFERENCE" {
		t.Fatalf("missing DNS rule set was accepted: %+v", failure)
	}
}

func TestCopyPoliciesFlattenEffectiveModes(t *testing.T) {
	repos := newFakeRepos()
	repos.ruleSets["rs1"] = resources.RuleSet{ID: "rs1", Name: "One", SourceKind: "manual"}
	repos.ruleSets["rs2"] = resources.RuleSet{ID: "rs2", Name: "Two", SourceKind: "manual"}
	origin := &resources.PolicyOrigin{SourceConfigID: "cfg-src", OriginID: "origin"}
	repos.routing["rp-src"] = resources.RoutingPolicy{
		ID: "rp-src", Name: "Follow", Mode: resources.PolicyFollow, Revision: "rp-1", Origin: origin,
		SubscriptionRules: []resources.RoutingRule{{ID: "sub", Name: "Sub", Final: true, Outbound: directRef()}},
	}
	repos.dns["dns-src"] = resources.DnsPolicy{
		ID: "dns-src", Name: "Follow DNS", Mode: resources.PolicyFollow, Revision: "dns-1", Origin: origin,
		SubscriptionDNS: resources.DNSDefinition{
			Enabled: true, DefaultResolverID: "s1",
			Resolvers: []resources.DNSResolver{{ID: "s1", Name: "Sub", Protocol: "udp", Address: "9.9.9.9"}},
			Matches:   []resources.DNSMatch{{RuleSetIDs: []string{"rs1", "rs2"}, ResolverID: "s1"}},
		},
	}
	repos.ruleSets["rs-src"] = resources.RuleSet{ID: "rs-src", Name: "Source", SourceKind: "manual", Category: "cat", BuiltinKey: "builtin", Revision: "rs-1", Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "example.com"}}}
	service := newPolicyService(repos)

	copiedRouting, failure := service.CopyRoutingPolicy(t.Context(), "rp-src", "Copy Routing")
	if failure != nil {
		t.Fatalf("routing copy failed: %+v", failure)
	}
	if copiedRouting.Mode != resources.RoutingReplace || len(copiedRouting.LocalRules) != 1 || copiedRouting.ID == "rp-src" {
		t.Fatalf("routing copy was not flattened: %+v", copiedRouting)
	}
	copiedDNS, failure := service.CopyDnsPolicy(t.Context(), "dns-src", "Copy DNS")
	if failure != nil {
		t.Fatalf("dns copy failed: %+v", failure)
	}
	if copiedDNS.Mode != resources.DNSLocal || !slices.Equal(copiedDNS.LocalDNS.Matches[0].RuleSetIDs, []string{"rs1", "rs2"}) {
		t.Fatalf("dns copy did not keep the effective matches: %+v", copiedDNS)
	}
	copiedSet, failure := service.CopyRuleSet(t.Context(), "rs-src", "Copy Set")
	if failure != nil {
		t.Fatalf("rule set copy failed: %+v", failure)
	}
	if copiedSet.ID == "rs-src" || copiedSet.BuiltinKey != "" || len(copiedSet.Atoms) != 1 || copiedSet.Revision == "" {
		t.Fatalf("rule set copy kept source identity: %+v", copiedSet)
	}
}

func TestSaveRuleSetPreservesBuiltinKeyAndCategoryOnUpdate(t *testing.T) {
	repos := newFakeRepos()
	repos.ruleSets["rs-1"] = resources.RuleSet{
		ID: "rs-1", Name: "Old", SourceKind: "manual", Category: "cat", BuiltinKey: "builtin", Revision: "rs-old",
		Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "old.example"}},
	}
	service := newPolicyService(repos)
	if _, failure := service.SaveRuleSet(t.Context(), resources.RuleSet{
		ID: "rs-1", Name: "New", SourceKind: "manual", Category: "ignored", Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "new.example"}},
	}, "wrong", false); failure == nil || failure.Code != policies.CodeRevisionConflict || failure.CurrentRevision != "rs-old" {
		t.Fatalf("stale rule set revision was accepted: %+v", failure)
	}
	saved, failure := service.SaveRuleSet(t.Context(), resources.RuleSet{
		ID: "rs-1", Name: " New ", SourceKind: "manual", Category: "ignored", Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "new.example"}},
	}, "rs-old", false)
	if failure != nil {
		t.Fatalf("rule set update failed: %+v", failure)
	}
	if saved.Name != "New" || saved.Category != "cat" || saved.BuiltinKey != "builtin" {
		t.Fatalf("update lost stored identity: %+v", saved)
	}
	created, failure := service.SaveRuleSet(t.Context(), resources.RuleSet{Name: "  Fresh  ", Category: "  Cat  ", SourceKind: "manual"}, "", true)
	if failure != nil || created.Name != "Fresh" || created.Category != "Cat" {
		t.Fatalf("create did not trim name and category: %+v %+v", created, failure)
	}
	repos.ruleSets["rs-2"] = resources.RuleSet{ID: "rs-2", Name: "Already", SourceKind: "manual", Category: "Cat"}
	changed, failure := service.SetRuleSetCategory(t.Context(), []string{"rs-1", "rs-2"}, "Cat")
	if failure != nil || len(changed) != 1 || changed[0].ID != "rs-1" {
		t.Fatalf("category change reported the wrong sets: %+v %+v", changed, failure)
	}
}

func TestSetRuleSetCategoryKeepsCommittedSetsWhenALaterWriteFails(t *testing.T) {
	repos := newFakeRepos()
	repos.ruleSets["rs-1"] = resources.RuleSet{ID: "rs-1", Name: "One", SourceKind: "manual", Category: "old", Revision: "rs-1"}
	repos.ruleSets["rs-2"] = resources.RuleSet{ID: "rs-2", Name: "Two", SourceKind: "manual", Category: "old", Revision: "rs-2"}
	repos.saveSetRefuse = func(set resources.RuleSet) error {
		if set.ID == "rs-2" {
			return errors.New("synthetic write failure")
		}
		return nil
	}
	service := newPolicyService(repos)

	changed, failure := service.SetRuleSetCategory(t.Context(), []string{"rs-1", "rs-2"}, "Cat")
	if failure == nil || failure.Code != policies.CodeSaveFailed {
		t.Fatalf("mid-batch write failure was not reported: %+v", failure)
	}
	if len(changed) != 1 || changed[0].ID != "rs-1" || changed[0].Category != "Cat" {
		t.Fatalf("committed set was dropped from the partial result: %+v", changed)
	}
	if repos.ruleSets["rs-1"].Category != "Cat" {
		t.Fatalf("first set was not stored before the failure: %+v", repos.ruleSets["rs-1"])
	}
	if repos.ruleSets["rs-2"].Category != "old" {
		t.Fatalf("refused set was written anyway: %+v", repos.ruleSets["rs-2"])
	}
}

func TestSetRuleSetCategoryReportsNothingWhenTheFirstSetFails(t *testing.T) {
	repos := newFakeRepos()
	repos.ruleSets["rs-1"] = resources.RuleSet{ID: "rs-1", Name: "One", SourceKind: "manual", Category: "old", Revision: "rs-1"}
	repos.ruleSets["rs-2"] = resources.RuleSet{ID: "rs-2", Name: "Two", SourceKind: "manual", Category: "old", Revision: "rs-2"}
	repos.saveSetRefuse = func(resources.RuleSet) error { return policies.ErrRevisionConflict }
	service := newPolicyService(repos)

	changed, failure := service.SetRuleSetCategory(t.Context(), []string{"rs-1", "rs-2"}, "Cat")
	if failure == nil || failure.Code != policies.CodeRevisionConflict {
		t.Fatalf("first-set conflict was not reported: %+v", failure)
	}
	if len(changed) != 0 {
		t.Fatalf("a batch that stored nothing reported changes: %+v", changed)
	}
	for _, id := range []string{"rs-1", "rs-2"} {
		if repos.ruleSets[id].Category != "old" {
			t.Fatalf("set %s changed after a refused first write: %+v", id, repos.ruleSets[id])
		}
	}
}

func TestPreviewDeletePlansListUsageAndTargets(t *testing.T) {
	repos := newFakeRepos()
	repos.ruleSets["rs-1"] = resources.RuleSet{ID: "rs-1", Name: "Set", SourceKind: "manual", Revision: "rs-1"}
	repos.routing["rp-1"] = resources.RoutingPolicy{
		ID: "rp-1", ConfigID: "cfg-1", Name: "Policy", Revision: "rp-1",
		LocalRules: []resources.RoutingRule{routingRule("A", "rs-1"), finalRule()},
	}
	repos.dns["dns-1"] = resources.DnsPolicy{
		ID: "dns-1", ConfigID: "cfg-1", Name: "DNS", Revision: "dns-1",
		LocalDNS: resources.DNSDefinition{Matches: []resources.DNSMatch{{RuleSetIDs: []string{"rs-1"}, ResolverID: "r1"}}},
	}
	repos.configs["cfg-1"] = resources.Configuration{
		ID: "cfg-1", Name: "Owner", Revision: "cfg-1",
		RoutingPolicyRef: "rp-1", DnsPolicyRef: "dns-1",
		Targets: []resources.Target{{ID: "t1", Format: "mihomo"}, {ID: "t2", Format: "uri_base64"}},
	}
	service := newPolicyService(repos)

	plan, failure := service.PreviewPolicyDelete(t.Context(), policies.KindRoutingPolicy, "rp-1", "rp-1")
	if failure != nil {
		t.Fatalf("routing delete plan failed: %+v", failure)
	}
	if !slices.Equal(plan.ReferencingIDs, []string{"cfg-1"}) || !slices.Equal(plan.TargetIDs, []string{"t1"}) ||
		len(plan.Usage) != 1 || plan.Revision != "rp-1" {
		t.Fatalf("unexpected routing delete plan: %+v", plan)
	}
	if _, failure := service.PreviewPolicyDelete(t.Context(), policies.KindRoutingPolicy, "rp-1", "stale"); failure == nil ||
		failure.Code != policies.CodeRevisionConflict || failure.CurrentRevision != "rp-1" {
		t.Fatalf("stale policy delete revision was accepted: %+v", failure)
	}
	setPlan, failure := service.PreviewRuleSetDelete(t.Context(), "rs-1", "rs-1")
	if failure != nil {
		t.Fatalf("rule set delete plan failed: %+v", failure)
	}
	if !slices.Equal(setPlan.RoutingPolicyIDs, []string{"rp-1"}) || !slices.Equal(setPlan.DnsPolicyIDs, []string{"dns-1"}) ||
		!slices.Equal(setPlan.ConfigurationIDs, []string{"cfg-1"}) || !slices.Equal(setPlan.TargetIDs, []string{"t1"}) {
		t.Fatalf("unexpected rule set delete plan: %+v", setPlan)
	}
}

func TestDeletePolicyClearsOwnerReferenceAndChecksBothRevisions(t *testing.T) {
	repos := newFakeRepos()
	repos.routing["rp-1"] = resources.RoutingPolicy{ID: "rp-1", ConfigID: "cfg-1", Name: "Policy", Revision: "rp-1"}
	repos.configs["cfg-1"] = resources.Configuration{ID: "cfg-1", Name: "Owner", Revision: "cfg-1", RoutingPolicyRef: "rp-1"}
	service := newPolicyService(repos)

	if _, failure := service.DeletePolicy(t.Context(), policies.KindRoutingPolicy, "rp-1", "rp-1", "other", 7); failure == nil ||
		failure.Code != policies.CodeRevisionConflict || failure.CurrentRevision != "rp-1" {
		t.Fatalf("token revision mismatch was not detected: %+v", failure)
	}
	result, failure := service.DeletePolicy(t.Context(), policies.KindRoutingPolicy, "rp-1", "rp-1", "rp-1", 7)
	if failure != nil {
		t.Fatalf("delete failed: %+v", failure)
	}
	if result.Sequence == "" || !slices.Equal(repos.deleted, []string{"rp-1"}) {
		t.Fatalf("unexpected delete result: %+v", result)
	}
	if result.OwnerConfiguration == nil || result.OwnerConfiguration.RoutingPolicyRef != "" {
		t.Fatalf("owner reference was not cleared: %+v", result.OwnerConfiguration)
	}
	if len(repos.savedConfig) != 1 || repos.savedConfig[0].RoutingPolicyRef != "" {
		t.Fatalf("owner configuration write missing: %+v", repos.savedConfig)
	}
}

func TestDeletePolicyReportsDeleteFailure(t *testing.T) {
	repos := newFakeRepos()
	repos.ruleSets["rs-1"] = resources.RuleSet{ID: "rs-1", Name: "Set", Revision: "rs-1"}
	repos.deleteErr = errors.New("synthetic delete failure")
	service := newPolicyService(repos)
	if _, failure := service.DeletePolicy(t.Context(), policies.KindRuleSet, "rs-1", "rs-1", "rs-1", 3); failure == nil ||
		failure.Code != policies.CodeDeleteFailed {
		t.Fatalf("delete failure was not surfaced: %+v", failure)
	}
}

func TestOwnerConfigurationMissingKeepsItsOwnTheme(t *testing.T) {
	repos := newFakeRepos()
	service := newPolicyService(repos)
	if _, failure := service.SaveRoutingPolicy(t.Context(), resources.RoutingPolicy{
		ConfigID: "missing", Name: "Policy", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{finalRule()},
	}, "", true); failure == nil || failure.Code != policies.CodeOwnerNotFound {
		t.Fatalf("missing owner was not reported with its own code: %+v", failure)
	}
}

func ptr[T any](value T) *T { return &value }

func withID(id string, rule resources.RoutingRule) resources.RoutingRule {
	rule.ID = id
	return rule
}
