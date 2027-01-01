//go:build unix

package lifecycle

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
)

func TestDetachedAliveFalseForMissingPidfile(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if detachedAlive("missing", 0) {
		t.Fatal("expected false")
	}
}

func TestSameProcessRejectsNonPositivePID(t *testing.T) {
	if sameProcess(0, "id") || sameProcess(-1, "id") {
		t.Fatal("non-positive pid")
	}
}

func TestSameProcessTrueWhenIDMatches(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(cmd.Process.Pid, syscall.SIGKILL) })
	sid, err := processStartID(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	if !sameProcess(cmd.Process.Pid, sid) {
		t.Fatal("expected match")
	}
}

func TestDetachedAliveWithLivePidfile(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(cmd.Process.Pid, syscall.SIGKILL) })
	sid, err := processStartID(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	path, err := pidPath("live", 0)
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf("%d\n%s\n", cmd.Process.Pid, sid)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if !detachedAlive("live", 0) {
		t.Fatal("expected alive")
	}
}
