package lifecycle

import (
	"fmt"
	"strings"
	"testing"

	"github.com/acarl005/stripansi"
)

func rdLaunchTableRow(kind, name, status, command string) string {
	return fmt.Sprintf("  %-*s  %-*s  %-*s  %s\n",
		LaunchKindWidth, kind,
		LaunchNameWidth, name,
		LaunchStatusWidth, status,
		command)
}

func TestFormatLaunchTableExactRows(t *testing.T) {
	long := strings.Repeat("x", 50)
	wantCmd := strings.Repeat("x", LaunchCommandWidth-1) + "…"
	header := rdLaunchTableRow("KIND", "NAME", "STATUS", "COMMAND")
	want := "\n" + header +
		rdLaunchTableRow("process", "-", "running", wantCmd)
	got := stripansi.Strip(FormatLaunchTable([]LaunchStatus{{
		Shape:   ShapeProcess,
		State:   LaunchRunning,
		Command: long,
		Detail:  long,
	}}))
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestClipCellWidthRules(t *testing.T) {
	if clipCell("hello", 0) != "" {
		t.Fatalf("width 0: %q", clipCell("hello", 0))
	}
	if clipCell("hello", 1) != "…" {
		t.Fatalf("width 1: %q", clipCell("hello", 1))
	}
	if clipCell("abc", 4) != "abc" {
		t.Fatalf("exact fit: %q", clipCell("abc", 4))
	}
	if clipCell("abcde", 4) != "abc…" {
		t.Fatalf("truncate: %q", clipCell("abcde", 4))
	}
	if clipCell("abcd", 4) != "abc…" {
		t.Fatalf("width=rune count still reserves ellipsis: %q", clipCell("abcd", 4))
	}
}

func TestFormatLaunchTableExitedAndContainer(t *testing.T) {
	want := "\n" + rdLaunchTableRow("KIND", "NAME", "STATUS", "COMMAND") +
		rdLaunchTableRow("process", "web", "exited  exit 1", "") +
		rdLaunchTableRow("container", "api", "running  pid 7  up", "redis-server")
	got := stripansi.Strip(FormatLaunchTable([]LaunchStatus{
		{Shape: ShapeProcess, ID: "web", State: LaunchExited, Detail: "exit 1"},
		{Shape: ShapeContainer, ID: "api", State: LaunchRunning, PID: 7, Detail: "up", Command: "redis-server"},
	}))
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if FormatLaunchTable(nil) != "" {
		t.Fatalf("empty table should be %q got %q", "", FormatLaunchTable(nil))
	}
}
