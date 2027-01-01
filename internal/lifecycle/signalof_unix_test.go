//go:build unix

package lifecycle

import (
	"os/exec"
	"syscall"
	"testing"
)

func TestSignalOfEmptyOnNilError(t *testing.T) {
	if signalOf(nil) != "" {
		t.Fatal("want empty")
	}
}

func TestSignalOfReturnsSignalName(t *testing.T) {
	cmd := exec.Command("sh", "-c", "kill -TERM $$")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Run(); err == nil {
		t.Fatal("expected signal exit")
	} else if got := signalOf(err); got == "" {
		t.Fatalf("signalOf(%v) empty", err)
	}
}
