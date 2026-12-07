package desktop

// This file is the one place the desktop transport turns a failure from the
// application or repository layer into the Problem its response carries. A
// handler names the two problems its layer reports once, as a theme, and reuses
// that theme at every call site, so a new read cannot drift from the reads
// beside it and every message key stays re-renderable after a language switch.

import (
	"errors"

	"relayloom/internal/application/configurations"
	"relayloom/internal/application/delivery"
	"relayloom/internal/application/generation"
	"relayloom/internal/application/policies"
	"relayloom/internal/infrastructure/sqlite"
)

// problemSpec pairs the transport code of one failure with the dictionary key
// that renders it.
type problemSpec struct{ code, key string }

// spec names one problem; a theme below is a pair of specs.
func spec(code, key string) problemSpec { return problemSpec{code: code, key: key} }

// readFailures names how a handler reports the two ways a repository read can
// fail: the object is missing, or the read itself failed.
type readFailures struct {
	missing problemSpec
	failed  problemSpec
}

// check describes the failure of one repository read and reports nothing when
// the read succeeded, so the happy path stays unindented.
func (f readFailures) check[T any](value T, err error) (T, *Problem) {
	switch {
	case err == nil:
		return value, nil
	case notFoundError(err):
		return value, problemKey[T](f.missing.code, f.missing.key, nil).Error
	default:
		return value, problemKey[T](f.failed.code, f.failed.key, nil).Error
	}
}

// problem is check for handlers that only need the failure itself.
func (f readFailures) problem[T any](err error) *Problem {
	var value T
	_, problem := f.check(value, err)
	return problem
}

// writeFailures names how a handler reports the two ways a repository write can
// fail: the caller's expectation is stale, or the write itself failed.
type writeFailures struct {
	stale     problemSpec
	failed    problemSpec
	retryable bool
}

// check describes the failure of one repository write. A stale expectation is
// marked retryable when the theme asks for it, so the frontend can offer a
// reload without discarding the user's edit.
func (f writeFailures) check[T any](value T, err error) (T, *Problem) {
	switch {
	case err == nil:
		return value, nil
	case conflictError(err):
		res := problemKey[T](f.stale.code, f.stale.key, nil)
		res.Error.Retryable = f.retryable
		return value, res.Error
	default:
		return value, problemKey[T](f.failed.code, f.failed.key, nil).Error
	}
}

// problem is check for handlers that only need the failure itself.
func (f writeFailures) problem[T any](err error) *Problem {
	var value T
	_, problem := f.check(value, err)
	return problem
}

// notFoundError reports whether err stands for a missing object, whichever
// layer produced or wrapped it.
func notFoundError(err error) bool {
	return errors.Is(err, sqlite.ErrNotFound) || errors.Is(err, configurations.ErrNotFound) ||
		errors.Is(err, generation.ErrNotFound) || errors.Is(err, policies.ErrNotFound)
}

// staleError reports whether err means the caller worked from an out-of-date
// view of the workspace: the object changed under them or already vanished.
func staleError(err error) bool { return conflictError(err) || notFoundError(err) }

// conflictError reports whether err stands for a stale expectation.
func conflictError(err error) bool {
	return errors.Is(err, sqlite.ErrRevisionConflict) || errors.Is(err, policies.ErrRevisionConflict)
}

// mapApplicationError is the single entry point for a failure that crossed the
// application layer: a planning rejection contributes its field issues, and a
// repository sentinel picks the code and message its theme names. It answers an
// empty result only when err is nil.
func mapApplicationError[T any](err error, read readFailures) Result[T] {
	var rejection *configurations.Rejection
	if errors.As(err, &rejection) {
		return rejectionResult[T](rejection)
	}
	if problem := read.problem[T](err); problem != nil {
		return Result[T]{Error: problem}
	}
	return Result[T]{}
}

// rejectionResult renders what the application layer refused, keeping every
// field issue a validation result carries.
func rejectionResult[T any](rejection *configurations.Rejection) Result[T] {
	if rejection.Validation != nil {
		return validationProblem[T](*rejection.Validation)
	}
	return validationCodeProblem[T](rejection.Code)
}

// deliveryFailure maps one delivery refusal onto the RPC code, dictionary key
// and conflict shape the transport has always returned. The use case names the
// theme; this file owns the user-facing text.
func deliveryFailure[T any](failed *delivery.Failure) Result[T] {
	switch failed.Kind {
	case delivery.FailureConfirmation:
		return problemKey[T]("CONFIRMATION_REQUIRED", "err.export.confirmationRequired", nil)
	case delivery.FailureArtifactMissing:
		return problemKey[T]("ARTIFACT_MISSING", "err.export.artifactMissing", nil)
	case delivery.FailureDigest:
		return problemKey[T]("REVISION_CONFLICT", "err.export.revisionConflict", nil)
	case delivery.FailureInvalidTarget:
		return problemKey[T]("INVALID_INPUT", "err.subscription.invalidInput", nil)
	case delivery.FailureRead:
		return problemKey[T]("DELIVERY_UNAVAILABLE", "err.subscription.deliveryReadFailed", nil)
	case delivery.FailureSave:
		return problemKey[T]("DELIVERY_UNAVAILABLE", "err.subscription.deliverySaveFailed", nil)
	case delivery.FailureUpdating:
		return configurationConflict[T]("CONFIGURATION_UPDATING", "")
	default:
		// FailureInternal, and a served refusal that never reaches the transport
		// (the listener answers it as not-found): report the generic internal
		// failure instead of inventing a message.
		return problemKey[T]("INTERNAL_ERROR", "err.subscription.internalError", nil)
	}
}
