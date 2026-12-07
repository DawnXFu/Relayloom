// Package delivery owns the published-artifact delivery use cases the desktop
// transport used to embed: which artifact a target publishes, how an export
// selects it, and the subscription credential that authorizes a loopback read.
//
// It is transport free on purpose. Format mapping, digest verification,
// credential rotation and bearer-secret validation are decided here; the host
// keeps only what needs syscalls — the save dialog, the file write and the
// loopback listener — plus the locking its workspace needs. A future Linux,
// macOS or Android host assembles the same use cases over its own delivery
// surfaces.
//
// Both surfaces read the artifact through the same published-state port, the
// record the generation runtime commits, so an export and a subscription can
// never disagree about what a target currently serves. Neither of them renders:
// a target without a published artifact is a refusal, never a regeneration.
//
// The caller owns locking. The desktop takes the workspace mutex for an export
// or a credential change and the subscription guard for a served request, so
// the ports below are plain repository calls; a host with a single-writer store
// supplies its own discipline instead.
package delivery

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"

	"relayloom/internal/application/generation"
)

// FailureKind names the theme of one refused delivery operation. The transport
// maps the theme onto its RPC code and message key: this layer never carries
// dictionary text.
type FailureKind string

const (
	// FailureConfirmation refuses an export that did not arrive confirmed: a
	// missing secret confirmation, a malformed target identity or a digest of
	// the wrong shape. The transport has always reported all three the same way.
	FailureConfirmation FailureKind = "confirmation-required"
	// FailureInvalidTarget refuses a credential change for a malformed target.
	FailureInvalidTarget FailureKind = "invalid-target"
	// FailureArtifactMissing refuses an export whose target is unknown, whose
	// format cannot be delivered, or which has no published artifact.
	FailureArtifactMissing FailureKind = "artifact-missing"
	// FailureDigest refuses an export whose confirmed digest is not the one the
	// published artifact carries, which means the artifact moved on since the
	// user saw it.
	FailureDigest FailureKind = "digest-conflict"
	// FailureRead reports a workspace read a change depended on.
	FailureRead FailureKind = "read-failed"
	// FailureSave reports a subscription write that failed.
	FailureSave FailureKind = "save-failed"
	// FailureUpdating reports that the configuration owning the target is being
	// refreshed, so the credential must not change underneath it.
	FailureUpdating FailureKind = "updating"
	// FailureInternal reports a credential that could not be generated.
	FailureInternal FailureKind = "internal"
	// FailureDenied reports a served request that no enabled credential
	// authorizes. Every refusal of a served request is denied: the listener
	// answers with the same not-found it has always used, so a caller never
	// learns whether a secret exists.
	FailureDenied FailureKind = "denied"
)

// Failure is one refused delivery operation.
type Failure struct{ Kind FailureKind }

func (f *Failure) Error() string { return "delivery: " + string(f.Kind) }

func failure(kind FailureKind) *Failure { return &Failure{Kind: kind} }

// Subscription is one target's stored delivery credential. The token is the
// decrypted secret; the caller wipes it once it has composed the URL or the
// request it authorizes.
type Subscription struct {
	Token   []byte
	Enabled bool
}

// Ports is the workspace access the delivery use cases consume.
type Ports interface {
	// TargetDescriptor returns the format of a target and the name of the
	// configuration that owns it, for the request that needs the file name.
	TargetDescriptor(ctx context.Context, targetID string) (format, configName string, err error)
	// TargetFormat returns the format of a target alone, for the export that
	// re-reads it after the user chose a destination.
	TargetFormat(ctx context.Context, targetID string) (string, error)
	// PublishedState returns the artifact state the generation runtime last
	// committed for a target. It is a read of the record the runtime writes: a
	// target with no successful publication reports an empty digest.
	PublishedState(ctx context.Context, targetID string) (generation.State, error)
	// Subscription returns the stored credential of one target. A target that
	// never had one answers an empty subscription, not an error.
	Subscription(ctx context.Context, targetID string) (Subscription, error)
	// SaveSubscription stores a credential together with the digest the
	// listener resolves it by.
	SaveSubscription(ctx context.Context, targetID string, value Subscription, digest []byte) error
	// SubscriptionTarget resolves the target an enabled subscription digest
	// belongs to. An unknown digest answers an empty id, not an error.
	SubscriptionTarget(ctx context.Context, digest []byte) (string, error)
	// Revision returns the workspace change sequence a delivery notification
	// carries.
	Revision(ctx context.Context) (int64, error)
}

// Refreshing reports whether the configuration that owns a target is being
// refreshed right now. It is host state — the refresh registry is not migrated
// here — and a host without one passes nil.
type Refreshing func(ctx context.Context, targetID string) (bool, error)

// Service owns the delivery use cases of one workspace.
type Service struct {
	ports      Ports
	refreshing Refreshing
}

// New assembles the delivery use cases over the given ports.
func New(ports Ports, refreshing Refreshing) *Service {
	return &Service{ports: ports, refreshing: refreshing}
}

// ExportRequest is one artifact export the user confirmed.
type ExportRequest struct {
	TargetID       string
	ExpectedDigest string
	ConfirmSecrets bool
}

// ExportPlan is the destination-independent part of an export: the format the
// target publishes, the extension the chosen path must carry and the file name
// to suggest.
type ExportPlan struct {
	Format    string
	Extension string
	Media     string
	Filename  string
}

// Export is a published artifact verified against the digest the user
// confirmed. The transport writes Content to the path it validated against the
// plan's extension.
type Export struct {
	Format  string
	Digest  string
	Content []byte
}

// Artifact is one published artifact as a subscription serves it: the bytes,
// the media type and the download name. The target they belong to is
// deliberately absent — the bearer secret is the only identity the listener
// handles.
type Artifact struct {
	Content  []byte
	Media    string
	Filename string
}

// Change is one subscription credential change. A nil Enabled leaves the
// stored flag alone; Rotate mints a new secret even when one exists.
type Change struct {
	TargetID string
	Enabled  *bool
	Rotate   bool
}

// PlanExport validates the confirmed export request and resolves the format the
// dialog offers. The artifact itself is not read yet: the user may cancel, and
// the published bytes are re-verified against the descriptor after the choice.
func (s *Service) PlanExport(ctx context.Context, request ExportRequest) (ExportPlan, *Failure) {
	if !validID(request.TargetID) || len(request.ExpectedDigest) != 64 || !request.ConfirmSecrets {
		return ExportPlan{}, failure(FailureConfirmation)
	}
	style, configName, err := s.describe(ctx, request.TargetID)
	if err != nil {
		return ExportPlan{}, failure(FailureArtifactMissing)
	}
	return ExportPlan{
		Format:    style.Format,
		Extension: style.Extension,
		Media:     style.Media,
		Filename:  style.Filename(configName),
	}, nil
}

// ReadExport re-reads the target's format and its published artifact after the
// user chose a destination, and verifies that the bytes are still the ones the
// user confirmed.
func (s *Service) ReadExport(ctx context.Context, request ExportRequest) (Export, *Failure) {
	if !request.ConfirmSecrets {
		return Export{}, failure(FailureConfirmation)
	}
	format, err := s.ports.TargetFormat(ctx, request.TargetID)
	if err != nil {
		return Export{}, failure(FailureArtifactMissing)
	}
	style, deliverable := FormatFor(format)
	if !deliverable {
		return Export{}, failure(FailureArtifactMissing)
	}
	state, err := s.ports.PublishedState(ctx, request.TargetID)
	if err != nil || len(state.Artifact) == 0 {
		// A failed decode can still have filled the artifact field before it
		// reported the error, so the bytes are wiped on the refusal path too.
		clear(state.Artifact)
		return Export{}, failure(FailureArtifactMissing)
	}
	sum := sha256.Sum256(state.Artifact)
	if state.Digest != request.ExpectedDigest || state.Digest != hex.EncodeToString(sum[:]) {
		clear(state.Artifact)
		return Export{}, failure(FailureDigest)
	}
	return Export{Format: style.Format, Digest: state.Digest, Content: state.Artifact}, nil
}

// Credential reads one target's subscription credential.
func (s *Service) Credential(ctx context.Context, targetID string) (Subscription, *Failure) {
	entry, err := s.ports.Subscription(ctx, targetID)
	if err != nil {
		return Subscription{}, failure(FailureRead)
	}
	return entry, nil
}

// Change enables, disables or rotates one subscription credential and returns
// the workspace sequence the delivery notification carries.
//
// The stored flag is only written when the caller asked for it, so re-enabling
// a subscription keeps the URL the user already handed to a client. A target
// whose first change disables it still gets a credential, so the subscription
// exists from then on — disabled, with a URL that serves nothing until enabled.
func (s *Service) Change(ctx context.Context, change Change) (int64, *Failure) {
	if !validID(change.TargetID) {
		return 0, failure(FailureInvalidTarget)
	}
	// A definition refresh rewrites the configuration the target belongs to, so
	// a credential change would race the targets it is about to add or remove.
	if s.refreshing != nil {
		busy, err := s.refreshing(ctx, change.TargetID)
		if err != nil {
			return 0, failure(FailureRead)
		}
		if busy {
			return 0, failure(FailureUpdating)
		}
	}
	entry, err := s.ports.Subscription(ctx, change.TargetID)
	if err != nil {
		return 0, failure(FailureRead)
	}
	defer clear(entry.Token)
	if change.Enabled != nil {
		entry.Enabled = *change.Enabled
	}
	if change.Rotate || len(entry.Token) == 0 {
		token := make([]byte, 32)
		defer clear(token)
		if _, err := rand.Read(token); err != nil {
			return 0, failure(FailureInternal)
		}
		entry.Token = token
	}
	digest := sha256.Sum256(entry.Token)
	if err := s.ports.SaveSubscription(ctx, change.TargetID, entry, digest[:]); err != nil {
		return 0, failure(FailureSave)
	}
	// The notification sequence is read after the write; a workspace that
	// cannot report it still keeps the change, exactly as before.
	revision, _ := s.ports.Revision(ctx)
	return revision, nil
}

// Serve resolves one loopback request into the artifact its bearer secret
// authorizes.
func (s *Service) Serve(ctx context.Context, secret []byte) (Artifact, *Failure) {
	if len(secret) == 0 {
		return Artifact{}, failure(FailureDenied)
	}
	digest := sha256.Sum256(secret)
	targetID, err := s.ports.SubscriptionTarget(ctx, digest[:])
	if err != nil || targetID == "" {
		return Artifact{}, failure(FailureDenied)
	}
	entry, err := s.ports.Subscription(ctx, targetID)
	defer clear(entry.Token)
	if err != nil || !entry.Enabled || subtle.ConstantTimeCompare(entry.Token, secret) != 1 {
		return Artifact{}, failure(FailureDenied)
	}
	style, configName, err := s.describe(ctx, targetID)
	if err != nil {
		return Artifact{}, failure(FailureDenied)
	}
	state, err := s.ports.PublishedState(ctx, targetID)
	if err != nil || len(state.Artifact) == 0 {
		clear(state.Artifact)
		return Artifact{}, failure(FailureDenied)
	}
	return Artifact{Content: state.Artifact, Media: style.Media, Filename: style.Filename(configName)}, nil
}

// describe resolves the delivery format and owning configuration name of one
// target. Both readers go through it, so an exported file and a served
// subscription name and type the same artifact the same way.
func (s *Service) describe(ctx context.Context, targetID string) (Format, string, error) {
	format, configName, err := s.ports.TargetDescriptor(ctx, targetID)
	if err != nil {
		return Format{}, "", err
	}
	style, deliverable := FormatFor(format)
	if !deliverable {
		return Format{}, "", errors.New("delivery: target format is not deliverable")
	}
	return style, configName, nil
}

// validID reports whether value is the canonical lower-case UUID every target
// carries. It mirrors the identity shape the transport used to check before
// the use case existed, without importing the UUID package into this layer.
func validID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for index := 0; index < len(value); index++ {
		c := value[index]
		if index == 8 || index == 13 || index == 18 || index == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
