package desktop

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/application/packs"
	"relayloom/internal/application/policies"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/platform"
	"relayloom/locales"
)

// policyReads and policyWrites name how the policy transports report a
// repository failure, so every routing-policy, DNS-policy and rule-set call
// answers a missing object, a stale expectation and a broken write alike.
var (
	policyReads  = readFailures{missing: spec("NOT_FOUND", "err.policy.notFound"), failed: spec("POLICY_READ_FAILED", "err.policy.readFailed")}
	policyWrites = writeFailures{stale: spec("REVISION_CONFLICT", "err.policy.revisionConflict"), failed: spec("POLICY_SAVE_FAILED", "err.policy.saveFailed")}
)

type RoutingPolicyDraft struct {
	Definition       resources.RoutingPolicy `json:"definition"`
	ExpectedRevision string                  `json:"expectedRevision"`
}

type DnsPolicyDraft struct {
	Definition       resources.DnsPolicy `json:"definition"`
	ExpectedRevision string              `json:"expectedRevision"`
}

type RuleSetDraft struct {
	Definition       resources.RuleSet `json:"definition"`
	ExpectedRevision string            `json:"expectedRevision"`
}

// RuleSetCategoryRequest moves rule sets into one category; an empty Category
// clears it. It is the only way to change a category, so editing a rule set
// never loses or rewrites its grouping.
type RuleSetCategoryRequest struct {
	RuleSetIDs []string `json:"ruleSetIds"`
	Category   string   `json:"category"`
}

type CopyPolicyRequest struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type PolicyUsageRequest struct {
	Kind string `json:"kind"` // "routing_policy" | "dns_policy"
	ID   string `json:"id"`
}

type PolicyDeleteImpactRequest struct {
	ID               string `json:"id"`
	ExpectedRevision string `json:"expectedRevision"`
}

type PolicyDeleteRequest struct {
	ID               string `json:"id"`
	ExpectedRevision string `json:"expectedRevision"`
	Token            string `json:"token"`
	Confirmed        bool   `json:"confirmed"`
}

type PolicyDeleteImpact struct {
	Revision       string                  `json:"revision"`
	Token          string                  `json:"token"`
	ExpiresAt      string                  `json:"expiresAt"`
	ReferencingIDs []string                `json:"referencingIds"`
	TargetIDs      []string                `json:"targetIds"`
	Usage          []resources.PolicyUsage `json:"usage"`
}

type RuleSetDeleteImpact struct {
	Revision         string   `json:"revision"`
	Token            string   `json:"token"`
	ExpiresAt        string   `json:"expiresAt"`
	RoutingPolicyIDs []string `json:"routingPolicyIds"`
	DnsPolicyIDs     []string `json:"dnsPolicyIds"`
	ConfigurationIDs []string `json:"configurationIds"`
	TargetIDs        []string `json:"targetIds"`
}

type pendingPolicyDelete struct {
	kind     string // "routing_policy" | "dns_policy" | "rule_set"
	id       string
	revision string
	seq      int64
	expires  time.Time
}

type PolicyService struct {
	workspace   *WorkspaceService
	importFiles *FileHandles
	pending     map[string]*pendingPolicyDelete
	// emitDefinition is the event sink for definition changes. It is a field so
	// a test can record the notifications a call produced; a nil value falls
	// back to the Wails emitter, which is a no-op outside a running app.
	emitDefinition func(kind, id, seq string)
}

func NewPolicyService(workspace *WorkspaceService) *PolicyService {
	return workspace.policies()
}

func newPolicyService(workspace *WorkspaceService) *PolicyService {
	return &PolicyService{
		workspace:   workspace,
		importFiles: &workspace.files,
		pending:     make(map[string]*pendingPolicyDelete),
	}
}

// notifyDefinition announces one stored definition change. Tests replace
// emitDefinition to observe what a call published without a running app.
func (s *PolicyService) notifyDefinition(kind, id, seq string) {
	if s.emitDefinition != nil {
		s.emitDefinition(kind, id, seq)
		return
	}
	emitResourceDefinition(kind, id, seq)
}

// maxPendingDeletes bounds how many unconsumed delete-confirmation tokens a
// service may hold. Callers must hold workspace.mu.
const maxPendingDeletes = 16

// storePending records a delete-confirmation token after sweeping expired
// entries and, if the map is still full, evicting the entry that expires
// soonest. This keeps abandoned previews from leaking tokens indefinitely.
func (s *PolicyService) storePending(token string, entry *pendingPolicyDelete) {
	now := time.Now()
	for key, item := range s.pending {
		if !now.Before(item.expires) {
			delete(s.pending, key)
		}
	}
	if len(s.pending) >= maxPendingDeletes {
		var oldestKey string
		var oldest time.Time
		for key, item := range s.pending {
			if oldestKey == "" || item.expires.Before(oldest) {
				oldestKey, oldest = key, item.expires
			}
		}
		if oldestKey != "" {
			delete(s.pending, oldestKey)
		}
	}
	s.pending[token] = entry
}

func (s *PolicyService) ListRoutingPolicies(ctx context.Context) Result[[]resources.RoutingPolicy] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	items, err := s.workspace.workspace.RoutingPolicies(ctx)
	if err != nil {
		return problemKey[[]resources.RoutingPolicy]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	if items == nil {
		items = []resources.RoutingPolicy{}
	}
	return success(items)
}

func (s *PolicyService) GetRoutingPolicy(ctx context.Context, id string) Result[resources.RoutingPolicy] {
	if strings.TrimSpace(id) == "" {
		return problemKey[resources.RoutingPolicy]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	item, problem := policyReads.check(s.workspace.workspace.RoutingPolicy(ctx, id))
	if problem != nil {
		return Result[resources.RoutingPolicy]{Error: problem}
	}
	return success(item)
}

func (s *PolicyService) CreateRoutingPolicy(ctx context.Context, draft RoutingPolicyDraft) Result[resources.RoutingPolicy] {
	if draft.Definition.ID != "" || draft.ExpectedRevision != "" {
		return problemKey[resources.RoutingPolicy]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	return s.saveRoutingPolicy(ctx, draft, true)
}

func (s *PolicyService) UpdateRoutingPolicy(ctx context.Context, draft RoutingPolicyDraft) Result[resources.RoutingPolicy] {
	if !validUUID(draft.Definition.ID) || draft.ExpectedRevision == "" {
		return problemKey[resources.RoutingPolicy]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	return s.saveRoutingPolicy(ctx, draft, false)
}

func (s *PolicyService) saveRoutingPolicy(ctx context.Context, draft RoutingPolicyDraft, create bool) Result[resources.RoutingPolicy] {
	saved, failure := s.policyService().SaveRoutingPolicy(ctx, draft.Definition, draft.ExpectedRevision, create)
	if failure != nil {
		return policyFailure[resources.RoutingPolicy](failure)
	}
	if saved.OwnerConfiguration != nil {
		emitResourceDefinition("configuration", saved.OwnerConfiguration.ID, saved.OwnerConfiguration.Revision)
	}
	emitResourceDefinition("routing_policy", saved.Policy.ID, saved.Policy.Revision)
	s.workspace.recordActivityKey("info", "policy", "activity.policy.routingSavedTitle", "activity.policy.savedDetail", map[string]string{"name": saved.Policy.Name})
	return success(saved.Policy)
}

func (s *PolicyService) CopyRoutingPolicy(ctx context.Context, request CopyPolicyRequest) Result[resources.RoutingPolicy] {
	name := strings.TrimSpace(request.Name)
	if strings.TrimSpace(request.ID) == "" || !validSourceName(name) {
		return problemKey[resources.RoutingPolicy]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	saved, failure := s.policyService().CopyRoutingPolicy(ctx, request.ID, name)
	if failure != nil {
		return policyFailure[resources.RoutingPolicy](failure)
	}
	emitResourceDefinition("routing_policy", saved.ID, saved.Revision)
	s.workspace.recordActivityKey("info", "policy", "activity.policy.routingCopiedTitle", "activity.policy.savedDetail", map[string]string{"name": saved.Name})
	return success(saved)
}

func cloneRoutingRules(rules []resources.RoutingRule) []resources.RoutingRule {
	return policies.CloneRoutingRules(rules)
}

func (s *PolicyService) GetRoutingPolicyDeleteImpact(ctx context.Context, request PolicyDeleteImpactRequest) Result[PolicyDeleteImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	plan, failure := s.policyService().PreviewPolicyDelete(ctx, policies.KindRoutingPolicy, request.ID, request.ExpectedRevision)
	if failure != nil {
		return policyFailure[PolicyDeleteImpact](failure)
	}
	return s.preparePolicyDeleteImpact(ctx, policies.KindRoutingPolicy, request.ID, plan)
}

func (s *PolicyService) DeleteRoutingPolicy(ctx context.Context, request PolicyDeleteRequest) Result[string] {
	return s.executePolicyDelete(ctx, "routing_policy", request)
}

func (s *PolicyService) ListDnsPolicies(ctx context.Context) Result[[]resources.DnsPolicy] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	items, err := s.workspace.workspace.DnsPolicies(ctx)
	if err != nil {
		return problemKey[[]resources.DnsPolicy]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	if items == nil {
		items = []resources.DnsPolicy{}
	}
	return success(items)
}

func (s *PolicyService) GetDnsPolicy(ctx context.Context, id string) Result[resources.DnsPolicy] {
	if strings.TrimSpace(id) == "" {
		return problemKey[resources.DnsPolicy]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	item, problem := policyReads.check(s.workspace.workspace.DnsPolicy(ctx, id))
	if problem != nil {
		return Result[resources.DnsPolicy]{Error: problem}
	}
	return success(item)
}

func (s *PolicyService) CreateDnsPolicy(ctx context.Context, draft DnsPolicyDraft) Result[resources.DnsPolicy] {
	if draft.Definition.ID != "" || draft.ExpectedRevision != "" {
		return problemKey[resources.DnsPolicy]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	return s.saveDnsPolicy(ctx, draft, true)
}

func (s *PolicyService) UpdateDnsPolicy(ctx context.Context, draft DnsPolicyDraft) Result[resources.DnsPolicy] {
	if !validUUID(draft.Definition.ID) || draft.ExpectedRevision == "" {
		return problemKey[resources.DnsPolicy]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	return s.saveDnsPolicy(ctx, draft, false)
}

func (s *PolicyService) saveDnsPolicy(ctx context.Context, draft DnsPolicyDraft, create bool) Result[resources.DnsPolicy] {
	saved, failure := s.policyService().SaveDnsPolicy(ctx, draft.Definition, draft.ExpectedRevision, create)
	if failure != nil {
		return policyFailure[resources.DnsPolicy](failure)
	}
	if saved.OwnerConfiguration != nil {
		emitResourceDefinition("configuration", saved.OwnerConfiguration.ID, saved.OwnerConfiguration.Revision)
	}
	emitResourceDefinition("dns_policy", saved.Policy.ID, saved.Policy.Revision)
	s.workspace.recordActivityKey("info", "policy", "activity.policy.dnsSavedTitle", "activity.policy.savedDetail", map[string]string{"name": saved.Policy.Name})
	return success(saved.Policy)
}

func (s *PolicyService) CopyDnsPolicy(ctx context.Context, request CopyPolicyRequest) Result[resources.DnsPolicy] {
	name := strings.TrimSpace(request.Name)
	if strings.TrimSpace(request.ID) == "" || !validSourceName(name) {
		return problemKey[resources.DnsPolicy]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	saved, failure := s.policyService().CopyDnsPolicy(ctx, request.ID, name)
	if failure != nil {
		return policyFailure[resources.DnsPolicy](failure)
	}
	emitResourceDefinition("dns_policy", saved.ID, saved.Revision)
	s.workspace.recordActivityKey("info", "policy", "activity.policy.dnsCopiedTitle", "activity.policy.savedDetail", map[string]string{"name": saved.Name})
	return success(saved)
}

func (s *PolicyService) GetDnsPolicyDeleteImpact(ctx context.Context, request PolicyDeleteImpactRequest) Result[PolicyDeleteImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	plan, failure := s.policyService().PreviewPolicyDelete(ctx, policies.KindDnsPolicy, request.ID, request.ExpectedRevision)
	if failure != nil {
		return policyFailure[PolicyDeleteImpact](failure)
	}
	return s.preparePolicyDeleteImpact(ctx, policies.KindDnsPolicy, request.ID, plan)
}

func (s *PolicyService) DeleteDnsPolicy(ctx context.Context, request PolicyDeleteRequest) Result[string] {
	return s.executePolicyDelete(ctx, "dns_policy", request)
}

func (s *PolicyService) GetPolicyUsage(ctx context.Context, request PolicyUsageRequest) Result[[]resources.PolicyUsage] {
	if (request.Kind != "routing_policy" && request.Kind != "dns_policy") || strings.TrimSpace(request.ID) == "" {
		return problemKey[[]resources.PolicyUsage]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	usage, err := s.computePolicyUsage(ctx, request.Kind, request.ID)
	if err != nil {
		return problemKey[[]resources.PolicyUsage]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	return success(usage)
}

func (s *PolicyService) ListRuleSets(ctx context.Context) Result[[]resources.RuleSet] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	items, err := s.workspace.workspace.RuleSets(ctx)
	if err != nil {
		return problemKey[[]resources.RuleSet]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	if items == nil {
		items = []resources.RuleSet{}
	}
	return success(items)
}

func (s *PolicyService) ReorderRuleSets(ctx context.Context, request ReorderRequest) Result[[]resources.RuleSet] {
	if len(request.IDs) == 0 {
		return problemKey[[]resources.RuleSet]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	items, err := s.workspace.workspace.RuleSets(ctx)
	if err != nil {
		return problemKey[[]resources.RuleSet]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	byID := make(map[string]resources.RuleSet, len(items))
	allIDs := make([]string, 0, len(items))
	for _, item := range items {
		byID[item.ID] = item
		allIDs = append(allIDs, item.ID)
	}
	var expectedCategory string
	for i, id := range request.IDs {
		item, ok := byID[id]
		if !ok {
			return problemKey[[]resources.RuleSet]("NOT_FOUND", "err.policy.notFound", nil)
		}
		cat := strings.TrimSpace(item.Category)
		if i == 0 {
			expectedCategory = cat
		} else if cat != expectedCategory {
			return problemKey[[]resources.RuleSet]("INVALID_INPUT", "err.policy.invalidInput", nil)
		}
	}
	if err := s.workspace.workspace.ReorderDisplaySubset(ctx, "rule_set", allIDs, request.IDs); err != nil {
		return problemKey[[]resources.RuleSet]("POLICY_SAVE_FAILED", "err.policy.saveFailed", nil)
	}
	updated, err := s.workspace.workspace.RuleSets(ctx)
	if err != nil {
		return problemKey[[]resources.RuleSet]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	if updated == nil {
		updated = []resources.RuleSet{}
	}
	return success(updated)
}

func (s *PolicyService) GetRuleSet(ctx context.Context, id string) Result[resources.RuleSet] {
	if strings.TrimSpace(id) == "" {
		return problemKey[resources.RuleSet]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	item, problem := policyReads.check(s.workspace.workspace.RuleSetByID(ctx, id))
	if problem != nil {
		return Result[resources.RuleSet]{Error: problem}
	}
	return success(item)
}

func (s *PolicyService) CreateRuleSet(ctx context.Context, draft RuleSetDraft) Result[resources.RuleSet] {
	if draft.Definition.ID != "" || draft.ExpectedRevision != "" {
		return problemKey[resources.RuleSet]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	return s.saveRuleSet(ctx, draft, true)
}

func (s *PolicyService) UpdateRuleSet(ctx context.Context, draft RuleSetDraft) Result[resources.RuleSet] {
	if !validUUID(draft.Definition.ID) || draft.ExpectedRevision == "" {
		return problemKey[resources.RuleSet]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	return s.saveRuleSet(ctx, draft, false)
}

func (s *PolicyService) saveRuleSet(ctx context.Context, draft RuleSetDraft, create bool) Result[resources.RuleSet] {
	saved, failure := s.policyService().SaveRuleSet(ctx, draft.Definition, draft.ExpectedRevision, create)
	if failure != nil {
		return policyFailure[resources.RuleSet](failure)
	}
	emitResourceDefinition("rule_set", saved.ID, saved.Revision)
	s.workspace.recordActivityKey("info", "policy", "activity.policy.ruleSetSavedTitle", "activity.policy.savedDetail", map[string]string{"name": saved.Name})
	return success(saved)
}

func (s *PolicyService) CopyRuleSet(ctx context.Context, request CopyPolicyRequest) Result[resources.RuleSet] {
	name := strings.TrimSpace(request.Name)
	if strings.TrimSpace(request.ID) == "" || !validSourceName(name) {
		return problemKey[resources.RuleSet]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	saved, failure := s.policyService().CopyRuleSet(ctx, request.ID, name)
	if failure != nil {
		return policyFailure[resources.RuleSet](failure)
	}
	emitResourceDefinition("rule_set", saved.ID, saved.Revision)
	s.workspace.recordActivityKey("info", "policy", "activity.policy.ruleSetCopiedTitle", "activity.policy.savedDetail", map[string]string{"name": saved.Name})
	return success(saved)
}

// SetRuleSetCategory assigns a category to every listed rule set and returns
// the number of sets that changed.
func (s *PolicyService) SetRuleSetCategory(ctx context.Context, request RuleSetCategoryRequest) Result[int] {
	category := strings.TrimSpace(request.Category)
	if len(request.RuleSetIDs) == 0 || len(request.RuleSetIDs) > 10000 || len(category) > resources.MaxRuleSetCategoryBytes ||
		(category != "" && strings.ContainsAny(category, "\r\n\x00")) {
		return problemKey[int]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	for _, id := range request.RuleSetIDs {
		if !validUUID(id) {
			return problemKey[int]("INVALID_INPUT", "err.policy.invalidInput", nil)
		}
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	saved, failure := s.policyService().SetRuleSetCategory(ctx, request.RuleSetIDs, category)
	// The batch commits set by set, so a refusal part way through leaves the
	// earlier sets stored. Announce them before reporting the failure: the call
	// still fails, but the frontend must not keep showing the old categories.
	for _, set := range saved {
		s.notifyDefinition("rule_set", set.ID, set.Revision)
	}
	if failure != nil {
		return policyFailure[int](failure)
	}
	return success(len(saved))
}

func (s *PolicyService) GetRuleSetDeleteImpact(ctx context.Context, request PolicyDeleteImpactRequest) Result[RuleSetDeleteImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	plan, failure := s.policyService().PreviewRuleSetDelete(ctx, request.ID, request.ExpectedRevision)
	if failure != nil {
		return policyFailure[RuleSetDeleteImpact](failure)
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[RuleSetDeleteImpact]("WORKSPACE_UNAVAILABLE", "err.configurations.workspaceUnavailable", nil)
	}
	token := uuid.NewString()
	expires := time.Now().Add(5 * time.Minute)
	impact := RuleSetDeleteImpact{
		Revision:         plan.Revision,
		Token:            token,
		ExpiresAt:        expires.UTC().Format(time.RFC3339),
		RoutingPolicyIDs: plan.RoutingPolicyIDs,
		DnsPolicyIDs:     plan.DnsPolicyIDs,
		ConfigurationIDs: plan.ConfigurationIDs,
		TargetIDs:        plan.TargetIDs,
	}
	s.storePending(token, &pendingPolicyDelete{
		kind:     policies.KindRuleSet,
		id:       request.ID,
		revision: plan.Revision,
		seq:      settings.Revision,
		expires:  expires,
	})
	return success(impact)
}

func (s *PolicyService) DeleteRuleSet(ctx context.Context, request PolicyDeleteRequest) Result[string] {
	return s.executePolicyDelete(ctx, "rule_set", request)
}

func (s *PolicyService) ListBuiltinPacks() Result[[]resources.RulePack] {
	return success(localizedBuiltinPacks())
}

func (s *PolicyService) ListBuiltinDnsPacks() Result[[]resources.DnsPack] {
	return success(localizedBuiltinDnsPacks())
}

func (s *PolicyService) PickImportPackFile() Result[PickedImportFile] {
	path, err := application.Get().Dialog.OpenFile().CanChooseFiles(true).CanChooseDirectories(false).
		AddFilter(locales.T("dialog.importPack", nil), "*.rlp;*.rlpack.json;*.json").PromptForSingleSelection()
	if err != nil {
		return problemKey[PickedImportFile]("FILE_DIALOG_FAILED", "err.packs.fileDialogFailed", nil)
	}
	if path == "" {
		return success(PickedImportFile{Cancelled: true})
	}
	handle, err := s.importFiles.AddSelection(path, "rule-pack-import")
	if err != nil {
		return problemKey[PickedImportFile]("FILE_INPUT_INVALID", "err.packs.fileInputInvalid", nil)
	}
	return success(PickedImportFile{Handle: handle})
}

func (s *PolicyService) PreviewImportPackFile(handle string) Result[RulePackPreview] {
	data, err := s.importFiles.Consume(handle, "rule-pack-import")
	if err != nil {
		return problemKey[RulePackPreview]("FILE_INPUT_INVALID", "err.packs.fileInputInvalid", nil)
	}
	return s.PreviewImportPackJSON(string(data))
}

func (s *PolicyService) PreviewImportPackJSON(raw string) Result[RulePackPreview] {
	return previewPackJSON(s.workspace, raw)
}

func (s *PolicyService) ImportRulePack(ctx context.Context, request RulePackCommitRequest) Result[RulePackCommitResult] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	result, failure := packUseCase(s.workspace).Import(ctx, packs.CommitRequest{
		BuiltinPackID: request.BuiltinPackID, Pack: request.Pack,
		SelectedSetKeys: request.SelectedSetKeys, DuplicateMode: request.DuplicateMode,
	})
	if failure != nil {
		return packProblem[RulePackCommitResult](failure)
	}
	for _, id := range result.SetIDs {
		emitResourceDefinition("rule_set", id, "")
	}
	if len(result.SetIDs) > 0 {
		s.workspace.recordActivityKey("info", "policy", "activity.policy.packImportedTitle", "activity.policy.packImportedDetail", map[string]string{"count": strconv.Itoa(len(result.SetIDs))})
	}
	return success(RulePackCommitResult{SetIDs: result.SetIDs, DuplicateNames: result.DuplicateNames})
}

func (s *PolicyService) ExportRulePack(ctx context.Context, request RulePackExportRequest) Result[RulePackExport] {
	s.workspace.mu.Lock()
	data, packID, failure := packUseCase(s.workspace).Export(ctx, packs.ExportRequest{
		RuleSetIDs: request.RuleSetIDs, Meta: request.PackMeta,
	}, locales.T("pack.exportName", nil), locales.T("pack.exportDescription", nil))
	s.workspace.mu.Unlock()
	if failure != nil {
		return packProblem[RulePackExport](failure)
	}
	if application.Get() == nil {
		return success(RulePackExport{JSON: string(data)})
	}
	name := strings.TrimSpace(packID) + resources.RulePackFileExtension
	path, err := application.Get().Dialog.SaveFile().SetFilename(name).
		AddFilter(locales.T("dialog.exportPack", nil), "*.rlp").PromptForSingleSelection()
	if err != nil {
		return problemKey[RulePackExport]("FILE_DIALOG_FAILED", "err.packs.exportDialogFailed", nil)
	}
	if path == "" {
		return success(RulePackExport{Cancelled: true})
	}
	lowerPath := strings.ToLower(path)
	if !strings.HasSuffix(lowerPath, resources.RulePackFileExtension) && !strings.HasSuffix(lowerPath, ".json") {
		path += resources.RulePackFileExtension
	}
	if err := platform.WriteFileRestricted(path, data); err != nil {
		return problemKey[RulePackExport]("EXPORT_FAILED", "err.packs.exportWriteFailed", nil)
	}
	return success(RulePackExport{})
}

func (s *PolicyService) ruleSetsMap(ctx context.Context) (map[string]resources.RuleSet, error) {
	items, err := s.workspace.workspace.RuleSets(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]resources.RuleSet, len(items))
	for _, item := range items {
		out[item.ID] = item
	}
	return out, nil
}

func (s *PolicyService) preparePolicyDeleteImpact(ctx context.Context, kind, id string, plan policies.PolicyDeletePlan) Result[PolicyDeleteImpact] {
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[PolicyDeleteImpact]("WORKSPACE_UNAVAILABLE", "err.configurations.workspaceUnavailable", nil)
	}
	token := uuid.NewString()
	expires := time.Now().Add(5 * time.Minute)
	s.storePending(token, &pendingPolicyDelete{
		kind:     kind,
		id:       id,
		revision: plan.Revision,
		seq:      settings.Revision,
		expires:  expires,
	})
	return success(PolicyDeleteImpact{
		Revision:       plan.Revision,
		Token:          token,
		ExpiresAt:      expires.UTC().Format(time.RFC3339),
		ReferencingIDs: plan.ReferencingIDs,
		TargetIDs:      plan.TargetIDs,
		Usage:          plan.Usage,
	})
}

func (s *PolicyService) executePolicyDelete(ctx context.Context, kind string, request PolicyDeleteRequest) Result[string] {
	if !request.Confirmed || request.ExpectedRevision == "" || request.Token == "" {
		return problemKey[string]("CONFIRMATION_REQUIRED", "err.configurations.confirmationRequired", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	pending := s.pending[request.Token]
	delete(s.pending, request.Token)
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[string]("WORKSPACE_UNAVAILABLE", "err.configurations.workspaceUnavailable", nil)
	}
	if pending == nil || pending.kind != kind || pending.id != request.ID ||
		pending.seq != settings.Revision || !time.Now().Before(pending.expires) {
		return problemKey[string]("CONFIRMATION_EXPIRED", "err.policy.confirmationExpired", nil)
	}
	result, failure := s.policyService().DeletePolicy(ctx, kind, request.ID, request.ExpectedRevision, pending.revision, settings.Revision)
	if failure != nil {
		return policyFailure[string](failure)
	}
	if result.OwnerConfiguration != nil {
		emitResourceDefinition("configuration", result.OwnerConfiguration.ID, result.OwnerConfiguration.Revision)
	}
	emitResourceDefinition(kind, request.ID, result.Sequence)
	s.workspace.recordActivityKey("info", "policy", "activity.policy.deletedTitle", "activity.policy.deletedDetail", map[string]string{"kind": kind, "id": request.ID})
	return success(result.Sequence)
}

func (s *PolicyService) expandConfigurationScope(ctx context.Context, cfg resources.Configuration) (resources.Scope, error) {
	if cfg.Snapshot != nil {
		return resources.ExpandScope(cfg.Snapshot.Catalog(), cfg), nil
	}
	catalog, err := s.workspace.workspace.WorkspaceCatalog(ctx)
	if err != nil {
		return resources.Scope{}, err
	}
	return resources.ExpandScope(catalog, cfg), nil
}

func (s *PolicyService) policyService() *policies.Service {
	return policies.NewService(policyRepoPort{workspace: s.workspace.workspace}, uuid.NewString)
}

func (s *PolicyService) computePolicyUsage(ctx context.Context, kind, id string) ([]resources.PolicyUsage, error) {
	rows, failureErr := s.policyService().Usage(ctx, kind, id)
	if failureErr != nil {
		return nil, errors.New(failureErr.Code)
	}
	return rows, nil
}

func routingPolicyUsesRuleSet(rp resources.RoutingPolicy, setID string) bool {
	return policies.RoutingUsesRuleSet(rp, setID)
}

func dnsPolicyUsesRuleSet(dp resources.DnsPolicy, setID string) bool {
	return policies.DnsUsesRuleSet(dp, setID)
}
