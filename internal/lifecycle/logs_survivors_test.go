//go:build unix

package lifecycle

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/composeclient"
)

func rdFastFollowPoll(t *testing.T) {
	t.Helper()
	prev := rdFollowPollInterval
	rdFollowPollInterval = time.Millisecond
	t.Cleanup(func() { rdFollowPollInterval = prev })
}

func TestReadTailAtLineLimitKeepsEveryLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "exact.log")
	if err := os.WriteFile(path, []byte("a\nb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lines, err := ReadTail(path, 2)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(lines, ",") != "a,b" {
		t.Fatalf("got %#v", lines)
	}
}

func TestReadTailDropsOldestWhenOneLineOverLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "drop.log")
	if err := os.WriteFile(path, []byte("drop\nkeep1\nkeep2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lines, err := ReadTail(path, 2)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(lines, ",") != "keep1,keep2" {
		t.Fatalf("got %#v", lines)
	}
}

func TestFollowFilePollSeesAppendedBytesWithFastInterval(t *testing.T) {
	rdFastFollowPoll(t)
	path := filepath.Join(t.TempDir(), "grow.log")
	if err := os.WriteFile(path, []byte("end\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var out rdMutexBuf
	done := make(chan error, 1)
	go func() { done <- FollowFile(ctx, path, &out) }()
	deadline := time.After(500 * time.Millisecond)
	for out.String() == "" {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString("live\n")
		f.Close()
		select {
		case <-deadline:
			t.Fatalf("no bytes yet: %q", out.String())
		case <-time.After(5 * time.Millisecond):
		}
	}
	if out.String() != "live\n" {
		t.Fatalf("got %q", out.String())
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestFollowFileCancelOnIdleFileReturnsNil(t *testing.T) {
	rdFastFollowPoll(t)
	path := filepath.Join(t.TempDir(), "idle.log")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := FollowFile(ctx, path, io.Discard); err != nil {
		t.Fatalf("got %v", err)
	}
}

func TestCaptureLogsKeepsFirstErrorWhenSecondSlotAlsoFails(t *testing.T) {
	setupLogState(t)
	s := catalog.Service{
		Name: "web",
		Launch: catalog.Launch{
			{Start: []string{"true"}, Detach: true, Name: "first"},
			{Start: []string{"true"}, Detach: true, Name: "second"},
		},
	}
	_, _, _, err := CaptureLogs(context.Background(), s, "", nil)
	if err == nil || err.Error() != "no log file" {
		t.Fatalf("err %v", err)
	}
}

func TestCaptureLogsExternalExitErrorNotReplacedByLaterComposeError(t *testing.T) {
	proj := t.TempDir()
	body := []byte("name: demo\nservices:\n  web:\n    image: nginx:alpine\n")
	if err := os.WriteFile(filepath.Join(proj, "compose.yaml"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	s := catalog.Service{
		Name: "mix",
		Launch: catalog.Launch{
			{Start: []string{"true"}, Logs: []string{"sh", "-c", "echo fail >&2; exit 5"}},
			{Kind: "compose", Cwd: proj, Files: []string{"compose.yaml"}, Services: []string{"web"}},
		},
	}
	rdWithComposeLogs(t, func(ctx context.Context, j logJob, tail int, follow bool, w io.Writer) error {
		return fmt.Errorf("later compose error")
	})
	_, _, _, err := CaptureLogs(context.Background(), s, "", &composeclient.Client{})
	if err == nil || !strings.Contains(err.Error(), "exit status") {
		t.Fatalf("want external exit first, got %v", err)
	}
}

func TestFollowStreamsCanceledContextIgnoresExternalFailure(t *testing.T) {
	s := catalog.Service{
		Name: "ext",
		Launch: catalog.Launch{{
			Start: []string{"true"},
			Logs:  []string{"sleep", "30"},
		}},
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- FollowStreams(ctx, s, "", make(chan string, 1)) }()
	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("canceled ctx suppresses stream errors: %v", err)
	}
}

func TestFollowStreamsProcessOnlyServiceReturnsNil(t *testing.T) {
	s := catalog.Service{
		Name:   "proc",
		Launch: catalog.Launch{{Start: []string{"true"}, Detach: true}},
	}
	if err := FollowStreams(context.Background(), s, "", make(chan string)); err != nil {
		t.Fatalf("err %v", err)
	}
}

func TestPrepareJobsReusesProvidedComposeClient(t *testing.T) {
	proj := t.TempDir()
	body := []byte("name: demo\nservices:\n  web:\n    image: nginx:alpine\n")
	if err := os.WriteFile(filepath.Join(proj, "compose.yaml"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	spec := catalog.LaunchSpec{
		Kind: "compose", Cwd: proj, Files: []string{"compose.yaml"}, Services: []string{"web"},
	}
	s := catalog.Service{Name: "app", Launch: catalog.Launch{spec}}
	client := &composeclient.Client{}
	jobs, out, err := prepareJobs(context.Background(), s, "", client)
	if err != nil || out != client || len(jobs) != 1 || jobs[0].kind != catalog.KindCompose {
		t.Fatalf("jobs %#v comp %p err %v", jobs, out, err)
	}
}

func TestPrepareJobsWhichSelectsProcessLaunchByName(t *testing.T) {
	s := catalog.Service{
		Name: "svc",
		Launch: catalog.Launch{
			{Start: []string{"true"}, Detach: true, Name: "worker"},
			{Kind: "compose", Files: []string{"compose.yaml"}},
		},
	}
	jobs, _, err := prepareJobs(context.Background(), s, "worker", nil)
	if err != nil || len(jobs) != 1 || jobs[0].id != "worker" || jobs[0].kind != catalog.KindProcess {
		t.Fatalf("jobs %#v err %v", jobs, err)
	}
}

func TestPrepareJobsUnknownWhenTwoComposeStacks(t *testing.T) {
	spec := catalog.LaunchSpec{Kind: "compose", Files: []string{"a.yaml"}}
	s := catalog.Service{Name: "app", Launch: catalog.Launch{spec, spec}}
	_, _, err := prepareJobs(context.Background(), s, "web", nil)
	if err == nil || err.Error() != `app: unknown "web"` {
		t.Fatalf("err %v", err)
	}
}

func TestRunJobsReturnsFirstErrorDespiteCancel(t *testing.T) {
	setupLogState(t)
	s := catalog.Service{
		Name: "web",
		Launch: catalog.Launch{
			{Start: []string{"true"}, Detach: true, Name: "a"},
			{Start: []string{"true"}, Detach: true, Name: "b"},
		},
	}
	var buf bytes.Buffer
	err := Logs(context.Background(), s, "", 10, false, false, &buf, nil)
	if err == nil || err.Error() != "no log file" {
		t.Fatalf("err %v", err)
	}
}

func TestRunJobsCancelWithoutErrorReturnsNil(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := runJobs(ctx, catalog.Service{Name: "x"}, nil, 0, false, io.Discard, nil)
	if err != nil {
		t.Fatalf("got %v", err)
	}
}

func TestRunJobFollowPrefixesLinesWhenMulti(t *testing.T) {
	rdFastFollowPoll(t)
	setupLogState(t)
	s := catalog.Service{
		Name: "svc",
		Launch: catalog.Launch{
			{Start: []string{"true"}, Detach: true, Name: "a"},
			{Start: []string{"true"}, Detach: true, Name: "b"},
		},
	}
	for _, id := range []string{"a", "b"} {
		writeProcessLog(t, "svc", id, "seed\n")
	}
	ctx, cancel := context.WithCancel(context.Background())
	var out rdMutexBuf
	errCh := make(chan error, 1)
	go func() { errCh <- Logs(ctx, s, "", 0, true, false, &out, nil) }()
	path, _ := logPath("svc", "a")
	deadline := time.After(500 * time.Millisecond)
	for !strings.Contains(out.String(), "a | tail") {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString("tail\n")
		f.Close()
		select {
		case <-deadline:
			t.Fatalf("buf %q", out.String())
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
}

func TestCaptureExternalRunsFromLaunchCwd(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "log.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho from-cwd\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	lines, err := captureExternal(context.Background(), catalog.LaunchSpec{
		Logs: []string{script},
		Cwd:  dir,
	})
	if err != nil || len(lines) != 1 || lines[0] != "from-cwd" {
		t.Fatalf("lines %#v err %v", lines, err)
	}
}

func TestRunExternalCmdRunsFromLaunchCwd(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "log.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho argv-cwd\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	job := logJob{
		spec: catalog.LaunchSpec{Logs: []string{script}, Cwd: dir},
	}
	var buf bytes.Buffer
	if err := runExternalCmd(context.Background(), job, false, &buf, nil); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(buf.String()) != "argv-cwd" {
		t.Fatalf("buf %q", buf.String())
	}
}

func TestStreamExternalUsesLaunchCwd(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "log.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf 'stream-cwd\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	job := logJob{
		spec: catalog.LaunchSpec{Logs: []string{script}, Cwd: dir},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out := make(chan string, 1)
	if err := streamExternal(ctx, job, false, out); err != nil {
		t.Fatal(err)
	}
	select {
	case line := <-out:
		if line != "stream-cwd" {
			t.Fatalf("line %q", line)
		}
	case <-time.After(time.Second):
		t.Fatal("timeout")
	}
}

func TestStreamComposeCancelSuppressesWriterError(t *testing.T) {
	proj := t.TempDir()
	spec := catalog.LaunchSpec{Kind: "compose", Cwd: proj, Files: []string{"compose.yaml"}}
	job := logJob{spec: spec, kind: catalog.KindCompose}
	rdWithComposeLogs(t, func(ctx context.Context, j logJob, tail int, follow bool, w io.Writer) error {
		return fmt.Errorf("writer failed")
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := streamCompose(ctx, job, &composeclient.Client{}, make(chan string, 1)); err != nil {
		t.Fatalf("got %v", err)
	}
}

func TestStreamComposeReturnsWriterErrorWhenContextAlive(t *testing.T) {
	job := logJob{kind: catalog.KindCompose, spec: catalog.LaunchSpec{Kind: "compose"}}
	rdWithComposeLogs(t, func(ctx context.Context, j logJob, tail int, follow bool, w io.Writer) error {
		_, _ = io.WriteString(w, "one line\n")
		return fmt.Errorf("stream broke")
	})
	ctx := context.Background()
	out := make(chan string, 2)
	err := streamCompose(ctx, job, &composeclient.Client{}, out)
	if err == nil || err.Error() != "stream broke" {
		t.Fatalf("err %v", err)
	}
}

func TestDefaultComposeLogPortPropagatesProjectError(t *testing.T) {
	job := logJob{spec: catalog.LaunchSpec{Kind: "compose", Files: []string{"/no/such/compose.yaml"}}}
	err := (defaultComposeLogPort{}).streamComposeLogs(context.Background(), job, &composeclient.Client{}, 0, false, io.Discard)
	if err == nil {
		t.Fatal("expected project load error")
	}
}

func TestPrefixWriterFlushEmitsBytesWithoutTrailingNewline(t *testing.T) {
	var buf bytes.Buffer
	pw := &prefixWriter{w: &buf, prefix: "p | "}
	if _, err := pw.Write([]byte("no newline")); err != nil {
		t.Fatal(err)
	}
	if buf.Len() != 0 {
		t.Fatalf("partial should stay buffered: %q", buf.String())
	}
	if err := pw.Flush(); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "p | no newline\n" {
		t.Fatalf("got %q", buf.String())
	}
}
