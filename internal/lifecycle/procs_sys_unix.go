//go:build unix

package lifecycle

import (
	"syscall"
	"time"
)

// procsSys is the host process table's view of signals, identity, and time.
type procsSys struct {
	kill    func(pid int, sig syscall.Signal) error
	startID func(pid int) (string, error)
	now     func() time.Time
	sleep   func(time.Duration)
}

func defaultProcsSys() procsSys {
	return procsSys{
		kill:    syscall.Kill,
		startID: processStartID,
		now:     time.Now,
		sleep:   time.Sleep,
	}
}

var activeProcsSys = defaultProcsSys()

func swapProcsSys(s procsSys) func() {
	prev := activeProcsSys
	activeProcsSys = s
	return func() { activeProcsSys = prev }
}
