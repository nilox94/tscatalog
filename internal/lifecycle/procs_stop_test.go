//go:build unix

package lifecycle

import (
	"errors"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestStopPIDRejectsStartIDMismatchNeverSignals(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path, err := pidPath("mis", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("100\nwrong-id\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var kills []int
	restore := swapProcsSys(procsSys{
		kill: func(pid int, sig syscall.Signal) error {
			kills = append(kills, pid)
			return nil
		},
		startID: func(pid int) (string, error) { return "live-id", nil },
		now:     time.Now,
		sleep:   func(time.Duration) {},
	})
	defer restore()

	err = stopPID("mis", 0, "0")
	var stale stalePidfileError
	if !errors.As(err, &stale) {
		t.Fatalf("got %v", err)
	}
	for _, pid := range kills {
		if pid != 100 && pid != -100 {
			t.Fatalf("unexpected kill pid %d", pid)
		}
	}
	if len(kills) != 1 || kills[0] != 100 {
		t.Fatalf("signal 0 only, got kills %v", kills)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatal("pidfile should be removed")
	}
}

func TestStopPIDWritesIntentBeforeSignalRemovesOnSignalFailure(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := os.WriteFile(mustPidPath(t, "int", 0), []byte("200\nsid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := "0"
	intent, err := stopIntentPath("int", id)
	if err != nil {
		t.Fatal(err)
	}
	var sawIntentBeforeTerm bool
	restore := swapProcsSys(procsSys{
		kill: func(pid int, sig syscall.Signal) error {
			if sig == syscall.SIGTERM {
				if _, e := os.Stat(intent); e == nil {
					sawIntentBeforeTerm = true
				}
				return errors.New("signal refused")
			}
			return nil
		},
		startID: func(pid int) (string, error) { return "sid", nil },
		now:     time.Now,
		sleep:   func(time.Duration) {},
	})
	defer restore()

	if err := stopPID("int", 0, id); err == nil {
		t.Fatal("expected error")
	}
	if !sawIntentBeforeTerm {
		t.Fatal("intent must exist before SIGTERM")
	}
	if _, e := os.Stat(intent); !os.IsNotExist(e) {
		t.Fatal("intent must be removed when signal fails")
	}
}

func TestStopPIDSIGTERMToProcessGroup(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := os.WriteFile(mustPidPath(t, "grp", 0), []byte("300\nsid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var termPid int
	termed := false
	restore := swapProcsSys(procsSys{
		kill: func(pid int, sig syscall.Signal) error {
			if sig == syscall.SIGKILL {
				t.Fatal("SIGKILL should not run when process exits in grace")
			}
			if sig == syscall.SIGTERM {
				termPid = pid
				termed = true
			}
			return nil
		},
		startID: func(pid int) (string, error) {
			if termed {
				return "reused", nil
			}
			return "sid", nil
		},
		now:   time.Now,
		sleep: func(time.Duration) {},
	})
	defer restore()

	if err := stopPID("grp", 0, "0"); err != nil {
		t.Fatal(err)
	}
	if termPid != -300 {
		t.Fatalf("SIGTERM pid %d want -300", termPid)
	}
}

func TestStopPIDSIGKILLAfterStopGraceDuration(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := os.WriteFile(mustPidPath(t, "hard", 0), []byte("400\nsid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Unix(0, 0)
	now := start
	var sigKillAt time.Time
	restore := swapProcsSys(procsSys{
		kill: func(pid int, sig syscall.Signal) error {
			if sig == syscall.SIGKILL {
				sigKillAt = now
			}
			return nil
		},
		startID: func(pid int) (string, error) { return "sid", nil },
		now:     func() time.Time { return now },
		sleep:   func(d time.Duration) { now = now.Add(d) },
	})
	defer restore()
	_ = stopPID("hard", 0, "0")
	if sigKillAt.Sub(start) < stopGrace {
		t.Fatalf("SIGKILL at %v want >= %v after start", sigKillAt.Sub(start), stopGrace)
	}
}

func TestStopPIDSIGKILLAfterGrace(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := os.WriteFile(mustPidPath(t, "hard", 0), []byte("400\nsid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(0, 0)
	var sigs []syscall.Signal
	restore := swapProcsSys(procsSys{
		kill: func(pid int, sig syscall.Signal) error {
			sigs = append(sigs, sig)
			return nil
		},
		startID: func(pid int) (string, error) { return "sid", nil },
		now:     func() time.Time { return now },
		sleep:   func(d time.Duration) { now = now.Add(d) },
	})
	defer restore()

	err := stopPID("hard", 0, "0")
	want := "hard: pid 400 still alive after SIGKILL"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v want %q", err, want)
	}
	var stops []syscall.Signal
	for _, sig := range sigs {
		if sig == syscall.SIGTERM || sig == syscall.SIGKILL {
			stops = append(stops, sig)
		}
	}
	if len(stops) < 2 || stops[0] != syscall.SIGTERM || stops[1] != syscall.SIGKILL {
		t.Fatalf("stops %v all %v", stops, sigs)
	}
}

func TestStopPIDESRCHIsAlreadyGone(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := os.WriteFile(mustPidPath(t, "gone", 0), []byte("500\nsid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	termed := false
	restore := swapProcsSys(procsSys{
		kill: func(pid int, sig syscall.Signal) error {
			if sig == syscall.SIGTERM {
				termed = true
				return syscall.ESRCH
			}
			return nil
		},
		startID: func(pid int) (string, error) {
			if termed {
				return "reused", nil
			}
			return "sid", nil
		},
		now:   time.Now,
		sleep: func(time.Duration) {},
	})
	defer restore()
	if err := stopPID("gone", 0, "0"); err != nil {
		t.Fatal(err)
	}
}

func TestStopPIDRejectsBadPidfile(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path, err := pidPath("badpid", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("0\nabc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := stopPID("badpid", 0, "0"); err == nil {
		t.Fatal("pid 0 should not be signaled")
	}
	if err := os.WriteFile(path, []byte("123\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := stopPID("badpid", 0, "0"); err == nil {
		t.Fatal("missing start id should not be signaled")
	}
}

func mustPidPath(t *testing.T, name string, index int) string {
	t.Helper()
	p, err := pidPath(name, index)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
