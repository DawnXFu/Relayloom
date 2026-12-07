package desktop

import "relayloom/internal/application/policies"

// policyFailure maps one policy use-case refusal onto the RPC code, dictionary
// key and conflict shape the transport has always returned. Domain validation
// codes fall through to the existing validation code renderer.
func policyFailure[T any](failed *policies.Error) Result[T] {
	if failed == nil {
		return Result[T]{}
	}
	if failed.Validation != nil {
		return validationProblem[T](*failed.Validation)
	}
	switch failed.Code {
	case policies.CodeInvalidInput:
		return problemKey[T]("INVALID_INPUT", "err.policy.invalidInput", nil)
	case policies.CodeNotFound:
		return problemKey[T]("NOT_FOUND", "err.policy.notFound", nil)
	case policies.CodeOwnerNotFound:
		return problemKey[T]("NOT_FOUND", "err.configurations.notFound", nil)
	case policies.CodeReadFailed:
		return problemKey[T]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	case policies.CodeSaveFailed:
		return problemKey[T]("POLICY_SAVE_FAILED", "err.policy.saveFailed", nil)
	case policies.CodeDeleteFailed:
		return problemKey[T]("POLICY_DELETE_FAILED", "err.policy.deleteFailed", nil)
	case policies.CodeRevisionConflict:
		result := problemKey[T]("REVISION_CONFLICT", "err.policy.revisionConflict", nil)
		if failed.CurrentRevision != "" {
			result.Error.CurrentRevision = failed.CurrentRevision
			result.Error.Retryable = true
		}
		return result
	default:
		return validationCodeProblem[T](failed.Code)
	}
}
