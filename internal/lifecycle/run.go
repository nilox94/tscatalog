package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/style"
)

const defaultWait = 45 * time.Second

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

// Start runs each launch spec, then waits until the catalog local bind is ready.
func Start(ctx context.Context, s catalog.Service, w io.Writer) error {
	if !s.Launch.Defined() {
		return fmt.Errorf("%s: no launch in catalog (start it yourself, then tscatalog health)", s.Name)
	}
	ready := LocalReady(ctx, s)
	if ready && processLaunchesAlive(s) {
		fmt.Fprintf(w, "%s %s on %s\n", s.Name, style.Faint("already listening"), s.Local)
		return nil
	}
	if ready && !CatalogOwns(s) {
		return fmt.Errorf(
			"%s: %s is already listening, but not by a process tscatalog started; stop it manually, then retry",
			s.Name, s.Local,
		)
	}
	for i, spec := range s.Launch {
		for _, warning := range spec.Warnings() {
			fmt.Fprintf(w, "%s: %s\n", s.Name, warning)
		}
		kind, err := spec.ResolveKind()
		if err != nil {
			return fmt.Errorf("%s launch[%d]: %w", s.Name, i, err)
		}
		switch kind {
		case catalog.KindProcess:
			if detachedAlive(s.Name, i) {
				fmt.Fprintf(w, "%s launch[%d] already running\n", s.Name, i)
				continue
			}
			if err := startDetached(s.Name, i, spec); err != nil {
				return fmt.Errorf("%s launch[%d]: %w", s.Name, i, err)
			}
			fmt.Fprintf(w, "%s launch[%d] started (detached) %s\n", s.Name, i, strings.Join(spec.Start, " "))
		case catalog.KindExternal:
			if ready {
				continue
			}
			cmd := command(spec)
			out, err := cmd.CombinedOutput()
			if len(out) > 0 {
				fmt.Fprint(w, string(out))
			}
			if err != nil {
				return fmt.Errorf("%s launch[%d]: %w", s.Name, i, err)
			}
			fmt.Fprintf(w, "%s launch[%d] %s\n", s.Name, i, strings.Join(spec.Start, " "))
		case catalog.KindCompose:
			if ready {
				continue
			}
			if err := startCompose(ctx, spec); err != nil {
				return fmt.Errorf("%s launch[%d]: %w", s.Name, i, err)
			}
			fmt.Fprintf(w, "%s launch[%d] started (compose)\n", s.Name, i)
		}
	}
	deadline := time.Now().Add(defaultWait)
	for {
		if LocalReady(ctx, s) {
			fmt.Fprintf(w, "%s %s %s\n", s.Name, style.Good("ready on"), s.Local)
			return nil
		}
		if reason := exitedLaunch(s); reason != "" {
			return fmt.Errorf("%s: %s", s.Name, reason)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s: still not listening on %s after %s", s.Name, s.Local, defaultWait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// processLaunchesAlive reports whether every detached process launch has a live
// pidfile. A service with no process launches is trivially alive.
func processLaunchesAlive(s catalog.Service) bool {
	for i, spec := range s.Launch {
		kind, err := spec.ResolveKind()
		if err != nil {
			return false
		}
		if kind == catalog.KindProcess && !detachedAlive(s.Name, i) {
			return false
		}
	}
	return true
}

// Stop runs each spec's stop argv, or SIGTERM to a detached pidfile.
func Stop(ctx context.Context, s catalog.Service, w io.Writer) error {
	_ = ctx
	if !s.Launch.Defined() {
		return fmt.Errorf("%s: no launch in catalog", s.Name)
	}
	var first error
	for i, spec := range s.Launch {
		kind, err := spec.ResolveKind()
		if err != nil {
			if first == nil {
				first = fmt.Errorf("%s launch[%d]: %w", s.Name, i, err)
			}
			continue
		}
		switch kind {
		case catalog.KindProcess:
			if len(spec.Stop) > 0 {
				if err := runStopArgv(spec, w); err != nil && first == nil {
					first = fmt.Errorf("%s stop[%d]: %w", s.Name, i, err)
				}
				fmt.Fprintf(w, "%s stop[%d] %s\n", s.Name, i, strings.Join(spec.Stop, " "))
				continue
			}
			if err := stopPID(s.Name, i, spec.ID(i)); err != nil {
				if isStalePidfile(err) {
					fmt.Fprintf(w, "%s stop[%d] cleared stale pidfile\n", s.Name, i)
					continue
				}
				if isNoPidfile(err) {
					open, perr := portOpen(ctx, s)
					if perr == nil && !open {
						fmt.Fprintf(w, "%s stop[%d] already stopped\n", s.Name, i)
						continue
					}
				}
				if first == nil {
					first = err
				}
			} else {
				fmt.Fprintf(w, "%s stop[%d] killed detached pid\n", s.Name, i)
			}
		case catalog.KindExternal:
			if len(spec.Stop) == 0 {
				if first == nil {
					first = fmt.Errorf("%s launch[%d]: no stop argv (and not detached)", s.Name, i)
				}
				continue
			}
			if err := runStopArgv(spec, w); err != nil && first == nil {
				first = fmt.Errorf("%s stop[%d]: %w", s.Name, i, err)
			}
			fmt.Fprintf(w, "%s stop[%d] %s\n", s.Name, i, strings.Join(spec.Stop, " "))
		case catalog.KindCompose:
			if err := stopCompose(ctx, spec); err != nil && first == nil {
				first = fmt.Errorf("%s stop[%d]: %w", s.Name, i, err)
			} else if err == nil {
				fmt.Fprintf(w, "%s stop[%d] compose down\n", s.Name, i)
			}
		}
	}
	return first
}

func runStopArgv(spec catalog.LaunchSpec, w io.Writer) error {
	cmd := commandStop(spec)
	out, err := cmd.CombinedOutput()
	if len(out) > 0 {
		fmt.Fprint(w, string(out))
	}
	return err
}
