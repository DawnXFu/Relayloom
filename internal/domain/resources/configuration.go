package resources

import (
	"slices"
)

type Target struct {
	ID     string `json:"id"`
	Format string `json:"format"`
}

type ConnectionPreference struct {
	TargetID     string `json:"targetId"`
	NodeID       string `json:"nodeId"`
	DefinitionID string `json:"definitionId"`
}

// RuleSetDownloadBinding records the configuration-private outbound a remote
// rule set is downloaded through. Rule sets themselves are workspace-global
// and read-only here: the same remote set may be downloaded over DIRECT in one
// configuration and through a proxy group in another.
type RuleSetDownloadBinding struct {
	RuleSetID string `json:"ruleSetId"`
	Outbound  Ref    `json:"outbound"`
}

type Configuration struct {
	ID                    string                   `json:"id"`
	Name                  string                   `json:"name"`
	Revision              string                   `json:"revision"`
	Scope                 []Ref                    `json:"scope"`
	Groups                []Group                  `json:"groups"`
	RoutingPolicyRef      string                   `json:"routingPolicyRef,omitempty"`
	DnsPolicyRef          string                   `json:"dnsPolicyRef,omitempty"`
	ConnectionPreferences []ConnectionPreference   `json:"connectionPreferences"`
	RuleSetDownloads      []RuleSetDownloadBinding `json:"ruleSetDownloads,omitempty"`
	Targets               []Target                 `json:"targets"`
	Snapshot              *ConfigurationSnapshot   `json:"-"`
}

// ConfigurationOptions describes the persisted aggregate an edit started from.
// Its zero value validates a brand-new configuration. Previous only allows
// references that are unchanged from the saved aggregate to survive after
// their target was deleted, so a dangling historical reference never blocks
// unrelated edits.
type ConfigurationOptions struct {
	Previous *Configuration
}

func ValidateConfiguration(catalog WorkspaceCatalog, config Configuration, options ConfigurationOptions) ValidationResult {
	if !validRuleName(config.Name) {
		return invalidIssue("INVALID_INPUT", "name")
	}
	if len(config.Scope) > 1000 {
		return invalidIssue("INVALID_INPUT", "scope")
	}
	if len(config.Groups) > 1000 {
		return invalidIssue("INVALID_INPUT", "groups")
	}
	if len(config.Targets) > 3 {
		return invalidIssue("INVALID_INPUT", "targets")
	}
	if len(config.ConnectionPreferences) > 10000 {
		return invalidIssue("INVALID_INPUT", "connectionPreferences")
	}
	var old Configuration
	if options.Previous != nil {
		old = *options.Previous
	}
	if result := ValidateScope(catalog, config.Scope, ScopeOptions{Previous: old.Scope}); !result.OK() {
		return result
	}
	if result := ValidateEmbeddedGroups(catalog, config.Groups, GroupOptions{Previous: old.Groups}); !result.OK() {
		return result
	}
	scope := ExpandScope(catalog, config)
	if scope.Limited {
		return invalidIssue(ExpansionLimit, "scope")
	}
	formats := make(map[string]bool)
	targets := make(map[string]bool)
	for index, item := range config.Targets {
		path := indexedPath("targets", index)
		if item.ID == "" || targets[item.ID] || formats[item.Format] {
			return invalidIssue("INVALID_TARGET", path)
		}
		switch item.Format {
		case "mihomo", "singbox", "uri_base64":
		default:
			return invalidIssue("INVALID_TARGET", path+".format")
		}
		formats[item.Format], targets[item.ID] = true, true
	}
	preferences := make(map[[2]string]bool)
	for index, item := range config.ConnectionPreferences {
		path := indexedPath("connectionPreferences", index)
		key := [2]string{item.TargetID, item.NodeID}
		if !targets[item.TargetID] || preferences[key] {
			return invalidIssue("INVALID_CONNECTION_PREFERENCE", path)
		}
		preferences[key] = true
		definition, exists := catalog.Identities[item.DefinitionID]
		if (exists && (definition.Kind != "connection_definition" || definition.Owner != item.NodeID)) ||
			((!exists || definition.Missing || !slices.Contains(scope.Nodes, item.NodeID)) && !slices.Contains(old.ConnectionPreferences, item)) {
			return invalidIssue("INVALID_CONNECTION_PREFERENCE", path+".definitionId")
		}
	}
	// Download overrides are configuration-private bindings: each remote rule
	// set is downloaded through at most one in-scope outbound. An unchanged
	// historical binding is tolerated after its target disappears, matching
	// ConnectionPreferences, so a deleted node never blocks an unrelated edit.
	if len(config.RuleSetDownloads) > 1000 {
		return invalidIssue("INVALID_INPUT", "ruleSetDownloads")
	}
	downloads := make(map[string]bool, len(config.RuleSetDownloads))
	for index, item := range config.RuleSetDownloads {
		path := indexedPath("ruleSetDownloads", index)
		if item.RuleSetID == "" || downloads[item.RuleSetID] {
			return invalidIssue("INVALID_INPUT", path)
		}
		downloads[item.RuleSetID] = true
		if !ValidDNSOutbound(item.Outbound, scope) && !slices.Contains(old.RuleSetDownloads, item) {
			return refIssue("INVALID_BINDING", path+".outbound", item.Outbound)
		}
	}
	return ValidationResult{}
}

// ScopeOptions carries the previously saved refs so unchanged historical
// references stay valid after their target disappears.
type ScopeOptions struct {
	Previous []Ref
}

// ValidateScope is shared by saved configuration edits and draft previews.
// Configuration scope accepts only source and node refs.
func ValidateScope(catalog WorkspaceCatalog, refs []Ref, options ScopeOptions) ValidationResult {
	if len(refs) > 1000 {
		return invalidIssue("INVALID_INPUT", "scope")
	}
	seen := make(map[Ref]bool)
	for index, ref := range refs {
		path := indexedPath("scope", index)
		if seen[ref] {
			return invalidIssue("INVALID_INPUT", path)
		}
		seen[ref] = true
		identity, found := catalog.Identities[ref.ID]
		kind := map[string]string{"source": "source", "node": "proxy_node"}[ref.Kind]
		if kind == "" || (found && identity.Kind != kind) || ((!found || identity.Missing) && !slices.Contains(options.Previous, ref)) {
			return refIssue("INVALID_REFERENCE", path, ref)
		}
	}
	return ValidationResult{}
}

// ValidBindingOutbound validates a category outbound Ref against the configuration's effective scope.
func ValidBindingOutbound(ref Ref, scope Scope) bool {
	switch ref.Kind {
	case "builtin":
		return ref.ID == "DIRECT" || ref.ID == "REJECT"
	case "node":
		return slices.Contains(scope.Nodes, ref.ID)
	case "group":
		return slices.Contains(scope.Groups, ref.ID) && !slices.Contains(scope.Empty, ref)
	default:
		return false
	}
}

// ValidDNSOutbound validates a DNS resolver outbound Ref (REJECT is disallowed).
func ValidDNSOutbound(ref Ref, scope Scope) bool {
	if ref.Kind == "builtin" && ref.ID == "REJECT" {
		return false
	}
	return ValidBindingOutbound(ref, scope)
}
