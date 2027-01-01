package lifecycle

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/nilox94/tscatalog/internal/catalog"
)

func TestStatusStripsTailscaleEnv(t *testing.T) {
	t.Setenv("TS_API_KEY", "tskey-api-secret")
	s := catalog.Service{
		Name: "helper",
		Launch: catalog.Launch{{
			Start:  []string{"true"},
			Status: []string{"sh", "-c", "printf '%s\n' \"$TS_API_KEY\""},
		}},
	}
	rows := LaunchStatuses(context.Background(), s, nil, nil)
	if len(rows) != 1 {
		t.Fatalf("rows %+v", rows)
	}
	if strings.Contains(rows[0].Detail, "tskey-api-secret") {
		t.Fatalf("status saw TS_API_KEY: %+v", rows[0])
	}
}

func TestLaunchStatusUnwatched(t *testing.T) {
	s := catalog.Service{
		Name: "helper",
		Launch: catalog.Launch{{
			Start: []string{"helper", "start"},
			Stop:  []string{"helper", "stop"},
		}},
	}
	rows := LaunchStatuses(context.Background(), s, nil, nil)
	if len(rows) != 1 {
		t.Fatalf("rows %+v", rows)
	}
	if rows[0].State != LaunchUnwatched || rows[0].Detail != "no status command" {
		t.Fatalf("%+v", rows[0])
	}
	if rows[0].Shape != "" || rows[0].PID != 0 || rows[0].ID != "" {
		t.Fatalf("%+v", rows[0])
	}
}

func TestDescribePartsCommand(t *testing.T) {
	key, status, cmd := (LaunchStatus{
		Shape:   ShapeProcess,
		State:   LaunchRunning,
		PID:     42,
		Command: "/bin/app --flag",
		Detail:  "/bin/app --flag",
	}).DescribeParts()
	if key != "process" || cmd != "/bin/app --flag" {
		t.Fatalf("key=%q status=%q cmd=%q", key, status, cmd)
	}
	if strings.Contains(status, "/bin/app") {
		t.Fatalf("status should omit duplicated command: %q", status)
	}
	if !strings.Contains(status, "pid 42") {
		t.Fatalf("status %q", status)
	}
	key, status, cmd = (LaunchStatus{
		Shape:   ShapeContainer,
		ID:      "app",
		State:   LaunchRunning,
		Detail:  "healthy",
		Command: "/usr/sbin/nginx",
	}).DescribeParts()
	if key != "container" || cmd != "/usr/sbin/nginx" || !strings.Contains(status, "healthy") {
		t.Fatalf("key=%q status=%q cmd=%q", key, status, cmd)
	}
	_, _, cmd = (LaunchStatus{Shape: ShapeProcess, State: LaunchExited, Command: "leftover"}).DescribeParts()
	if cmd != "" {
		t.Fatalf("exited cmd %q", cmd)
	}
}

func TestFormatPSDashEmptyNameAndZeroPID(t *testing.T) {
	got := FormatPS([]LaunchStatus{{
		Service: "solo",
		State:   LaunchRunning,
		Detail:  "up",
	}})
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines %d", len(lines))
	}
	fields := strings.Fields(lines[1])
	if len(fields) < 5 || fields[1] != "-" || fields[2] != "-" || fields[4] != "-" {
		t.Fatalf("row fields %v", fields)
	}
}

func TestFormatPSExactRows(t *testing.T) {
	row := func(service, id, shape string, state LaunchState, pid int, detail string) string {
		return fmt.Sprintf("%-16s %-18s %-9s %-10s %-8s %s\n",
			service, dash(id), dash(shape), state, pidCell(pid), detail)
	}
	header := fmt.Sprintf("%-16s %-18s %-9s %-10s %-8s %s\n",
		"SERVICE", "NAME", "SHAPE", "STATE", "PID", "DETAIL")
	want := header +
		row("helper", "", "", LaunchUnwatched, 0, "no status command") +
		row("stack", "app", "container", LaunchRunning, 0, "healthy") +
		row("api", "web", "process", LaunchExited, 4042, "exit 2")
	got := FormatPS([]LaunchStatus{
		{Service: "helper", State: LaunchUnwatched, Detail: "no status command"},
		{Service: "stack", ID: "app", Shape: ShapeContainer, State: LaunchRunning, Detail: "healthy"},
		{Service: "api", ID: "web", Shape: ShapeProcess, State: LaunchExited, PID: 4042, Detail: "exit 2"},
	})
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if FormatPS(nil) != header {
		t.Fatalf("nil rows:\n%s", FormatPS(nil))
	}
}
