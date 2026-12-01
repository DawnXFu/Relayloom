package kernel

import (
	"sync"
	"sync/atomic"
)

const BusyCode = "KERNEL_BUSY"

// DetectionGate is shared by all desktop entry points in this process.
var DetectionGate Gate

// Gate reserves the external kernel for one verification or detection task.
type Gate struct {
	busy atomic.Bool
}

func (g *Gate) TryLock() (release func(), ok bool) {
	if !g.busy.CompareAndSwap(false, true) {
		return nil, false
	}
	return sync.OnceFunc(func() { g.busy.Store(false) }), true
}

func (g *Gate) Busy() bool { return g.busy.Load() }
