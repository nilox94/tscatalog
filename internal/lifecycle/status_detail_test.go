package lifecycle

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/composeclient"
)

func TestCutDetailExactly120BytesUnchanged(t *testing.T) {
	s := strings.Repeat("y", 120)
	if cutDetail(s) != s {
		t.Fatalf("got len %d", len(cutDetail(s)))
	}
}

func TestCutDetailTruncatesBeyond120Bytes(t *testing.T) {
	long := strings.Repeat("x", 130)
	got := cutDetail(long)
	if got != strings.Repeat("x", 120)+"…" {
		t.Fatalf("got len %d %q", len(got), got)
	}
}

func TestCutDetailBreaksOnInvalidUTF8ByteBoundary(t *testing.T) {
	// 119 ASCII bytes plus a 2-byte UTF-8 sequence would split the rune at byte 120.
	s := strings.Repeat("x", 119) + "é" + "tail"
	got := cutDetail(s)
	if !strings.HasSuffix(got, "…") || len(got) <= len("…") {
		t.Fatalf("got %q", got)
	}
	if len(got) > 123 {
		t.Fatalf("too long: %q", got)
	}
}

func TestCutDetailLeavesShortLinesUntouched(t *testing.T) {
	if cutDetail("  tidy  ") != "tidy" {
		t.Fatal(cutDetail("  tidy  "))
	}
}

func TestExternalStatusEmptyOutputMeansOk(t *testing.T) {
	s := catalog.Service{
		Name: "quiet",
		Launch: catalog.Launch{{
			Start:  []string{"true"},
			Status: []string{"true"},
		}},
	}
	rows := LaunchStatuses(context.Background(), s, nil, nil)
	if len(rows) != 1 || rows[0].State != LaunchRunning || rows[0].Detail != "ok" {
		t.Fatalf("%+v", rows[0])
	}
}

func TestExternalStatusPrefersStdoutOverStderr(t *testing.T) {
	s := catalog.Service{
		Name: "mix",
		Launch: catalog.Launch{{
			Start:  []string{"true"},
			Status: []string{"sh", "-c", "echo out; echo err >&2"},
		}},
	}
	rows := LaunchStatuses(context.Background(), s, nil, nil)
	if len(rows) != 1 || rows[0].Detail != "out" {
		t.Fatalf("%+v", rows[0])
	}
}

func TestDescribePartsPrefixesNameWhenIDSet(t *testing.T) {
	_, status, _ := (LaunchStatus{ID: "worker", State: LaunchRunning, Detail: "up"}).DescribeParts()
	if !strings.HasPrefix(status, "worker  ") {
		t.Fatalf("status %q", status)
	}
}

func TestExternalStatusRespectsLaunchCwd(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "status.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho from-cwd\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := catalog.Service{
		Name: "cwd",
		Launch: catalog.Launch{{
			Start:  []string{"true"},
			Status: []string{script},
			Cwd:    dir,
		}},
	}
	rows := LaunchStatuses(context.Background(), s, nil, nil)
	if len(rows) != 1 || rows[0].Detail != "from-cwd" {
		t.Fatalf("%+v", rows)
	}
}

func TestComposeStatusProjectLoadErrorIsGone(t *testing.T) {
	s := catalog.Service{
		Name: "stack",
		Launch: catalog.Launch{{
			Kind:  "compose",
			Cwd:   "/no/such/dir",
			Files: []string{"missing-compose.yaml"},
		}},
	}
	rows := LaunchStatuses(context.Background(), s, &composeclient.Client{}, nil)
	if len(rows) != 1 || rows[0].State != LaunchGone {
		t.Fatalf("%+v", rows)
	}
	if rows[0].Detail == "" || rows[0].Detail == "docker unavailable" {
		t.Fatalf("want load error detail, got %q", rows[0].Detail)
	}
}
