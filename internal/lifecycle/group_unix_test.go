//go:build unix

package lifecycle

import (
	"os/exec"
	"syscall"
	"testing"
)

func TestSignalGroupNilSafe(t *testing.T) {
	if err := signalGroup(nil, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
}

func TestSignalGroupNilProcessSafe(t *testing.T) {
	if err := signalGroup(&exec.Cmd{}, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
}
