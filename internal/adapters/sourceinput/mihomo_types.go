package sourceinput

import (
	"context"
	"fmt"

	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

// MihomoDraft holds a parsed, validated document before storage. IDs are
// temporary keys within this draft and must be replaced when it is persisted.
type MihomoDraft struct {
	Sources          []MihomoSource
	Groups           []resources.Group
	RuleSets         []resources.RuleSet
	Routing          []resources.RoutingRule
	CategoryBindings map[string]resources.Ref
	DNS              resources.DNSDefinition
	// DNSDeclared reports that the upstream document contained a dns block,
	// even when that block explicitly disabled DNS. This distinguishes an
	// explicit disable from an upstream that simply has no DNS section.
	DNSDeclared              bool
	ResolverOutboundBindings map[string]resources.Ref
	Bindings                 map[string]string
	Issues                   []MihomoIssue
}

type MihomoSource struct {
	ID             string
	UpstreamKey    string
	Name           string
	Profile        RequestProfile
	RefreshSeconds int
	Raw            []byte
	Nodes          []MihomoNode
}

type MihomoNode struct {
	ID          string
	UpstreamKey string
	Record      source.Record
}

// MihomoIssue carries structural paths and stable codes without exposing
// YAML snippets, connection parameters, or request credentials.
type MihomoIssue struct {
	Code     string
	Path     string
	Provider string
	Groups   []string
}

func (issue MihomoIssue) Error() string {
	return fmt.Sprintf("%s: %s", issue.Path, issue.Code)
}

type MihomoFetch func(context.Context, RequestProfile) ([]byte, string)
