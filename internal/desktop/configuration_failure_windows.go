package desktop

import (
	"relayloom/internal/application/configurations"
	"relayloom/internal/domain/resources"
)

// configurationFailure maps one lifecycle refusal onto the RPC code, dictionary
// key and conflict shape the transport has always returned. The application
// layer names the theme; this file owns the user-facing text.
func configurationFailure[T any](failed *configurations.Failure) Result[T] {
	if failed == nil {
		return Result[T]{}
	}
	if failed.Validation != nil {
		return validationProblem[T](*failed.Validation)
	}
	switch failed.Kind {
	case configurations.FailureInvalidReference:
		return validationFieldProblem[T](failed.Code, failed.Field)
	case configurations.FailureUpdating:
		return configurationConflict[T](failed.Code, failed.Revision)
	case configurations.FailureRevisionConflict:
		return problemKey[T]("REVISION_CONFLICT", "err.configurations.revisionConflict", nil)
	case configurations.FailureConfigRead:
		return problemKey[T]("RESOURCE_READ_FAILED", "err.configurations.configReadFailed", nil)
	case configurations.FailureConfigResourceRead:
		return problemKey[T]("RESOURCE_READ_FAILED", "err.configurations.configResourceReadFailed", nil)
	case configurations.FailureResourceRead:
		return problemKey[T]("RESOURCE_READ_FAILED", "err.configurations.resourceReadFailed", nil)
	case configurations.FailureOutboundsRead:
		return problemKey[T]("RESOURCE_READ_FAILED", "err.configurations.outboundsReadFailed", nil)
	case configurations.FailureImpactCompute:
		return problemKey[T]("RESOURCE_READ_FAILED", "err.configurations.impactComputeFailed", nil)
	case configurations.FailureTargetAllocate:
		return problemKey[T]("INTERNAL_ERROR", "err.configurations.targetIDAllocateFailed", nil)
	case configurations.FailureTakeOver:
		return problemKey[T]("MANAGEMENT_CHANGE_REQUIRED", "err.configurations.takeOverRequired", nil)
	case configurations.FailureWrite:
		return problemKey[T]("CONFIG_SAVE_FAILED", "err.configurations.configWriteFailed", nil)
	case configurations.FailureDeleteWrite:
		return problemKey[T]("CONFIG_SAVE_FAILED", "err.configurations.configSaveFailed", nil)
	case configurations.FailureWorkspaceUnavailable:
		return problemKey[T]("WORKSPACE_UNAVAILABLE", "err.configurations.workspaceUnavailable", nil)
	case configurations.FailureNotFound:
		return problemKey[T]("NOT_FOUND", "err.configurations.notFound", nil)
	case configurations.FailureInvalidTarget:
		return problemKey[T]("INVALID_TARGET", "err.configurations.invalidTarget", nil)
	case configurations.FailureConfirmationRequired:
		return problemKey[T]("CONFIRMATION_REQUIRED", "err.configurations.confirmationRequired", nil)
	case configurations.FailureExpansionLimit:
		return problemKey[T](resources.ExpansionLimit, "err.configurations.expansionLimit", nil)
	case configurations.FailureInternal:
		return problemKey[T]("INTERNAL_ERROR", "err.configurations.internalError", nil)
	default:
		return problemKey[T]("INTERNAL_ERROR", "err.configurations.internalError", nil)
	}
}
