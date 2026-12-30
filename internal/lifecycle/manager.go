package lifecycle

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/style"
)

// Procs is the table of detached process launches. A launch is addressed by
// service name and its index in the catalog's launch list.
type Procs interface {
	// Alive reports whether the launch's pidfile still names the process
	// tscatalog started. A reused PID is not alive.
	Alive(name string, index int) bool
	// Spawn detaches the launch and returns once it has a pidfile, or fails
	// if it already exited.
	Spawn(name string, index int, spec catalog.LaunchSpec) error
	// Terminate stops the launch's process group. It returns a
	// stalePidfileError when the pidfile no longer names our process (nothing
	// is signaled) and a noPidfileError when there is no pidfile.
	Terminate(name string, index int, id string) error
	// ExitReason is why a process launch of s already exited, or "" while
	// every launch is alive or has left no exit record.
	ExitReason(s catalog.Service) string
}

// Net answers whether a service's local bind is up.
type Net interface {
	// Ready reports that the local bind accepts the catalog's local check.
	Ready(ctx context.Context, s catalog.Service) bool
	// Listening reports that something accepts TCP on the local bind.
	Listening(ctx context.Context, s catalog.Service) (bool, error)
}

// Helper runs the start and stop argv of external launches and stop argv of
// process launches. Output is the combined stdout and stderr.
type Helper interface {
	Start(spec catalog.LaunchSpec) ([]byte, error)
	Stop(spec catalog.LaunchSpec) ([]byte, error)
}

// Compose starts and stops Compose launches.
type Compose interface {
	// Prepare returns a context that carries a client opened once for an
	// operation over svcs. It is a no-op when none of them is Compose.
	Prepare(ctx context.Context, svcs []catalog.Service) (context.Context, error)
	Up(ctx context.Context, spec catalog.LaunchSpec) error
	Down(ctx context.Context, spec catalog.LaunchSpec) error
}

// Clock is the time Manager waits on.
type Clock interface {
	Now() time.Time
	// Sleep waits d, or returns the context error when ctx ends first.
	Sleep(ctx context.Context, d time.Duration) error
}

const (
	readyPoll   = 250 * time.Millisecond
	closedPoll  = 200 * time.Millisecond
	closedWait  = 10 * time.Second
	defaultWait = 45 * time.Second
)

// Manager starts, stops, and restarts the local side of services.
// Every side effect goes through a port, so the decisions are testable.
type Manager struct {
	Procs   Procs
	Net     Net
	Helper  Helper
	Compose Compose
	Clock   Clock
	// StartWait is how long Start waits for the local bind. Zero is 45s.
	StartWait time.Duration
	// StopWait is how long Restart waits for the port to close. Zero is 10s.
	StopWait time.Duration
}

// NewManager is a Manager over this machine: pidfiles and detached reapers,
// real sockets, real commands, Docker Compose, and the wall clock.
func NewManager() *Manager {
	return &Manager{
		Procs:   hostProcs{},
		Net:     hostNet{},
		Helper:  hostHelper{},
		Compose: hostCompose{},
		Clock:   wallClock{},
	}
}

// Prepare attaches the Compose client an operation over svcs needs.
func (m *Manager) Prepare(ctx context.Context, svcs []catalog.Service) (context.Context, error) {
	return m.Compose.Prepare(ctx, svcs)
}

func (m *Manager) startWait() time.Duration {
	if m.StartWait > 0 {
		return m.StartWait
	}
	return defaultWait
}

func (m *Manager) stopWait() time.Duration {
	if m.StopWait > 0 {
		return m.StopWait
	}
	return closedWait
}

// CatalogOwns reports whether this catalog can stop the service.
// A process counts while its pidfile is still the process we started.
// An external helper counts when it has a stop argv.
// A compose project always counts. Anything else listening on the port is not ours.
func (m *Manager) CatalogOwns(s catalog.Service) bool {
	if !s.Launch.Defined() {
		return false
	}
	for i, spec := range s.Launch {
		kind, err := spec.ResolveKind()
		if err != nil {
			continue
		}
		switch kind {
		case catalog.KindProcess:
			if m.Procs.Alive(s.Name, i) {
				return true
			}
		case catalog.KindExternal:
			if len(spec.Stop) > 0 {
				return true
			}
		case catalog.KindCompose:
			return true
		}
	}
	return false
}

// processesAlive reports whether every detached process launch is alive.
// A service with no process launches is trivially alive.
func (m *Manager) processesAlive(s catalog.Service) bool {
	for i, spec := range s.Launch {
		kind, err := spec.ResolveKind()
		if err != nil {
			return false
		}
		if kind == catalog.KindProcess && !m.Procs.Alive(s.Name, i) {
			return false
		}
	}
	return true
}

// Start runs each launch spec, then waits until the catalog local bind is ready.
func (m *Manager) Start(ctx context.Context, s catalog.Service, w io.Writer) error {
	if !s.Launch.Defined() {
		return fmt.Errorf("%s: no launch in catalog (start it yourself, then tscatalog health)", s.Name)
	}
	ready := m.Net.Ready(ctx, s)
	if ready && m.processesAlive(s) {
		fmt.Fprintf(w, "%s %s on %s\n", s.Name, style.Faint("already listening"), s.Local)
		return nil
	}
	if ready && !m.CatalogOwns(s) {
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
			if m.Procs.Alive(s.Name, i) {
				fmt.Fprintf(w, "%s launch[%d] already running\n", s.Name, i)
				continue
			}
			if err := m.Procs.Spawn(s.Name, i, spec); err != nil {
				return fmt.Errorf("%s launch[%d]: %w", s.Name, i, err)
			}
			fmt.Fprintf(w, "%s launch[%d] started (detached) %s\n", s.Name, i, strings.Join(spec.Start, " "))
		case catalog.KindExternal:
			if ready {
				continue
			}
			out, err := m.Helper.Start(spec)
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
			if err := m.Compose.Up(ctx, spec); err != nil {
				return fmt.Errorf("%s launch[%d]: %w", s.Name, i, err)
			}
			fmt.Fprintf(w, "%s launch[%d] started (compose)\n", s.Name, i)
		}
	}
	wait := m.startWait()
	deadline := m.Clock.Now().Add(wait)
	for {
		if m.Net.Ready(ctx, s) {
			fmt.Fprintf(w, "%s %s %s\n", s.Name, style.Good("ready on"), s.Local)
			return nil
		}
		if reason := m.Procs.ExitReason(s); reason != "" {
			return fmt.Errorf("%s: %s", s.Name, reason)
		}
		if m.Clock.Now().After(deadline) {
			return fmt.Errorf("%s: still not listening on %s after %s", s.Name, s.Local, wait)
		}
		if err := m.Clock.Sleep(ctx, readyPoll); err != nil {
			return err
		}
	}
}

// Stop runs each spec's stop argv, or SIGTERM to a detached pidfile.
// Every launch is tried; the first failure is returned.
func (m *Manager) Stop(ctx context.Context, s catalog.Service, w io.Writer) error {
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
				m.runStopArgv(s, i, spec, w, &first)
				continue
			}
			if err := m.Procs.Terminate(s.Name, i, spec.ID(i)); err != nil {
				if isStalePidfile(err) {
					fmt.Fprintf(w, "%s stop[%d] cleared stale pidfile\n", s.Name, i)
					continue
				}
				if isNoPidfile(err) {
					open, perr := m.Net.Listening(ctx, s)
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
			m.runStopArgv(s, i, spec, w, &first)
		case catalog.KindCompose:
			if err := m.Compose.Down(ctx, spec); err != nil {
				if first == nil {
					first = fmt.Errorf("%s stop[%d]: %w", s.Name, i, err)
				}
			} else {
				fmt.Fprintf(w, "%s stop[%d] compose down\n", s.Name, i)
			}
		}
	}
	return first
}

func (m *Manager) runStopArgv(s catalog.Service, i int, spec catalog.LaunchSpec, w io.Writer, first *error) {
	out, err := m.Helper.Stop(spec)
	if len(out) > 0 {
		fmt.Fprint(w, string(out))
	}
	if err != nil && *first == nil {
		*first = fmt.Errorf("%s stop[%d]: %w", s.Name, i, err)
	}
	fmt.Fprintf(w, "%s stop[%d] %s\n", s.Name, i, strings.Join(spec.Stop, " "))
}

// Restart starts name when nothing is listening. When the port is open, it
// stops that service first, and only if this catalog owns the process.
// requires are started locally and are not published. Stop never follows requires.
func (m *Manager) Restart(ctx context.Context, cat *catalog.File, name string, w io.Writer) error {
	s, ok := cat.Lookup(name)
	if !ok {
		return fmt.Errorf("unknown service %q", name)
	}
	if !s.Launch.Defined() {
		return fmt.Errorf("%s: no launch in catalog", s.Name)
	}
	open, err := m.Net.Listening(ctx, s)
	if err != nil {
		return err
	}
	if open {
		if !m.CatalogOwns(s) {
			return fmt.Errorf("%s: something else holds %s", s.Name, s.Local)
		}
		ctx, err = m.Compose.Prepare(ctx, []catalog.Service{s})
		if err != nil {
			return err
		}
		if err := m.Stop(ctx, s, w); err != nil {
			return err
		}
		if err := m.waitClosed(ctx, s); err != nil {
			return err
		}
	}
	svcs, err := cat.ExpandForRuntime([]string{s.Name})
	if err != nil {
		return err
	}
	ctx, err = m.Compose.Prepare(ctx, svcs)
	if err != nil {
		return err
	}
	for _, dep := range svcs {
		if err := m.Start(ctx, dep, w); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) waitClosed(ctx context.Context, s catalog.Service) error {
	deadline := m.Clock.Now().Add(m.stopWait())
	for {
		open, err := m.Net.Listening(ctx, s)
		if err != nil {
			return err
		}
		if !open {
			return nil
		}
		if m.Clock.Now().After(deadline) {
			return fmt.Errorf("%s: still listening on %s after stop", s.Name, s.Local)
		}
		if err := m.Clock.Sleep(ctx, closedPoll); err != nil {
			return err
		}
	}
}

// hostProcs is the pidfile and reaper process table of this machine.
type hostProcs struct{}

func (hostProcs) Alive(name string, index int) bool { return detachedAlive(name, index) }

func (hostProcs) Spawn(name string, index int, spec catalog.LaunchSpec) error {
	return startDetached(name, index, spec)
}

func (hostProcs) Terminate(name string, index int, id string) error {
	return stopPID(name, index, id)
}

func (hostProcs) ExitReason(s catalog.Service) string { return exitedLaunch(s) }

// hostNet dials the service's local bind.
type hostNet struct{}

func (hostNet) Ready(ctx context.Context, s catalog.Service) bool { return LocalReady(ctx, s) }

func (hostNet) Listening(ctx context.Context, s catalog.Service) (bool, error) {
	host, port, err := splitLocal(s.Local)
	if err != nil {
		return false, fmt.Errorf("%s: %w", s.Name, err)
	}
	err = dialTCP(ctx, net.JoinHostPort(host, port))
	if err == nil {
		return true, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	return false, nil
}

// hostHelper runs launch argv as child processes of this one.
type hostHelper struct{}

func (hostHelper) Start(spec catalog.LaunchSpec) ([]byte, error) {
	return command(spec).CombinedOutput()
}

func (hostHelper) Stop(spec catalog.LaunchSpec) ([]byte, error) {
	return commandStop(spec).CombinedOutput()
}

// hostCompose drives Docker Compose through one client per operation.
type hostCompose struct{}

func (hostCompose) Prepare(ctx context.Context, svcs []catalog.Service) (context.Context, error) {
	if composeFrom(ctx) != nil {
		return ctx, nil
	}
	comp, err := DialCompose(ctx, svcs)
	if err != nil {
		return ctx, err
	}
	return WithCompose(ctx, comp), nil
}

func (hostCompose) Up(ctx context.Context, spec catalog.LaunchSpec) error {
	return startCompose(ctx, spec)
}

func (hostCompose) Down(ctx context.Context, spec catalog.LaunchSpec) error {
	return stopCompose(ctx, spec)
}

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

func (wallClock) Sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
