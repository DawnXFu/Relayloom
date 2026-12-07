package sources

import "errors"

// Problem is one use-case failure with the stable code the transport returns.
// Distinct sentinels may share a code: the transport renders them with different
// localized messages, so it selects on the sentinel, not only on the code.
type Problem struct {
	Code string
	Err  error
}

func (p *Problem) Error() string {
	if p.Err != nil {
		return "sources: " + p.Code + ": " + p.Err.Error()
	}
	return "sources: " + p.Code
}

func (p *Problem) Unwrap() error { return p.Err }

func problem(code string) *Problem { return &Problem{Code: code} }

// Import failures.
var (
	// ErrPreviewAllocateFailed is a preview that could not allocate its token.
	ErrPreviewAllocateFailed = problem("INTERNAL_ERROR")
	// ErrPreviewSaveFailed is a preview that could not encode its pending state.
	ErrPreviewSaveFailed = problem("INTERNAL_ERROR")
	// ErrLastImportVerifyFailed cannot verify an already committed token.
	ErrLastImportVerifyFailed = problem("WORKSPACE_UNAVAILABLE")
	// ErrStaleConfirmation is an unknown, expired or cleared confirmation token.
	ErrStaleConfirmation = problem("STALE_CONFIRMATION")
	// ErrStaleWorkspacePreview is a confirmation whose base revision moved.
	ErrStaleWorkspacePreview = problem("STALE_CONFIRMATION")
	// ErrImportFailed is an import that could not be reconciled or stored.
	ErrImportFailed = problem("IMPORT_FAILED")
)

// Refresh failures.
var (
	// ErrSourceBusy reports an entry already being refreshed.
	ErrSourceBusy = problem("SOURCE_BUSY")
	// ErrRequestCancelled reports a refresh stopped by its caller.
	ErrRequestCancelled = problem("SOURCE_REQUEST_CANCELLED")
	// ErrNotFound reports a missing source or entry. Ports translate their own
	// sentinel to this value.
	ErrNotFound = problem("NOT_FOUND")
	// ErrEntryReadFailed is a refresh that could not read its stored snapshot.
	ErrEntryReadFailed = problem("SOURCE_READ_FAILED")
	// ErrStaticInputUnsupported is a refresh of an entry that has no remote URL.
	ErrStaticInputUnsupported = problem("INVALID_INPUT")
	// ErrRevisionConflict is a snapshot that moved while the fetch ran.
	ErrRevisionConflict = problem("REVISION_CONFLICT")
	// ErrAssociationReadFailed is a refresh that could not read the identity graph.
	ErrAssociationReadFailed = problem("SOURCE_READ_FAILED")
	// ErrAssociationUpdateFailed is a refresh whose identity graph could not be rebuilt.
	ErrAssociationUpdateFailed = problem("INTERNAL_ERROR")
	// ErrInternal is an unexpected encoding or allocation failure.
	ErrInternal = problem("INTERNAL_ERROR")
	// ErrSourceSaveFailed is a refresh that could not be persisted.
	ErrSourceSaveFailed = problem("SOURCE_SAVE_FAILED")
	// ErrSourceReadFailed is a batch refresh that could not list its entries.
	ErrSourceReadFailed = problem("SOURCE_READ_FAILED")
)

// Code reports the transport code carried by a use-case failure, or the empty
// string for an unexpected error.
func Code(err error) string {
	var problem *Problem
	if errors.As(err, &problem) {
		return problem.Code
	}
	return ""
}
