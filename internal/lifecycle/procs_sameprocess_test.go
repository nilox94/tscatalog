//go:build unix

package lifecycle

import (
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestSameProcessTrueWhenStartIDEmpty(t *testing.T) {
	cmd := exec.Command("sleep", "10")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(cmd.Process.Pid, syscall.SIGKILL) })
	restore := swapProcsSys(procsSys{
		kill: syscall.Kill,
		startID: func(int) (string, error) {
			t.Fatal("startID must not run when file start id is empty")
			return "", nil
		},
		now:   time.Now,
		sleep: time.Sleep,
	})
	defer restore()
	if !sameProcess(cmd.Process.Pid, "") {
		t.Fatal("empty start id means alive when signal 0 succeeds")
	}
}

func TestSameProcessFalseWhenStartIDDiffers(t *testing.T) {
	restore := swapProcsSys(procsSys{
		kill:    func(int, syscall.Signal) error { return nil },
		startID: func(int) (string, error) { return "other", nil },
		now:     time.Now,
		sleep:   func(time.Duration) {},
	})
	defer restore()
	if sameProcess(100, "mine") {
		t.Fatal("mismatch")
	}
}

func TestSignalOfIgnoresNonExitError(t *testing.T) {
	if got := signalOf(syscall.EINVAL); got != "" {
		t.Fatalf("got %q", got)
	}
}
