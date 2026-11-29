package kernel

import (
	"sync"
	"sync/atomic"
)

const BusyCode = "KERNEL_BUSY"
const BusyMessage = "外部检测内核正忙，当前不接受其他内核任务，请稍后再试。"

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
