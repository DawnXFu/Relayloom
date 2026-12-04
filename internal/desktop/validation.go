package desktop

import "relayloom/internal/domain/resources"

// validationMessageKey maps a validation code to its dictionary key. Every code
// keeps a granular message so a DNS bootstrap failure is not folded into one
// generic "invalid DNS" row, and the same code reads the same everywhere a
// draft is validated.
func validationMessageKey(code string) string {
	switch code {
	case "MANAGEMENT_CHANGE_REQUIRED":
		return "err.configurations.takeOverRequired"
	case "REFRESH_FAILED":
		return "err.configurations.refreshFailed"
	case "UPSTREAM_OBJECT_NOT_FOUND":
		return "err.configurations.upstreamObjectNotFound"
	case "SOURCE_REQUEST_CANCELLED":
		return "err.sourcerefresh.sourceRequestCancelled"
	case "CONFIRMATION_REQUIRED":
		return "err.configurations.confirmationRequired"
	case "OBJECT_OUT_OF_SCOPE":
		return "err.configurations.objectOutOfScope"
	case resources.ExpansionLimit:
		return "err.configurations.expansionLimit"
	case "POLICY_UPSTREAM_EMPTY":
		return "err.policy.upstreamEmpty"
	case "DUPLICATE_POLICY_ITEM_ID":
		return "err.policy.duplicateItemId"
	case "INVALID_RULE_ATOM":
		return "err.rules.invalidRuleAtom"
	case "UNSUPPORTED_CAPABILITY":
		return "err.rules.unsupportedCapability"
	case "INVALID_REFERENCE":
		return "err.validation.invalidReference"
	case "INVALID_BINDING":
		return "err.validation.invalidBinding"
	case "INVALID_TARGET":
		return "err.validation.invalidTarget"
	case "INVALID_CONNECTION_PREFERENCE":
		return "err.validation.invalidConnectionPreference"
	case "CYCLE_DETECTED":
		return "err.validation.cycleDetected"
	case "INVALID_DNS_RESOLVER":
		return "err.validation.invalidDnsResolver"
	case "INVALID_DNS_BOOTSTRAP":
		return "err.validation.invalidDnsBootstrap"
	case "DNS_BOOTSTRAP_CYCLE":
		return "err.validation.dnsBootstrapCycle"
	case "DEFAULT_DNS_RESOLVER_REQUIRED":
		return "err.validation.dnsDefaultResolverRequired"
	case "DNS_RULE_INAPPLICABLE":
		return "err.validation.dnsRuleInapplicable"
	case "INVALID_DNS_ADDRESS":
		return "err.validation.invalidDnsAddress"
	case "UNSUPPORTED_DNS_PROTOCOL":
		return "err.validation.unsupportedDnsProtocol"
	case "DNS_BOOTSTRAP_REQUIRED":
		return "err.validation.dnsBootstrapRequired"
	case "INVALID_DNS_REQUIREMENT":
		return "err.validation.invalidDnsRequirement"
	case "INVALID_CLASSIFICATION":
		return "err.validation.invalidClassification"
	case "FINAL_CLASSIFICATION_REQUIRED":
		return "err.validation.finalClassificationRequired"
	case "INVALID_RULE_SET":
		return "err.validation.invalidRuleSet"
	case "INVALID_RULE_PACK":
		return "err.validation.invalidRulePack"
	default:
		return "err.validation.invalidField"
	}
}

// validationProblem converts a domain validation result into a Problem. Every
// issue keeps its own row and precise field path so the form can highlight the
// exact input.
func validationProblem[T any](result resources.ValidationResult) Result[T] {
	issues := make([]FieldIssue, 0, len(result.Issues))
	for _, issue := range result.Issues {
		key := validationMessageKey(issue.Code)
		issues = append(issues, fieldIssue(issue.Path, issue.Code, key, issue.Params))
	}
	problem := Problem{FieldIssues: issues, DiagnosticIDs: []string{}, Params: map[string]string{}}
	if len(issues) > 0 {
		problem.Code = issues[0].Code
		problem.Message, problem.MessageKey = issues[0].Message, issues[0].MessageKey
		problem.Params = issues[0].Params
	}
	return Result[T]{Error: &problem}
}

// validationCodeProblem builds a problem for callers that only carry a code.
func validationCodeProblem[T any](code string) Result[T] {
	return problemKey[T](code, validationMessageKey(code), nil)
}

// validationFieldProblem builds a problem for one code that is already tied to
// a known field, such as a missing routing-policy reference.
func validationFieldProblem[T any](code, path string) Result[T] {
	key := validationMessageKey(code)
	issue := fieldIssue(path, code, key, nil)
	return Result[T]{Error: &Problem{
		Code: code, Message: issue.Message, MessageKey: key, Params: map[string]string{},
		FieldIssues: []FieldIssue{issue}, DiagnosticIDs: []string{},
	}}
}
