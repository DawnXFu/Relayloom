package generation

// Plan is the durable publication plan of one target. DesiredEpoch advances
// whenever the resolved inputs change; AppliedEpoch advances only when a result
// is committed, so a target needs work exactly while the two differ.
//
// The plan lives in the domain layer for the same reason State does: the
// repository persists it and the application layer plans against it, and
// neither may depend on the other's package.
type Plan struct {
	DesiredEpoch   int64
	AppliedEpoch   int64
	ObservedSeq    int64
	DependencyHash string
	FirstDirtyAt   int64
	LastDirtyAt    int64
}
