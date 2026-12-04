package resources

import (
	"errors"
	"fmt"
)

const (
	PolicyFollow   = "follow"
	RoutingOverlay = "overlay"
	RoutingReplace = "replace"
	DNSLocal       = "local"
)

// PolicyOrigin identifies the imported subscription configuration that owns
// the upstream snapshot of a workspace-level RoutingPolicy or DnsPolicy.
type PolicyOrigin struct {
	SourceConfigID string `json:"sourceConfigId,omitempty"`
	OriginID       string `json:"originId,omitempty"`
	UpstreamKey    string `json:"upstreamKey,omitempty"`
	UpdatedAt      string `json:"updatedAt,omitempty"`
}

// PolicyUsage summarizes how one Configuration references and binds a policy.
type PolicyUsage struct {
	ConfigID      string   `json:"configId"`
	ConfigName    string   `json:"configName"`
	BindingState  string   `json:"bindingState"` // "ok" | "missing_binding" | "missing_policy" | "incompatible"
	TargetSummary []string `json:"targetSummary"`
}

var (
	ErrRoutingMode         = errors.New("invalid routing mode")
	ErrRoutingRule         = errors.New("routing rule requires a condition or a single terminal fallback")
	ErrDNSMode             = errors.New("invalid DNS mode")
	ErrLocalDNS            = errors.New("local DNS requires an enabled policy with a default resolver")
	ErrPolicyUpstreamEmpty = errors.New("policy upstream layer is empty")
	ErrDuplicateItemID     = errors.New("duplicate item id across policy layers")
)

// PolicyError pairs a stable domain diagnostic/problem code with an error.
type PolicyError struct {
	Code string
	Err  error
}

func (e *PolicyError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %s", e.Code, e.Err.Error())
	}
	return e.Code
}

func (e *PolicyError) Unwrap() error { return e.Err }

// PolicyErrorCode extracts the stable error code from a policy projection error.
func PolicyErrorCode(err error) string {
	if err == nil {
		return ""
	}
	var pe *PolicyError
	if errors.As(err, &pe) && pe.Code != "" {
		return pe.Code
	}
	switch {
	case errors.Is(err, ErrPolicyUpstreamEmpty):
		return "POLICY_UPSTREAM_EMPTY"
	case errors.Is(err, ErrDuplicateItemID):
		return "DUPLICATE_POLICY_ITEM_ID"
	case errors.Is(err, ErrLocalDNS):
		return "DEFAULT_DNS_RESOLVER_REQUIRED"
	case errors.Is(err, ErrDNSMode):
		return "INVALID_DNS_RESOLVER"
	case errors.Is(err, ErrRoutingMode), errors.Is(err, ErrRoutingRule):
		return "INVALID_CLASSIFICATION"
	default:
		return "INVALID_INPUT"
	}
}
