package desktop

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"

	"relayloom/internal/application/configurations"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

type ConfigurationBrokenRefsRequest struct {
	ConfigID string `json:"configId"`
}

type ConfigurationBrokenRefs struct {
	Revision string                                `json:"revision"`
	Groups   []configurations.BrokenReferenceGroup `json:"groups"`
}

type RepairReferencesRequest struct {
	ConfigID         string                                   `json:"configId"`
	ExpectedRevision string                                   `json:"expectedRevision"`
	Target           resources.Ref                            `json:"target"`
	Mode             string                                   `json:"mode"`
	Replacement      *resources.Ref                           `json:"replacement,omitempty"`
	Locations        []configurations.BrokenReferenceLocation `json:"locations,omitempty"`
}

type RepairReferencesResult struct {
	Revision string                                   `json:"revision"`
	Skipped  []configurations.BrokenReferenceLocation `json:"skipped"`
}

type repairInputs struct {
	routing  *resources.RoutingPolicy
	dns      *resources.DnsPolicy
	sets     map[string]resources.RuleSet
	liveSets map[string]bool
}

func (s *ConfigService) loadRepairInputs(ctx context.Context, config resources.Configuration) (repairInputs, error) {
	w := s.workspace.workspace
	input := repairInputs{sets: map[string]resources.RuleSet{}, liveSets: map[string]bool{}}
	if config.RoutingPolicyRef != "" {
		policy, err := w.RoutingPolicy(ctx, config.RoutingPolicyRef)
		if err == nil {
			input.routing = &policy
		} else if !errors.Is(err, sqlite.ErrNotFound) {
			return input, err
		}
	}
	if config.DnsPolicyRef != "" {
		policy, err := w.DnsPolicy(ctx, config.DnsPolicyRef)
		if err == nil {
			input.dns = &policy
		} else if !errors.Is(err, sqlite.ErrNotFound) {
			return input, err
		}
	}
	sets, err := w.RuleSets(ctx)
	for _, set := range sets {
		input.sets[set.ID], input.liveSets[set.ID] = set, true
	}
	return input, err
}

func repairReadProblem() *Problem {
	return problemKey[RepairReferencesResult]("RESOURCE_READ_FAILED", "err.configurations.resourceReadFailed", nil).Error
}

func (s *ConfigService) GetBrokenReferences(ctx context.Context, request ConfigurationBrokenRefsRequest) Result[ConfigurationBrokenRefs] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	current, issue := s.editableConfiguration(ctx, request.ConfigID, "", false)
	if issue != nil {
		return Result[ConfigurationBrokenRefs]{Error: issue}
	}
	input, err := s.loadRepairInputs(ctx, *current)
	if err != nil {
		return Result[ConfigurationBrokenRefs]{Error: repairReadProblem()}
	}
	catalog, err := s.configurationCatalog(ctx, *current)
	if err != nil {
		return Result[ConfigurationBrokenRefs]{Error: repairReadProblem()}
	}
	return success(ConfigurationBrokenRefs{
		Revision: current.Revision,
		Groups:   configurations.FindBrokenReferences(*current, input.routing, input.dns, input.liveSets, catalog),
	})
}

func (s *ConfigService) RepairReferences(ctx context.Context, request RepairReferencesRequest) Result[RepairReferencesResult] {
	if request.ExpectedRevision == "" {
		return configurationConflict[RepairReferencesResult]("REVISION_CONFLICT", "")
	}
	if (request.Mode != "replace" && request.Mode != "remove") || (request.Mode == "replace") != (request.Replacement != nil) {
		return validationCodeProblem[RepairReferencesResult]("INVALID_INPUT")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	current, issue := s.editableConfiguration(ctx, request.ConfigID, request.ExpectedRevision, false)
	if issue != nil {
		return Result[RepairReferencesResult]{Error: issue}
	}
	next, _ := editableConfigurationCopy(current)
	saved, skipped, issue := s.repairConfigurationReferences(ctx, current, next, request, false)
	if issue != nil {
		return Result[RepairReferencesResult]{Error: issue}
	}
	return success(RepairReferencesResult{Revision: saved.Revision, Skipped: skipped})
}

func (s *ConfigService) repairConfigurationReferences(ctx context.Context, current *resources.Configuration, next resources.Configuration, request RepairReferencesRequest, deleting bool) (resources.Configuration, []configurations.BrokenReferenceLocation, *Problem) {
	input, err := s.loadRepairInputs(ctx, *current)
	if err != nil {
		return next, nil, repairReadProblem()
	}
	catalog, err := s.configurationCatalog(ctx, next)
	if err != nil {
		return next, nil, repairReadProblem()
	}
	if request.Replacement != nil && (request.Replacement.Kind != request.Target.Kind ||
		!configurations.LiveReference(next, catalog, input.liveSets, *request.Replacement)) {
		return next, nil, invalidConfigurationChange("INVALID_REFERENCE").Error
	}
	if deleting && request.Target.Kind == "rule_set" {
		delete(input.liveSets, request.Target.ID)
	}
	var routing *resources.RoutingPolicy
	if input.routing != nil {
		cp := *input.routing
		routing = &cp
	}
	var dns *resources.DnsPolicy
	if input.dns != nil {
		cp := *input.dns
		dns = &cp
	}
	beforeGroups := next.Groups
	skipped, changed, routingChanged, dnsChanged := configurations.ApplyReferenceRepair(&next, routing, dns, input.liveSets, request.Target, request.Replacement, request.Locations, catalog)
	if !changed && !deleting {
		return next, skipped, nil
	}
	if next.Snapshot != nil {
		for i, group := range next.Groups {
			if !slices.Equal(group.Members, beforeGroups[i].Members) && managedResource(next.Snapshot, resources.Ref{Kind: "group", ID: group.ID}) {
				return next, nil, takeoverRequired().Error
			}
		}
		next.Snapshot.SyncMemberEdges(next.Groups, "", uuid.NewString)
	}
	if result := resources.ValidateConfiguration(catalog, next, resources.ConfigurationOptions{Previous: current}); !result.OK() {
		return next, nil, validationProblem[RepairReferencesResult](result).Error
	}
	commit := sqlite.ConfigurationRefreshCommit{Configuration: next, PrevConfiguration: current, RequirePrivatePolicies: true}
	scope := resources.ExpandScope(catalog, next)
	if routingChanged {
		if result := resources.ValidateRoutingPolicy(*routing, input.sets, resources.RoutingPolicyOptions{Previous: input.routing, Scope: &scope}); !result.OK() {
			return next, nil, validationProblem[RepairReferencesResult](result).Error
		}
		routing.UpdatedAt = timestamp()
		commit.RoutingPolicy, commit.PrevRoutingPolicy = routing, input.routing
	}
	if dnsChanged {
		if result := resources.ValidateDnsPolicy(*dns, input.sets, resources.DnsPolicyOptions{Previous: input.dns, Scope: &scope}); !result.OK() {
			return next, nil, validationProblem[RepairReferencesResult](result).Error
		}
		dns.UpdatedAt = timestamp()
		commit.DnsPolicy, commit.PrevDnsPolicy = dns, input.dns
	}
	saved, err := s.workspace.workspace.CommitConfigurationRefresh(ctx, commit)
	if errors.Is(err, sqlite.ErrSharedRepairPolicy) {
		return next, nil, problemKey[RepairReferencesResult]("SHARED_REPAIR_POLICY", "err.configurations.sharedRepairPolicy", nil).Error
	}
	if errors.Is(err, sqlite.ErrRevisionConflict) {
		return next, nil, configurationConflict[RepairReferencesResult]("REVISION_CONFLICT", current.Revision).Error
	}
	if err != nil {
		return next, nil, problemKey[RepairReferencesResult]("CONFIG_SAVE_FAILED", "err.configurations.configWriteFailed", nil).Error
	}
	emitRefreshDefinitions(commit, saved)
	return saved, skipped, nil
}
