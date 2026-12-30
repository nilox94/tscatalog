package lifecycle

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/nilox94/tscatalog/internal/catalog"
)

type noPidfileError struct {
	name string
}

func (e noPidfileError) Error() string {
	return fmt.Sprintf("%s: no pidfile (not started by tscatalog?)", e.name)
}

func isNoPidfile(err error) bool {
	var e noPidfileError
	return errors.As(err, &e)
}

// stalePidfileError means the pidfile no longer names a live process we started.
// The pid may be gone or reused by an unrelated process; the file is removed.
type stalePidfileError struct {
	name string
	pid  int
}

func (e stalePidfileError) Error() string {
	return fmt.Sprintf("%s: stale pidfile (pid %d is not running or was reused)", e.name, e.pid)
}

func isStalePidfile(err error) bool {
	var e stalePidfileError
	return errors.As(err, &e)
}

func expandHome(p string) string {
	if p == "" {
		return p
	}
	if p == "~" {
		home, err := os.UserHomeDir()
		if err != nil {
			return p
		}
		return home
	}
	if strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return p
		}
		return filepath.Join(home, p[2:])
	}
	return p
}

func command(spec catalog.LaunchSpec) *exec.Cmd {
	cmd := exec.Command(spec.Start[0], spec.Start[1:]...)
	if spec.Cwd != "" {
		cmd.Dir = expandHome(spec.Cwd)
	}
	cmd.Env = childEnviron()
	return cmd
}

func commandStop(spec catalog.LaunchSpec) *exec.Cmd {
	cmd := exec.Command(spec.Stop[0], spec.Stop[1:]...)
	if spec.Cwd != "" {
		cmd.Dir = expandHome(spec.Cwd)
	}
	cmd.Env = childEnviron()
	return cmd
}

// childEnviron is the process environment without Tailscale credentials.
// Those keys are for this program. Launched services do not inherit them.
func childEnviron() []string {
	env := os.Environ()
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "TS_") {
			continue
		}
		out = append(out, kv)
	}
	return out
}
