//go:build unix

package lifecycle

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/nilox94/tscatalog/internal/catalog"
)

func rdSetupState(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
}

func rdWritePidfile(t *testing.T, service string, index int, pid int, startID string) {
	t.Helper()
	path, err := pidPath(service, index)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	body := strconv.Itoa(pid) + "\n"
	if startID != "" {
		body += startID + "\n"
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func rdWriteExit(t *testing.T, service, id string, rec ExitRecord) {
	t.Helper()
	path, err := exitPath(service, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeExit(path, rec); err != nil {
		t.Fatal(err)
	}
}

func TestExitStateMapsDetailText(t *testing.T) {
	cases := []struct {
		name       string
		rec        ExitRecord
		wantState  LaunchState
		wantDetail string
	}{
		{"exited", ExitRecord{State: "exited", Code: 42}, LaunchExited, "exit 42"},
		{"signaled", ExitRecord{State: "signaled", Signal: "TERM"}, LaunchSignaled, "signal TERM"},
		{"stopped", ExitRecord{State: "stopped"}, LaunchStopped, "stopped"},
		{"empty state", ExitRecord{State: ""}, LaunchGone, "bad exit status"},
		{"unknown", ExitRecord{State: "weird"}, LaunchGone, "weird"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotState, gotDetail := exitState(tc.rec)
			if gotState != tc.wantState || gotDetail != tc.wantDetail {
				t.Fatalf("got state=%q detail=%q want %q %q", gotState, gotDetail, tc.wantState, tc.wantDetail)
			}
		})
	}
}

func TestProcessStatusRunningUsesLivePid(t *testing.T) {
	rdSetupState(t)
	const cmd = "/bin/sleep 300"
	s := catalog.Service{
		Name: "live",
		Launch: catalog.Launch{{
			Start:  []string{"/bin/sleep", "300"},
			Detach: true,
		}},
	}
	rdWritePidfile(t, s.Name, 0, os.Getpid(), "")
	rows := LaunchStatuses(context.Background(), s, nil, nil)
	if len(rows) != 1 {
		t.Fatalf("rows %+v", rows)
	}
	st := rows[0]
	if st.State != LaunchRunning || st.PID != os.Getpid() || st.Shape != ShapeProcess {
		t.Fatalf("%+v", st)
	}
	if st.Command != cmd || st.Detail != cmd {
		t.Fatalf("command/detail %q %q", st.Command, st.Detail)
	}
}

func TestProcessStatusExitRecordDetail(t *testing.T) {
	rdSetupState(t)
	s := catalog.Service{
		Name: "done",
		Launch: catalog.Launch{{
			Start:  []string{"true"},
			Detach: true,
			Name:   "slot",
		}},
	}
	rdWriteExit(t, s.Name, "slot", ExitRecord{State: "exited", Code: 9, At: time.Now()})
	rows := LaunchStatuses(context.Background(), s, nil, nil)
	if len(rows) != 1 {
		t.Fatalf("rows %+v", rows)
	}
	if rows[0].State != LaunchExited || rows[0].Detail != "exit 9" {
		t.Fatalf("%+v", rows[0])
	}
	if rows[0].ID != "slot" {
		t.Fatalf("id %q", rows[0].ID)
	}
}

func TestProcessStatusNotStarted(t *testing.T) {
	rdSetupState(t)
	s := catalog.Service{
		Name:   "idle",
		Launch: catalog.Launch{{Start: []string{"true"}, Detach: true}},
	}
	rows := LaunchStatuses(context.Background(), s, nil, nil)
	if len(rows) != 1 || rows[0].State != LaunchGone || rows[0].Detail != "not started" {
		t.Fatalf("%+v", rows)
	}
}

func TestProcessStatusNoExitStatusAfterStalePid(t *testing.T) {
	rdSetupState(t)
	s := catalog.Service{
		Name:   "stale",
		Launch: catalog.Launch{{Start: []string{"true"}, Detach: true}},
	}
	rdWritePidfile(t, s.Name, 0, 999999, "")
	rows := LaunchStatuses(context.Background(), s, nil, nil)
	if len(rows) != 1 || rows[0].State != LaunchGone || rows[0].Detail != "no exit status" {
		t.Fatalf("%+v", rows)
	}
}

func TestLaunchStatusesExternalStatusTimesOutAsGone(t *testing.T) {
	s := catalog.Service{
		Name: "slow",
		Launch: catalog.Launch{{
			Start:  []string{"true"},
			Status: []string{"sleep", "30"},
		}},
	}
	// A caller deadline shorter than the 3s status limit expires first.
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	rows := LaunchStatuses(ctx, s, nil, nil)
	if len(rows) != 1 || rows[0].State != LaunchGone || rows[0].Detail != "status timed out" {
		t.Fatalf("%+v", rows)
	}
}

func TestLaunchStatusesExternalExitedDetailUsesExitCode(t *testing.T) {
	s := catalog.Service{
		Name: "bad",
		Launch: catalog.Launch{{
			Start:  []string{"true"},
			Status: []string{"sh", "-c", "exit 4"},
		}},
	}
	rows := LaunchStatuses(context.Background(), s, nil, nil)
	if len(rows) != 1 || rows[0].State != LaunchExited || rows[0].Detail != "exit 4" {
		t.Fatalf("%+v", rows)
	}
}

func TestLaunchStatusesExternalRunningUsesStdoutDetail(t *testing.T) {
	s := catalog.Service{
		Name: "ok",
		Launch: catalog.Launch{{
			Start:  []string{"true"},
			Status: []string{"printf", "ready"},
		}},
	}
	rows := LaunchStatuses(context.Background(), s, nil, nil)
	if len(rows) != 1 || rows[0].State != LaunchRunning || rows[0].Detail != "ready" {
		t.Fatalf("%+v", rows)
	}
}

func TestLaunchStatusesComposePlaceholderWithoutClient(t *testing.T) {
	s := catalog.Service{
		Name: "stack",
		Launch: catalog.Launch{{
			Kind:  "compose",
			Files: []string{"compose.yaml"},
		}},
	}
	rows := LaunchStatuses(context.Background(), s, nil, nil)
	if len(rows) != 1 {
		t.Fatalf("rows %+v", rows)
	}
	if rows[0].State != LaunchGone || rows[0].Detail != "docker unavailable" {
		t.Fatalf("%+v", rows[0])
	}
}

func TestLaunchStatusesComposePlaceholderDialError(t *testing.T) {
	s := catalog.Service{
		Name: "stack",
		Launch: catalog.Launch{{
			Kind:  "compose",
			Files: []string{"compose.yaml"},
		}},
	}
	errDial := fmt.Errorf("cannot connect to docker")
	rows := LaunchStatuses(context.Background(), s, nil, errDial)
	if len(rows) != 1 || rows[0].Detail != "cannot connect to docker" {
		t.Fatalf("%+v", rows)
	}
}
