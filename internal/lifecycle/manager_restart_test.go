package lifecycle

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/nilox94/tscatalog/internal/catalog"
)

func TestRestartUnknownService(t *testing.T) {
	m, _, _, _, _, _ := fxNewManager()
	cat := &catalog.File{Endpoint: catalog.DefaultEndpoint}
	err := m.Restart(context.Background(), cat, "missing", io.Discard)
	want := `unknown service "missing"`
	if err == nil || err.Error() != want {
		t.Fatalf("got %v want %q", err, want)
	}
}

func TestRestartNoLaunch(t *testing.T) {
	m, _, _, _, _, _ := fxNewManager()
	cat := &catalog.File{
		Endpoint: catalog.DefaultEndpoint,
		Services: []catalog.Service{{Name: "nolaunch", Local: "http://127.0.0.1:1"}},
	}
	err := m.Restart(context.Background(), cat, "nolaunch", io.Discard)
	want := "nolaunch: no launch in catalog"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v want %q", err, want)
	}
}

func TestRestartRefusesForeignPortWithoutStopOrSpawn(t *testing.T) {
	m, procs, net, _, _, _ := fxNewManager()
	net.listening = true
	s := catalog.Service{
		Name:   "foreign",
		Local:  "http://127.0.0.1:8080",
		Launch: catalog.Launch{{Start: []string{"install"}}},
	}
	cat := &catalog.File{Endpoint: catalog.DefaultEndpoint, Services: []catalog.Service{s}}
	err := m.Restart(context.Background(), cat, "foreign", io.Discard)
	want := "foreign: something else holds http://127.0.0.1:8080"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v want %q", err, want)
	}
	if len(procs.snapshotCalls()) != 0 {
		t.Fatal("must not touch procs")
	}
}

func TestRestartWhenPortClosedOnlyStarts(t *testing.T) {
	m, procs, net, _, _, _ := fxNewManager()
	net.listening = false
	net.readyAfterPoll = 1
	s := catalog.Service{
		Name:   "down",
		Local:  "http://127.0.0.1:8080",
		Launch: catalog.Launch{fxProcessLaunch("sleep")},
	}
	cat := &catalog.File{Endpoint: catalog.DefaultEndpoint, Services: []catalog.Service{s}}
	if err := m.Restart(context.Background(), cat, "down", io.Discard); err != nil {
		t.Fatal(err)
	}
	calls := procs.snapshotCalls()
	if len(calls) != 1 || calls[0].Op != "spawn" {
		t.Fatalf("procs %v", calls)
	}
}

func TestRestartStartsRequiresInTopologicalOrderNeverStopsThem(t *testing.T) {
	m, procs, net, _, _, _ := fxNewManager()
	net.listening = false
	net.readyFn = func(s catalog.Service) bool {
		return procs.Alive(s.Name, 0)
	}
	db := catalog.Service{Name: "db", Local: "http://127.0.0.1:8080", Launch: catalog.Launch{fxProcessLaunch("db")}}
	app := catalog.Service{Name: "app", Local: "http://127.0.0.1:8081", Requires: []string{"db"}, Launch: catalog.Launch{fxProcessLaunch("app")}}
	cat := &catalog.File{Endpoint: catalog.DefaultEndpoint, Services: []catalog.Service{app, db}}
	if err := cat.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := m.Restart(context.Background(), cat, "app", io.Discard); err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, c := range procs.snapshotCalls() {
		if c.Op == "spawn" {
			order = append(order, c.Args)
		}
	}
	if strings.Join(order, ",") != "db:0,app:0" {
		t.Fatalf("spawn order %v", order)
	}
}

func TestRestartOwnedPortOpenStopsWaitsThenStarts(t *testing.T) {
	m, procs, net, _, _, clock := fxNewManager()
	net.listening = true
	net.closedAfterPoll = 2
	net.readyAfterPoll = 1
	procs.setAlive("own", 0, true)
	s := catalog.Service{
		Name:   "own",
		Local:  "http://127.0.0.1:8080",
		Launch: catalog.Launch{fxProcessLaunch("sleep")},
	}
	cat := &catalog.File{Endpoint: catalog.DefaultEndpoint, Services: []catalog.Service{s}}
	m.StopWait = 5 * time.Second
	clock.now = time.Unix(0, 0)
	if err := m.Restart(context.Background(), cat, "own", io.Discard); err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, c := range procs.snapshotCalls() {
		ops = append(ops, c.Op+":"+c.Args)
	}
	if len(ops) < 2 || ops[0] != "terminate:own:0:0" {
		t.Fatalf("ops %v", ops)
	}
}

func TestRestartWaitCloseTimesOutExactMessage(t *testing.T) {
	m, procs, net, _, _, clock := fxNewManager()
	net.listening = true
	procs.setAlive("own", 0, true)
	s := catalog.Service{
		Name:   "own",
		Local:  "http://127.0.0.1:8080",
		Launch: catalog.Launch{fxProcessLaunch("sleep")},
	}
	cat := &catalog.File{Endpoint: catalog.DefaultEndpoint, Services: []catalog.Service{s}}
	m.StopWait = time.Second
	clock.now = time.Unix(0, 0)
	err := m.Restart(context.Background(), cat, "own", io.Discard)
	want := "own: still listening on http://127.0.0.1:8080 after stop"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v want %q", err, want)
	}
}
