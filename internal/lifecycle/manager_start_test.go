package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/nilox94/tscatalog/internal/catalog"
)

func TestStartRefusesNoLaunch(t *testing.T) {
	m, _, _, _, _, _ := fxNewManager()
	s := catalog.Service{Name: "nolaunch", Local: "http://127.0.0.1:9"}
	err := m.Start(context.Background(), s, io.Discard)
	want := `nolaunch: no launch in catalog (start it yourself, then tscatalog health)`
	if err == nil || err.Error() != want {
		t.Fatalf("got %v want %q", err, want)
	}
}

func TestStartNoOpsWhenReadyAndEveryProcessAlive(t *testing.T) {
	m, procs, net, _, _, _ := fxNewManager()
	net.ready = true
	s := catalog.Service{
		Name:   "up",
		Local:  "http://127.0.0.1:8080",
		Launch: catalog.Launch{fxProcessLaunch("sleep", "1")},
	}
	procs.setAlive(s.Name, 0, true)
	var buf strings.Builder
	if err := m.Start(context.Background(), s, &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "already listening") {
		t.Fatalf("out %q", buf.String())
	}
	if len(procs.snapshotCalls()) != 0 {
		t.Fatalf("spawn calls %v", procs.snapshotCalls())
	}
}

func TestStartRefusesReadyBindNotOwned(t *testing.T) {
	m, procs, net, _, _, _ := fxNewManager()
	net.ready = true
	s := catalog.Service{
		Name:   "foreign",
		Local:  "http://127.0.0.1:8080",
		Launch: catalog.Launch{fxProcessLaunch("sleep", "1")},
	}
	err := m.Start(context.Background(), s, io.Discard)
	want := "foreign: http://127.0.0.1:8080 is already listening, but not by a process tscatalog started; stop it manually, then retry"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v want %q", err, want)
	}
	if len(procs.snapshotCalls()) != 0 {
		t.Fatal("must not spawn")
	}
}

func TestStartRespawnsOnlyMissingProcessWhenBindReady(t *testing.T) {
	m, procs, net, helper, compose, _ := fxNewManager()
	net.ready = true
	s := catalog.Service{
		Name:  "multi",
		Local: "http://127.0.0.1:8080",
		Launch: catalog.Launch{
			fxProcessLaunch("sleep", "1"),
			fxProcessLaunch("sleep", "2"),
			fxExternalLaunch([]string{"ext-up"}, []string{"ext-down"}),
			{Start: []string{"docker", "compose", "up", "-d"}},
		},
	}
	procs.setAlive(s.Name, 0, true)
	var buf strings.Builder
	if err := m.Start(context.Background(), s, &buf); err != nil {
		t.Fatal(err)
	}
	calls := procs.snapshotCalls()
	if len(calls) != 1 || calls[0].Op != "spawn" || calls[0].Args != "multi:1" {
		t.Fatalf("procs %v", calls)
	}
	if len(helper.calls) != 0 {
		t.Fatalf("external started: %v", helper.calls)
	}
	if len(compose.calls) != 0 {
		t.Fatalf("compose up: %v", compose.calls)
	}
	if !strings.Contains(buf.String(), "launch[0] already running") {
		t.Fatalf("out %q", buf.String())
	}
}

func TestStartSpawnsInCatalogOrderSkipsAlive(t *testing.T) {
	m, procs, _, _, _, _ := fxNewManager()
	s := catalog.Service{
		Name:  "order",
		Local: "http://127.0.0.1:1",
		Launch: catalog.Launch{
			fxProcessLaunch("a"),
			fxProcessLaunch("b"),
			fxProcessLaunch("c"),
		},
	}
	procs.setAlive(s.Name, 1, true)
	net := m.Net.(*fxFakeNet)
	net.readyAfterPoll = 1
	if err := m.Start(context.Background(), s, io.Discard); err != nil {
		t.Fatal(err)
	}
	want := []string{"order:0", "order:2"}
	got := make([]string, 0, 2)
	for _, c := range procs.snapshotCalls() {
		if c.Op == "spawn" {
			got = append(got, c.Args)
		}
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("spawns %v want %v", got, want)
	}
}

func TestStartExternalSurfacesHelperError(t *testing.T) {
	m, _, _, helper, _, clock := fxNewManager()
	helper.startErr = errors.New("boom")
	s := catalog.Service{
		Name:   "ext",
		Local:  "http://127.0.0.1:1",
		Launch: catalog.Launch{fxExternalLaunch([]string{"run"}, nil)},
	}
	clock.now = time.Unix(0, 0)
	m.StartWait = time.Second
	err := m.Start(context.Background(), s, io.Discard)
	want := "ext launch[0]: boom"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v want %q", err, want)
	}
}

func TestStartComposeUpFailure(t *testing.T) {
	m, _, _, _, compose, _ := fxNewManager()
	compose.upErr = errors.New("compose broke")
	s := catalog.Service{
		Name:   "stack",
		Local:  "http://127.0.0.1:1",
		Launch: catalog.Launch{{Start: []string{"docker", "compose", "up", "-d"}}},
	}
	err := m.Start(context.Background(), s, io.Discard)
	want := "stack launch[0]: compose broke"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v want %q", err, want)
	}
}

func TestStartWaitReadyAfterNPolls(t *testing.T) {
	m, _, net, _, _, clock := fxNewManager()
	net.readyAfterPoll = 3
	s := catalog.Service{
		Name:   "wait",
		Local:  "http://127.0.0.1:8080",
		Launch: catalog.Launch{fxProcessLaunch("sleep")},
	}
	m.StartWait = time.Second
	var buf strings.Builder
	if err := m.Start(context.Background(), s, &buf); err != nil {
		t.Fatal(err)
	}
	if net.readyPolls != 3 {
		t.Fatalf("polls %d", net.readyPolls)
	}
	if !strings.Contains(buf.String(), "ready on") {
		t.Fatalf("out %q", buf.String())
	}
	_ = clock
}

func TestStartWaitExitsEarlyOnProcessExitReason(t *testing.T) {
	m, procs, net, _, _, clock := fxNewManager()
	procs.exitReason = "exited: broker missing"
	net.ready = false
	s := catalog.Service{
		Name:   "die",
		Local:  "http://127.0.0.1:9",
		Launch: catalog.Launch{fxProcessLaunch("sh", "-c", "exit 1")},
	}
	m.StartWait = time.Hour
	clock.now = time.Unix(0, 0)
	err := m.Start(context.Background(), s, io.Discard)
	want := "die: exited: broker missing"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v want %q", err, want)
	}
}

func TestStartWaitTimesOutWithExactMessage(t *testing.T) {
	m, _, net, _, _, clock := fxNewManager()
	net.ready = false
	s := catalog.Service{
		Name:   "slow",
		Local:  "http://127.0.0.1:9",
		Launch: catalog.Launch{fxProcessLaunch("sleep", "9")},
	}
	wait := 2 * time.Second
	m.StartWait = wait
	clock.now = time.Unix(100, 0)
	err := m.Start(context.Background(), s, io.Discard)
	want := fmt.Sprintf("slow: still not listening on http://127.0.0.1:9 after %s", wait)
	if err == nil || err.Error() != want {
		t.Fatalf("got %v want %q", err, want)
	}
}

func TestStartWaitReturnsContextError(t *testing.T) {
	m, _, _, _, _, clock := fxNewManager()
	s := catalog.Service{
		Name:   "ctx",
		Local:  "http://127.0.0.1:9",
		Launch: catalog.Launch{fxProcessLaunch("sleep")},
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := m.Start(ctx, s, io.Discard)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	_ = clock
}
