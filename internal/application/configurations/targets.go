package configurations

import (
	"errors"
	"slices"

	"relayloom/internal/domain/resources"
)

// Target identity normalization failures. The two cases stay distinct so a
// transport can keep its existing "unknown target" and "cannot allocate"
// messages.
var (
	ErrInvalidTargetIdentity  = errors.New("configurations: target identity is not from the stored definition")
	ErrTargetIdentityAllocate = errors.New("configurations: target identity allocation failed")
)

// NormalizeTargetIDs keeps the stored identity of every existing target and
// mints one for each new target, preserving the draft order. It is shared by the
// definition save pipeline and the resource-edit path.
func NormalizeTargetIDs(targets []resources.Target, previous *resources.Configuration, newID func() (string, error)) error {
	for index := range targets {
		if targets[index].ID != "" {
			if previous == nil || !slices.Contains(previous.Targets, targets[index]) {
				return ErrInvalidTargetIdentity
			}
			continue
		}
		id, err := newID()
		if err != nil {
			return ErrTargetIdentityAllocate
		}
		targets[index].ID = id
	}
	return nil
}
