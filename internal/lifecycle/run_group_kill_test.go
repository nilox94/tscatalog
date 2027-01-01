//go:build unix

package lifecycle

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nilox94/tscatalog/internal/catalog"
)

func TestStopKillsDescendantsInProcessGroup(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	tree := filepath.Join(dir, "tree.sh")
	body := `#!/bin/sh
sleep 300 &
child=$!
trap "kill $child 2>/dev/null; exit" TERM
wait $child
`
	if err := os.WriteFile(tree, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	name := "tree"
	spec := catalog.LaunchSpec{Start: []string{tree}, Detach: true}
	if err := startDetached(name, 0, spec); err != nil {
		t.Fatal(err)
	}
	rec, err := readPidfile(name, 0)
	if err != nil {
		t.Fatal(err)
	}
	var childPID int
	fxPollUntil(t, 3*time.Second, func() bool {
		childPID, err = fxChildPID(rec.PID)
		return err == nil && childPID > 0
	})
	if err := stopPID(name, 0, spec.ID(0)); err != nil {
		t.Fatal(err)
	}
	fxPollUntil(t, 5*time.Second, func() bool {
		return syscall.Kill(rec.PID, 0) != nil && syscall.Kill(childPID, 0) != nil
	})
}

func fxChildPID(ppid int) (int, error) {
	out, err := exec.Command("pgrep", "-P", fmt.Sprintf("%d", ppid)).Output()
	if err != nil {
		return 0, err
	}
	var pid int
	if _, err := fmt.Sscanf(strings.TrimSpace(string(out)), "%d", &pid); err != nil {
		return 0, err
	}
	return pid, nil
}
