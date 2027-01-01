package lifecycle

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nilox94/tscatalog/internal/catalog"
)

type fxCall struct {
	Op   string
	Args string
}

type fxFakeProcs struct {
	mu           sync.Mutex
	alive        map[string]bool
	spawnErr     error
	terminateErr error
	exitReason   string
	calls        []fxCall
}

func fxProcsKey(name string, index int) string {
	return fmt.Sprintf("%s:%d", name, index)
}

func (p *fxFakeProcs) Alive(name string, index int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.alive == nil {
		return false
	}
	return p.alive[fxProcsKey(name, index)]
}

func (p *fxFakeProcs) setAlive(name string, index int, v bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.alive == nil {
		p.alive = map[string]bool{}
	}
	p.alive[fxProcsKey(name, index)] = v
}

func (p *fxFakeProcs) Spawn(name string, index int, spec catalog.LaunchSpec) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, fxCall{Op: "spawn", Args: fmt.Sprintf("%s:%d", name, index)})
	if p.spawnErr != nil {
		return p.spawnErr
	}
	if p.alive == nil {
		p.alive = map[string]bool{}
	}
	p.alive[fxProcsKey(name, index)] = true
	return nil
}

func (p *fxFakeProcs) Terminate(name string, index int, id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, fxCall{Op: "terminate", Args: fmt.Sprintf("%s:%d:%s", name, index, id)})
	if p.terminateErr != nil {
		return p.terminateErr
	}
	delete(p.alive, fxProcsKey(name, index))
	return nil
}

func (p *fxFakeProcs) ExitReason(s catalog.Service) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.exitReason
}

func (p *fxFakeProcs) snapshotCalls() []fxCall {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]fxCall, len(p.calls))
	copy(out, p.calls)
	return out
}

type fxFakeNet struct {
	ready           bool
	listening       bool
	listeningErr    error
	readyAfterPoll  int
	readyPolls      int
	closedAfterPoll int
	closedPolls     int
	readyFn         func(catalog.Service) bool
}

func (n *fxFakeNet) Ready(ctx context.Context, s catalog.Service) bool {
	if n.readyFn != nil {
		return n.readyFn(s)
	}
	if n.readyAfterPoll > 0 {
		if n.readyPolls >= n.readyAfterPoll {
			return true
		}
		n.readyPolls++
		return false
	}
	return n.ready
}

func (n *fxFakeNet) Listening(ctx context.Context, s catalog.Service) (bool, error) {
	if n.listeningErr != nil {
		return false, n.listeningErr
	}
	if n.closedAfterPoll > 0 {
		if n.closedPolls >= n.closedAfterPoll {
			return false, nil
		}
		n.closedPolls++
		return true, nil
	}
	return n.listening, nil
}

type fxFakeHelper struct {
	startOut []byte
	startErr error
	stopOut  []byte
	stopErr  error
	calls    []fxCall
}

func (h *fxFakeHelper) Start(spec catalog.LaunchSpec) ([]byte, error) {
	h.calls = append(h.calls, fxCall{Op: "start", Args: strings.Join(spec.Start, " ")})
	return h.startOut, h.startErr
}

func (h *fxFakeHelper) Stop(spec catalog.LaunchSpec) ([]byte, error) {
	h.calls = append(h.calls, fxCall{Op: "stop", Args: strings.Join(spec.Stop, " ")})
	return h.stopOut, h.stopErr
}

type fxFakeCompose struct {
	upErr   error
	downErr error
	calls   []fxCall
}

func (c *fxFakeCompose) Prepare(ctx context.Context, svcs []catalog.Service) (context.Context, error) {
	return ctx, nil
}

func (c *fxFakeCompose) Up(ctx context.Context, spec catalog.LaunchSpec) error {
	c.calls = append(c.calls, fxCall{Op: "up", Args: strings.Join(spec.Start, " ")})
	return c.upErr
}

func (c *fxFakeCompose) Down(ctx context.Context, spec catalog.LaunchSpec) error {
	c.calls = append(c.calls, fxCall{Op: "down", Args: strings.Join(spec.Start, " ")})
	return c.downErr
}

type fxFakeClock struct {
	now    time.Time
	sleeps []time.Duration
}

func (c *fxFakeClock) Now() time.Time { return c.now }

func (c *fxFakeClock) Sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
		c.now = c.now.Add(d)
		c.sleeps = append(c.sleeps, d)
		return nil
	}
}

func fxNewManager() (*Manager, *fxFakeProcs, *fxFakeNet, *fxFakeHelper, *fxFakeCompose, *fxFakeClock) {
	procs := &fxFakeProcs{}
	net := &fxFakeNet{}
	helper := &fxFakeHelper{}
	compose := &fxFakeCompose{}
	clock := &fxFakeClock{now: time.Unix(0, 0)}
	m := &Manager{
		Procs:   procs,
		Net:     net,
		Helper:  helper,
		Compose: compose,
		Clock:   clock,
	}
	return m, procs, net, helper, compose, clock
}

func fxProcessLaunch(start ...string) catalog.LaunchSpec {
	return catalog.LaunchSpec{Start: start, Detach: true}
}

func fxExternalLaunch(start, stop []string) catalog.LaunchSpec {
	return catalog.LaunchSpec{Start: start, Stop: stop}
}
