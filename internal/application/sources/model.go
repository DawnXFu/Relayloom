package sources

import (
	"time"

	"relayloom/internal/domain/source"
)

// RefreshState is the persisted refresh status of one source entry. Its JSON
// keys are the stored payload format; the Windows transport mirrors the same
// fields in its RPC DTO and must keep both in sync.
type RefreshState struct {
	State           string `json:"state"`
	Code            string `json:"code,omitempty"`
	LastAttempt     string `json:"lastAttempt,omitempty"`
	LastSuccess     string `json:"lastSuccess,omitempty"`
	Failures        int    `json:"failures,omitempty"`
	Added           int    `json:"added"`
	Removed         int    `json:"removed"`
	Changed         int    `json:"changed"`
	Conflicts       int    `json:"conflicts"`
	MetadataChanged bool   `json:"metadataChanged"`
}

// RequestProfile is the subscription request the refresh port needs. Only the
// adapter that performs the request decides how to apply each field.
type RequestProfile struct {
	URL           string
	UserAgent     string
	Accept        string
	Authorization string
}

// Validators are the conditional-request validators a refresh round-trips so an
// unchanged subscription costs a 304 instead of a full download.
type Validators struct {
	Identity     string
	ETag         string
	LastModified string
	HasSnapshot  bool
}

// ServiceMetadata is the optional subscription metadata shown to the user.
type ServiceMetadata struct {
	Upload   *uint64
	Download *uint64
	Total    *uint64
	Expires  *time.Time
}

// EntryState is the persisted payload of one source entry. It is business state:
// the transport encodes it, but every transition below is decided here.
type EntryState struct {
	Input      source.Input
	Profile    *RequestProfile
	Validators Validators
	Metadata   ServiceMetadata
	Refresh    RefreshState
	Manual     bool
}

// Entry identifies a stored provider entry. SourceID and Kind are empty only
// when a caller lists entries across sources.
type Entry struct {
	ID       string
	SourceID string
	Kind     string
}

// ImportCommit is one new source entry the import use case writes.
type ImportCommit struct {
	SourceID string
	EntryID  string
	Name     string
	Kind     string
	Payload  []byte
	Revision int64
	Graph    []byte
	Identity source.IdentityState
}

// RefreshCommit is one refreshed entry snapshot. A zero ExpectedRevision keeps
// the unconditional write a scheduled refresh uses.
type RefreshCommit struct {
	SourceID         string
	EntryID          string
	Payload          []byte
	Graph            []byte
	Identity         source.IdentityState
	ExpectedRevision int64
}

// RefreshPolicy is the stored auto-refresh policy resolved for one pass.
type RefreshPolicy struct {
	IntervalMinutes int
	Disabled        bool
}

// FetchResult is what a subscription fetch port reports back.
type FetchResult struct {
	Input      source.Input
	Validators Validators
	Metadata   ServiceMetadata
	Unchanged  bool
	Code       string
}

// Receipt is the stored identity of one committed import.
type Receipt struct {
	SourceID string
	EntryID  string
	Sequence int64
}

// Preview is the summary a confirmable import preview returns.
type Preview struct {
	Token         string
	Format        string
	CompleteCount int
	IssueCount    int
	OtherCount    int
	Code          string
}

// PreviewRequest is the parsed intake one preview describes. The transport
// parses text and file input and performs the initial URL fetch because it owns
// file handles and the subscription adapter; everything from the parsed input
// onward belongs to the use case.
type PreviewRequest struct {
	Name     string
	Kind     string
	Revision int64
	State    EntryState
}

// RefreshResult is one refreshed entry: its new sequence, or the failure code
// when the entry could not be refreshed.
type RefreshResult struct {
	EntryID  string
	Sequence int64
	Refresh  RefreshState
}
