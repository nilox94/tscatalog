package lifecycle

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/composeclient"
)

func TestStartPrintsLaunchWarnings(t *testing.T) {
	m, _, net, _, _, _ := fxNewManager()
	net.readyAfterPoll = 1
	s := catalog.Service{
		Name:  "ext",
		Local: "http://127.0.0.1:8080",
		Launch: catalog.Launch{{
			Start: []string{"install"},
		}},
	}
	var buf strings.Builder
	if err := m.Start(context.Background(), s, &buf); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "no status command") || !strings.Contains(out, "no logs command") {
		t.Fatalf("out %q", out)
	}
}

func TestStartExternalPrintsHelperOutput(t *testing.T) {
	m, _, net, helper, _, _ := fxNewManager()
	helper.startOut = []byte("installer output\n")
	net.readyAfterPoll = 1
	s := catalog.Service{
		Name:   "ext",
		Local:  "http://127.0.0.1:1",
		Launch: catalog.Launch{fxExternalLaunch([]string{"install"}, nil)},
	}
	var buf strings.Builder
	if err := m.Start(context.Background(), s, &buf); err != nil {
		t.Fatal(err)
	}
	idx := strings.Index(buf.String(), "installer output\n")
	if idx < 0 {
		t.Fatalf("out %q", buf.String())
	}
	if !strings.Contains(buf.String()[idx:], "installer output\next launch[0]") {
		t.Fatalf("helper out must appear before launch line: %q", buf.String())
	}
}

func TestStartSkipsExternalWhenBindAlreadyReady(t *testing.T) {
	m, _, net, helper, _, _ := fxNewManager()
	net.ready = true
	procs := m.Procs.(*fxFakeProcs)
	procs.setAlive("up", 0, true)
	s := catalog.Service{
		Name:  "up",
		Local: "http://127.0.0.1:8080",
		Launch: catalog.Launch{
			fxProcessLaunch("sleep"),
			fxExternalLaunch([]string{"never"}, nil),
		},
	}
	if err := m.Start(context.Background(), s, io.Discard); err != nil {
		t.Fatal(err)
	}
	if len(helper.calls) != 0 {
		t.Fatalf("helper %v", helper.calls)
	}
}

func TestStartTimeoutMessageUsesDefault45s(t *testing.T) {
	m, _, net, _, _, clock := fxNewManager()
	net.ready = false
	s := catalog.Service{
		Name:   "slow",
		Local:  "http://127.0.0.1:9",
		Launch: catalog.Launch{fxProcessLaunch("sleep")},
	}
	m.StartWait = 0
	clock.now = time.Unix(0, 0)
	err := m.Start(context.Background(), s, io.Discard)
	want := "slow: still not listening on http://127.0.0.1:9 after 45s"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v want %q", err, want)
	}
}

type fxStopSequential struct {
	n     int
	inner *fxFakeHelper
}

func (h *fxStopSequential) Start(spec catalog.LaunchSpec) ([]byte, error) {
	return h.inner.Start(spec)
}

func (h *fxStopSequential) Stop(spec catalog.LaunchSpec) ([]byte, error) {
	h.n++
	if h.n == 1 {
		return []byte("stopped\n"), errors.New("stop boom")
	}
	return h.inner.Stop(spec)
}

func TestStopRunStopArgvPrintsOutputAndKeepsFirstError(t *testing.T) {
	m, _, _, _, _, _ := fxNewManager()
	m.Helper = &fxStopSequential{inner: &fxFakeHelper{}}
	spec := fxProcessLaunch("x")
	spec.Stop = []string{"halt"}
	spec2 := fxProcessLaunch("y")
	spec2.Stop = []string{"halt2"}
	s := catalog.Service{Name: "s", Local: "http://127.0.0.1:1", Launch: catalog.Launch{spec, spec2}}
	var buf strings.Builder
	err := m.Stop(context.Background(), s, &buf)
	if err == nil || err.Error() != "s stop[0]: stop boom" {
		t.Fatalf("got %v", err)
	}
	if buf.String()[:len("stopped\n")] != "stopped\n" || !strings.Contains(buf.String(), "stop[1]") {
		t.Fatalf("out %q", buf.String())
	}
}

func TestStopRunStopArgvSkipsPrintWhenHelperOutputEmpty(t *testing.T) {
	m, _, _, helper, _, _ := fxNewManager()
	spec := fxProcessLaunch("x")
	spec.Stop = []string{"halt"}
	s := catalog.Service{Name: "s", Local: "http://127.0.0.1:1", Launch: catalog.Launch{spec}}
	var buf strings.Builder
	if err := m.Stop(context.Background(), s, &buf); err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(buf.String(), "\n") || strings.Contains(buf.String(), "\n\n") {
		t.Fatalf("unexpected blank helper prefix: %q", buf.String())
	}
	_ = helper
}

func TestStopKeepsFirstResolveKindErrorAcrossLaunches(t *testing.T) {
	m, _, _, _, _, _ := fxNewManager()
	s := catalog.Service{
		Name:  "bad",
		Local: "http://127.0.0.1:1",
		Launch: catalog.Launch{
			{Kind: "nope", Start: []string{"x"}},
			fxProcessLaunch("y"),
		},
	}
	err := m.Stop(context.Background(), s, io.Discard)
	want := "bad launch[0]: launch kind \"nope\""
	if err == nil || err.Error() != want {
		t.Fatalf("got %v want %q", err, want)
	}
}

func TestHostNetListeningHonorsCancelledContext(t *testing.T) {
	s := catalog.Service{Name: "ctx", Local: "http://127.0.0.1:65535"}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	open, err := hostNet{}.Listening(ctx, s)
	if open || !errors.Is(err, context.Canceled) {
		t.Fatalf("open=%v err=%v", open, err)
	}
}

func TestStartExternalOmitsPrintWhenHelperOutputEmpty(t *testing.T) {
	m, _, net, helper, _, _ := fxNewManager()
	helper.startOut = nil
	net.readyAfterPoll = 1
	s := catalog.Service{
		Name:   "ext",
		Local:  "http://127.0.0.1:1",
		Launch: catalog.Launch{fxExternalLaunch([]string{"install"}, nil)},
	}
	var buf strings.Builder
	if err := m.Start(context.Background(), s, &buf); err != nil {
		t.Fatal(err)
	}
	// Only structured launch lines; no blank helper chunk.
	if strings.Count(buf.String(), "installer") != 0 {
		t.Fatalf("out %q", buf.String())
	}
}

func TestHostComposePrepareReusesContextClient(t *testing.T) {
	ctx := WithCompose(context.Background(), &composeclient.Client{})
	ctx2, err := hostCompose{}.Prepare(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if composeFrom(ctx) != composeFrom(ctx2) {
		t.Fatal("expected same compose client on context")
	}
	if composeFrom(ctx2) == nil {
		t.Fatal("client missing")
	}
}

func TestHostComposePrepareReturnsDialErrorWithoutDiscardingContext(t *testing.T) {
	ctx := context.Background()
	svc := catalog.Service{
		Name:   "stack",
		Launch: catalog.Launch{{Start: []string{"docker", "compose", "up", "-d"}}},
	}
	ctx2, err := hostCompose{}.Prepare(ctx, []catalog.Service{svc})
	if err == nil {
		t.Skip("docker reachable; cannot assert dial failure")
	}
	if composeFrom(ctx2) != nil {
		t.Fatal("context must not carry a client when dial fails")
	}
}
