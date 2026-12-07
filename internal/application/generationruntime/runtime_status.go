package generationruntime

import "context"

// Status classifies the publication state of one target for the status reader.
//
// The state and its plan are read as one record: a status that read the plan
// after a publication landed would report "stale" for an artifact that is
// already current, and the reverse would hide one that is not.
func (r *Runtime) Status(ctx context.Context, targetID string) (Status, error) {
	record, err := r.ports.ReadRecord(ctx, targetID)
	if err != nil {
		return Status{}, err
	}
	defer clear(record.State.Artifact)
	status := Status{
		State:        StateMissing,
		Digest:       record.State.Digest,
		LastSuccess:  record.State.LastSuccess,
		Diagnostics:  record.State.Diagnostics,
		DesiredEpoch: record.Plan.DesiredEpoch,
		AppliedEpoch: record.Plan.AppliedEpoch,
	}
	if status.Digest != "" {
		status.State = StateCurrent
		// A published artifact with diagnostics or an unapplied plan is the
		// previous successful output standing in for one that could not be
		// produced; the reader has to say so rather than show it as current.
		if len(status.Diagnostics) > 0 || status.DesiredEpoch != status.AppliedEpoch {
			status.State = StateStale
		}
	}
	return status, nil
}
