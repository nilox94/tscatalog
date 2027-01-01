package lifecycle

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/nilox94/tscatalog/internal/catalog"
)

func TestStopAttemptsEveryLaunchReturnsFirstError(t *testing.T) {
	m, procs, _, _, compose, _ := fxNewManager()
	procs.terminateErr = errors.New("kill failed")
	compose.downErr = errors.New("down failed")
	s := catalog.Service{
		Name:  "all",
		Local: "http://127.0.0.1:1",
		Launch: catalog.Launch{
			fxProcessLaunch("sleep"),
			{Start: []string{"docker", "compose", "up", "-d"}},
		},
	}
	err := m.Stop(context.Background(), s, io.Discard)
	if err == nil || err.Error() != "kill failed" {
		t.Fatalf("first err got %v", err)
	}
	calls := procs.snapshotCalls()
	if len(calls) != 1 || calls[0].Op != "terminate" {
		t.Fatalf("procs %v", calls)
	}
	if len(compose.calls) != 1 || compose.calls[0].Op != "down" {
		t.Fatalf("compose %v", compose.calls)
	}
}

func TestStopProcessWithStopArgvUsesHelperNotTerminate(t *testing.T) {
	m, procs, _, helper, _, _ := fxNewManager()
	spec := fxProcessLaunch("sleep")
	spec.Stop = []string{"my-stop"}
	s := catalog.Service{Name: "argv", Local: "http://127.0.0.1:1", Launch: catalog.Launch{spec}}
	var buf strings.Builder
	if err := m.Stop(context.Background(), s, &buf); err != nil {
		t.Fatal(err)
	}
	if len(procs.snapshotCalls()) != 0 {
		t.Fatal("terminate must not run")
	}
	if len(helper.calls) != 1 || helper.calls[0].Op != "stop" {
		t.Fatalf("helper %v", helper.calls)
	}
}

func TestStopStalePidfileClearsWithoutError(t *testing.T) {
	m, procs, _, _, _, _ := fxNewManager()
	procs.terminateErr = stalePidfileError{name: "stale", pid: 42}
	s := catalog.Service{Name: "stale", Local: "http://127.0.0.1:1", Launch: catalog.Launch{fxProcessLaunch("sleep")}}
	var buf strings.Builder
	if err := m.Stop(context.Background(), s, &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "cleared stale pidfile") {
		t.Fatalf("out %q", buf.String())
	}
}

func TestStopNoPidfilePortClosedAlreadyStopped(t *testing.T) {
	m, procs, net, _, _, _ := fxNewManager()
	procs.terminateErr = noPidfileError{name: "gone"}
	net.listening = false
	s := catalog.Service{Name: "gone", Local: "http://127.0.0.1:1", Launch: catalog.Launch{fxProcessLaunch("sleep")}}
	var buf strings.Builder
	if err := m.Stop(context.Background(), s, &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "already stopped") {
		t.Fatalf("out %q", buf.String())
	}
}

func TestStopNoPidfilePortOpenReturnsError(t *testing.T) {
	m, procs, net, _, _, _ := fxNewManager()
	procs.terminateErr = noPidfileError{name: "busy"}
	net.listening = true
	s := catalog.Service{Name: "busy", Local: "http://127.0.0.1:1", Launch: catalog.Launch{fxProcessLaunch("sleep")}}
	err := m.Stop(context.Background(), s, io.Discard)
	var np noPidfileError
	if !errors.As(err, &np) || np.name != "busy" {
		t.Fatalf("got %v", err)
	}
}

func TestStopExternalWithoutStopArgvExactError(t *testing.T) {
	m, _, _, _, _, _ := fxNewManager()
	s := catalog.Service{
		Name:   "ext",
		Local:  "http://127.0.0.1:1",
		Launch: catalog.Launch{{Start: []string{"install"}}},
	}
	err := m.Stop(context.Background(), s, io.Discard)
	want := "ext launch[0]: no stop argv (and not detached)"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v want %q", err, want)
	}
}

func TestStopComposeDown(t *testing.T) {
	m, _, _, _, compose, _ := fxNewManager()
	s := catalog.Service{
		Name:   "stack",
		Local:  "http://127.0.0.1:1",
		Launch: catalog.Launch{{Start: []string{"docker", "compose", "up", "-d"}}},
	}
	var buf strings.Builder
	if err := m.Stop(context.Background(), s, &buf); err != nil {
		t.Fatal(err)
	}
	if len(compose.calls) != 1 || compose.calls[0].Op != "down" {
		t.Fatalf("compose %v", compose.calls)
	}
	if !strings.Contains(buf.String(), "compose down") {
		t.Fatalf("out %q", buf.String())
	}
}
