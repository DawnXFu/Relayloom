package desktop

import (
	"context"

	"relayloom/internal/application/delivery"
	"relayloom/internal/application/generation"
	"relayloom/internal/infrastructure/sqlite"
)

// deliveryPorts adapts the sqlite workspace to the delivery use-case ports.
//
// Every method is a plain repository call. The transport holds the lock each
// use case owes — the workspace mutex for an export or a credential change, the
// subscription guard for a served request — and that mutex is not reentrant, so
// taking it here would deadlock the first read.
type deliveryPorts struct{ workspace *sqlite.Workspace }

func (p deliveryPorts) TargetDescriptor(ctx context.Context, targetID string) (string, string, error) {
	return p.workspace.TargetDescriptor(ctx, targetID)
}

func (p deliveryPorts) TargetFormat(ctx context.Context, targetID string) (string, error) {
	return p.workspace.TargetFormat(ctx, targetID)
}

// PublishedState is the record the generation runtime commits. Reading it
// through the same repository is what keeps an export and a subscription on one
// authority: neither renders a new artifact, and neither can see a state the
// runtime never published.
func (p deliveryPorts) PublishedState(ctx context.Context, targetID string) (generation.State, error) {
	return p.workspace.GenerationState(ctx, targetID)
}

func (p deliveryPorts) Subscription(ctx context.Context, targetID string) (delivery.Subscription, error) {
	entry, err := p.workspace.Subscription(ctx, targetID)
	return delivery.Subscription(entry), err
}

func (p deliveryPorts) SaveSubscription(ctx context.Context, targetID string, value delivery.Subscription, digest []byte) error {
	return p.workspace.SaveSubscription(ctx, targetID, sqlite.Subscription(value), digest)
}

func (p deliveryPorts) SubscriptionTarget(ctx context.Context, digest []byte) (string, error) {
	return p.workspace.SubscriptionTarget(ctx, digest)
}

func (p deliveryPorts) Revision(ctx context.Context) (int64, error) {
	settings, err := p.workspace.Settings(ctx)
	return settings.Revision, err
}
