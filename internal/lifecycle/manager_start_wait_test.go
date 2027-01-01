package lifecycle

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/nilox94/tscatalog/internal/catalog"
)

func TestStartWaitReturnsExitReasonBeforeTimeoutWhenPastDeadline(t *testing.T) {
	m, procs, net, _, _, clock := fxNewManager()
	net.ready = false
	procs.exitReason = "exited: early death"
	s := catalog.Service{
		Name:   "dead",
		Local:  "http://127.0.0.1:9",
		Launch: catalog.Launch{fxProcessLaunch("sleep")},
	}
	wait := time.Second
	m.StartWait = wait
	clock.now = time.Unix(0, 0).Add(wait + time.Hour)
	err := m.Start(context.Background(), s, io.Discard)
	want := "dead: exited: early death"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v want %q", err, want)
	}
	if strings.Contains(err.Error(), "still not listening") {
		t.Fatal("must not time out when exit reason is set")
	}
}
