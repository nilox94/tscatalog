//go:build unix

package lifecycle

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/composeclient"
)

func setupLogState(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
}

func writeProcessLog(t *testing.T, service, id, body string) {
	t.Helper()
	path, err := logPath(service, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareJobsErrorsAndSelection(t *testing.T) {
	s := catalog.Service{Name: "solo"}
	if _, _, err := prepareJobs(context.Background(), s, "", nil); err == nil || err.Error() != "solo: no logs command" {
		t.Fatalf("empty launch err %v", err)
	}
	s = catalog.Service{
		Name: "mix",
		Launch: catalog.Launch{
			{Start: []string{"true"}, Detach: true, Name: "alpha"},
			{Start: []string{"true"}, Logs: []string{"echo", "x"}},
		},
	}
	jobs, _, err := prepareJobs(context.Background(), s, "beta", nil)
	if err == nil || err.Error() != `mix: unknown "beta"` {
		t.Fatalf("unknown name err %v", err)
	}
	jobs, _, err = prepareJobs(context.Background(), s, "alpha", nil)
	if err != nil || len(jobs) != 1 || jobs[0].id != "alpha" {
		t.Fatalf("by name jobs %#v err %v", jobs, err)
	}
}

func TestCaptureLogsProcessFileAndMissing(t *testing.T) {
	setupLogState(t)
	s := catalog.Service{
		Name: "web",
		Launch: catalog.Launch{{
			Start:  []string{"true"},
			Detach: true,
			Name:   "app",
		}},
	}
	lines, files, stream, err := CaptureLogs(context.Background(), s, "", nil)
	if err == nil || !strings.Contains(err.Error(), "no log file") {
		t.Fatalf("missing file err %v", err)
	}
	if stream || len(lines) != 0 {
		t.Fatalf("lines %#v stream %v", lines, stream)
	}
	writeProcessLog(t, "web", "app", "line-one\nline-two\n")
	lines, files, stream, err = CaptureLogs(context.Background(), s, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if stream || len(files) != 1 || files[0].Prefix != "" {
		t.Fatalf("files %#v stream %v", files, stream)
	}
	want := []string{"line-one", "line-two"}
	if len(lines) != len(want) {
		t.Fatalf("lines %#v", lines)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("lines %#v", lines)
		}
	}
}

func TestLogsProcessTailAndMultiPrefix(t *testing.T) {
	setupLogState(t)
	s := catalog.Service{
		Name: "svc",
		Launch: catalog.Launch{
			{Start: []string{"true"}, Detach: true, Name: "a"},
			{Start: []string{"true"}, Detach: true, Name: "b"},
		},
	}
	pathA, _ := logPath("svc", "a")
	pathB, _ := logPath("svc", "b")
	for _, p := range []struct {
		path, body string
	}{
		{pathA, "aaa-1\naaa-2\naaa-3\n"},
		{pathB, "bbb-1\nbbb-2\n"},
	} {
		if err := os.WriteFile(p.path, []byte(p.body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	if err := Logs(context.Background(), s, "a", 1, false, true, &buf, nil); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(buf.String()); got != "aaa-3" {
		t.Fatalf("tail 1: %q", got)
	}
	buf.Reset()
	if err := Logs(context.Background(), s, "", -1, false, false, &buf, nil); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"a | aaa-1", "a | aaa-2", "a | aaa-3",
		"b | bbb-1", "b | bbb-2",
	}
	got := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("multi lines got %#v want %#v", got, want)
	}
}

func TestLogsExternalTailSetMessage(t *testing.T) {
	s := catalog.Service{
		Name: "ext",
		Launch: catalog.Launch{{
			Start: []string{"true"},
			Logs:  []string{"echo", "hello"},
		}},
	}
	var buf bytes.Buffer
	if err := Logs(context.Background(), s, "", 5, false, true, &buf, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "external logs ignore --tail") || !strings.Contains(buf.String(), "hello") {
		t.Fatalf("buf %q", buf.String())
	}
}

func TestLogsProcessFollowCancel(t *testing.T) {
	setupLogState(t)
	s := catalog.Service{
		Name: "follow",
		Launch: catalog.Launch{{
			Start:  []string{"true"},
			Detach: true,
		}},
	}
	path, err := logPath("follow", "0")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("start\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var out rdMutexBuf
	errCh := make(chan error, 1)
	go func() { errCh <- Logs(ctx, s, "", 0, true, false, &out, nil) }()
	time.Sleep(30 * time.Millisecond)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("followed\n")
	f.Close()
	deadline := time.After(2 * time.Second)
	for {
		got := out.String()
		if strings.Contains(got, "followed") {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("buf %q", got)
		case <-time.After(40 * time.Millisecond):
		}
	}
	cancel()
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
}

func TestCaptureExternalStderrOnFailure(t *testing.T) {
	s := catalog.Service{
		Name: "bad",
		Launch: catalog.Launch{{
			Start: []string{"true"},
			Logs:  []string{"sh", "-c", "echo oops >&2; exit 2"},
		}},
	}
	lines, _, stream, err := CaptureLogs(context.Background(), s, "", nil)
	if err == nil {
		t.Fatal("expected exit error")
	}
	if !stream || len(lines) != 1 || lines[0] != "stderr: oops" {
		t.Fatalf("lines %#v stream %v", lines, stream)
	}
}

func TestFollowStreamsExternal(t *testing.T) {
	s := catalog.Service{
		Name: "stream",
		Launch: catalog.Launch{{
			Start: []string{"true"},
			Logs:  []string{"sh", "-c", "printf 'one\\ntwo\\n'"},
		}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out := make(chan string, 4)
	errCh := make(chan error, 1)
	go func() { errCh <- FollowStreams(ctx, s, "", out) }()
	var got []string
	deadline := time.After(2 * time.Second)
	for len(got) < 2 {
		select {
		case line := <-out:
			got = append(got, line)
		case <-deadline:
			t.Fatalf("timeout got %#v", got)
		}
	}
	cancel()
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "one,two" {
		t.Fatalf("got %#v", got)
	}
}

func TestFollowStreamsMultiPrefix(t *testing.T) {
	s := catalog.Service{
		Name: "multi",
		Launch: catalog.Launch{
			{Start: []string{"true"}, Logs: []string{"printf", "a\n"}},
			{Start: []string{"true"}, Logs: []string{"printf", "b\n"}, Name: "second"},
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out := make(chan string, 4)
	go func() { _ = FollowStreams(ctx, s, "", out) }()
	var a, b bool
	deadline := time.After(2 * time.Second)
	for !(a && b) {
		select {
		case line := <-out:
			if strings.Contains(line, "0 | a") {
				a = true
			}
			if strings.Contains(line, "second | b") {
				b = true
			}
		case <-deadline:
			t.Fatal("timeout waiting for streams")
		}
	}
	cancel()
}

func TestDialForNoCompose(t *testing.T) {
	s := catalog.Service{
		Name:   "proc",
		Launch: catalog.Launch{{Start: []string{"true"}, Detach: true}},
	}
	comp, err := dialFor(context.Background(), s)
	if err != nil || comp != nil {
		t.Fatalf("comp %v err %v", comp, err)
	}
}

func TestRunJobsCancelSwallowsCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	jobs := []logJob{{kind: catalog.KindExternal, spec: catalog.LaunchSpec{Logs: []string{"sleep", "1"}}}}
	var buf bytes.Buffer
	err := runJobs(ctx, catalog.Service{Name: "x"}, jobs, 0, true, &buf, nil)
	if err != nil {
		t.Fatalf("cancel err %v", err)
	}
}

func TestRunJobComposeUnavailable(t *testing.T) {
	proj := t.TempDir()
	body := []byte("name: demo\nservices:\n  web:\n    image: nginx:alpine\n")
	if err := os.WriteFile(filepath.Join(proj, "compose.yaml"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	job := logJob{
		index: 0,
		spec: catalog.LaunchSpec{
			Kind:     "compose",
			Cwd:      proj,
			Files:    []string{"compose.yaml"},
			Services: []string{"web"},
		},
		kind: catalog.KindCompose,
		id:   "stack",
	}
	var buf bytes.Buffer
	err := runJob(context.Background(), catalog.Service{Name: "stack"}, job, false, 10, false, &buf, nil, nil)
	if err == nil || err.Error() != "docker unavailable" {
		t.Fatalf("err %v", err)
	}
}

func TestPrepareJobsComposeServiceName(t *testing.T) {
	proj := t.TempDir()
	body := []byte("name: demo\nservices:\n  web:\n    image: nginx:alpine\n  api:\n    image: nginx:alpine\n")
	if err := os.WriteFile(filepath.Join(proj, "compose.yaml"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	spec := catalog.LaunchSpec{
		Kind:     "compose",
		Cwd:      proj,
		Files:    []string{"compose.yaml"},
		Services: []string{"web", "api"},
	}
	s := catalog.Service{Name: "app", Launch: catalog.Launch{spec}}
	dummy := &composeclient.Client{}
	jobs, _, err := prepareJobs(context.Background(), s, "api", dummy)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].container != "api" {
		t.Fatalf("jobs %#v", jobs)
	}
	_, _, err = prepareJobs(context.Background(), s, "missing", dummy)
	if err == nil || !strings.Contains(err.Error(), `unknown "missing"`) {
		t.Fatalf("unknown service err %v", err)
	}
}

type rdFakeComposeLogs struct {
	fn func(context.Context, logJob, int, bool, io.Writer) error
}

func (f rdFakeComposeLogs) streamComposeLogs(ctx context.Context, job logJob, _ *composeclient.Client, tail int, follow bool, w io.Writer) error {
	return f.fn(ctx, job, tail, follow, w)
}

func rdWithComposeLogs(t *testing.T, fn func(context.Context, logJob, int, bool, io.Writer) error) {
	t.Helper()
	prev := rdComposeLogPort
	rdComposeLogPort = rdFakeComposeLogs{fn: fn}
	t.Cleanup(func() { rdComposeLogPort = prev })
}

func TestLogsComposeViaHook(t *testing.T) {
	proj := t.TempDir()
	body := []byte("name: demo\nservices:\n  web:\n    image: nginx:alpine\n")
	if err := os.WriteFile(filepath.Join(proj, "compose.yaml"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	s := catalog.Service{
		Name: "stack",
		Launch: catalog.Launch{{
			Kind:     "compose",
			Cwd:      proj,
			Files:    []string{"compose.yaml"},
			Services: []string{"web"},
		}},
	}
	dummy := &composeclient.Client{}
	rdWithComposeLogs(t, func(ctx context.Context, j logJob, tail int, follow bool, w io.Writer) error {
		_, err := io.WriteString(w, "from-compose\n")
		return err
	})
	var buf bytes.Buffer
	if err := Logs(context.Background(), s, "", 10, false, false, &buf, dummy); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(buf.String()) != "from-compose" {
		t.Fatalf("buf %q", buf.String())
	}
	lines, _, stream, err := CaptureLogs(context.Background(), s, "", dummy)
	if err != nil || !stream || len(lines) != 1 || lines[0] != "from-compose" {
		t.Fatalf("lines %#v stream %v err %v", lines, stream, err)
	}
}

func TestCaptureComposeAndStreamViaHook(t *testing.T) {
	proj := t.TempDir()
	body := []byte("name: demo\nservices:\n  web:\n    image: nginx:alpine\n")
	if err := os.WriteFile(filepath.Join(proj, "compose.yaml"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	spec := catalog.LaunchSpec{
		Kind:     "compose",
		Cwd:      proj,
		Files:    []string{"compose.yaml"},
		Services: []string{"web"},
	}
	job := logJob{index: 0, spec: spec, kind: catalog.KindCompose, id: "stack", container: "web"}
	dummy := &composeclient.Client{}
	rdWithComposeLogs(t, func(ctx context.Context, j logJob, tail int, follow bool, w io.Writer) error {
		if j.container != "web" {
			t.Fatalf("container %q", j.container)
		}
		_, err := io.WriteString(w, "web | compose-line\n")
		return err
	})
	lines, err := captureCompose(context.Background(), job, dummy, 10, false)
	if err != nil || len(lines) != 1 || lines[0] != "web | compose-line" {
		t.Fatalf("lines %#v err %v", lines, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := make(chan string, 2)
	rdWithComposeLogs(t, func(ctx context.Context, j logJob, tail int, follow bool, w io.Writer) error {
		_, _ = io.WriteString(w, "streamed\n")
		<-ctx.Done()
		return ctx.Err()
	})
	errCh := make(chan error, 1)
	go func() { errCh <- streamCompose(ctx, job, dummy, out) }()
	select {
	case line := <-out:
		if line != "streamed" {
			t.Fatalf("line %q", line)
		}
	case <-time.After(time.Second):
		t.Fatal("timeout")
	}
	cancel()
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
}

func TestFollowStreamsComposeHook(t *testing.T) {
	proj := t.TempDir()
	body := []byte("name: demo\nservices:\n  web:\n    image: nginx:alpine\n")
	if err := os.WriteFile(filepath.Join(proj, "compose.yaml"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	s := catalog.Service{
		Name: "stack",
		Launch: catalog.Launch{{
			Kind:     "compose",
			Cwd:      proj,
			Files:    []string{"compose.yaml"},
			Services: []string{"web"},
		}},
	}
	rdWithComposeLogs(t, func(ctx context.Context, j logJob, tail int, follow bool, w io.Writer) error {
		_, _ = io.WriteString(w, "compose-stream\n")
		<-ctx.Done()
		return ctx.Err()
	})
	ctx, cancel := context.WithCancel(context.Background())
	out := make(chan string, 2)
	errCh := make(chan error, 1)
	go func() { errCh <- FollowStreams(ctx, s, "", out) }()
	select {
	case line := <-out:
		if line != "compose-stream" {
			t.Fatalf("line %q", line)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout")
	}
	cancel()
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
}

func TestRunExternalCmdMultiFlush(t *testing.T) {
	job := logJob{
		index: 0,
		id:    "worker",
		spec:  catalog.LaunchSpec{Logs: []string{"printf", "partial"}},
	}
	var buf bytes.Buffer
	var mu sync.Mutex
	err := runExternalCmd(context.Background(), job, true, &buf, &mu)
	if err != nil {
		t.Fatal(err)
	}
	if buf.String() != "worker | partial\n" {
		t.Fatalf("buf %q", buf.String())
	}
}

func TestCaptureExternalContextCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	lines, err := captureExternal(ctx, catalog.LaunchSpec{
		Logs: []string{"sh", "-c", "sleep 2; echo late"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 0 {
		t.Fatalf("lines %#v", lines)
	}
}

func TestStreamExternalMulti(t *testing.T) {
	job := logJob{
		index: 0,
		id:    "0",
		spec:  catalog.LaunchSpec{Logs: []string{"sh", "-c", "printf 'out\\n'; printf 'err\\n' >&2"}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out := make(chan string, 4)
	var mu sync.Mutex
	var got []string
	go func() {
		_ = streamExternal(ctx, job, true, out)
	}()
	deadline := time.After(2 * time.Second)
loop:
	for {
		select {
		case line, ok := <-out:
			if !ok {
				break loop
			}
			mu.Lock()
			got = append(got, line)
			mu.Unlock()
			if len(got) >= 2 {
				cancel()
				break loop
			}
		case <-deadline:
			t.Fatalf("got %#v", got)
		}
	}
	if len(got) < 2 {
		t.Fatalf("got %#v", got)
	}
	hasOut, hasErr := false, false
	for _, line := range got {
		if strings.Contains(line, "0 | out") {
			hasOut = true
		}
		if strings.Contains(line, "0 | err") {
			hasErr = true
		}
	}
	if !hasOut || !hasErr {
		t.Fatalf("lines %#v", got)
	}
}

func TestCaptureLogsKeepsFirstMissingFileError(t *testing.T) {
	setupLogState(t)
	s := catalog.Service{
		Name: "web",
		Launch: catalog.Launch{
			{Start: []string{"true"}, Detach: true, Name: "first"},
			{Start: []string{"true"}, Detach: true, Name: "second"},
		},
	}
	writeProcessLog(t, "web", "second", "only-second\n")
	lines, files, stream, err := CaptureLogs(context.Background(), s, "", nil)
	if err == nil || err.Error() != "no log file" {
		t.Fatalf("err %v", err)
	}
	if stream || len(files) != 1 || files[0].Path == "" {
		t.Fatalf("files %#v stream %v", files, stream)
	}
	if len(lines) != 1 || lines[0] != "second | only-second" {
		t.Fatalf("lines %#v", lines)
	}
}

func TestCaptureLogsFileOffsetMatchesSize(t *testing.T) {
	setupLogState(t)
	s := catalog.Service{
		Name: "one",
		Launch: catalog.Launch{{
			Start:  []string{"true"},
			Detach: true,
		}},
	}
	body := "alpha\nbravo\n"
	writeProcessLog(t, "one", "0", body)
	_, files, _, err := CaptureLogs(context.Background(), s, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Offset != int64(len(body)) {
		t.Fatalf("files %#v", files)
	}
}

func TestCaptureLogsComposePropagatesStreamError(t *testing.T) {
	proj := t.TempDir()
	body := []byte("name: demo\nservices:\n  web:\n    image: nginx:alpine\n")
	if err := os.WriteFile(filepath.Join(proj, "compose.yaml"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	s := catalog.Service{
		Name: "stack",
		Launch: catalog.Launch{{
			Kind:     "compose",
			Cwd:      proj,
			Files:    []string{"compose.yaml"},
			Services: []string{"web"},
		}},
	}
	rdWithComposeLogs(t, func(ctx context.Context, j logJob, tail int, follow bool, w io.Writer) error {
		return fmt.Errorf("compose stream failed")
	})
	_, _, stream, err := CaptureLogs(context.Background(), s, "", &composeclient.Client{})
	if !stream || err == nil || err.Error() != "compose stream failed" {
		t.Fatalf("stream %v err %v", stream, err)
	}
}

func TestFollowStreamsReturnsNoLogsCommandError(t *testing.T) {
	s := catalog.Service{
		Name: "ext",
		Launch: catalog.Launch{{
			Start: []string{"true"},
		}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := FollowStreams(ctx, s, "", make(chan string, 1))
	if err == nil || err.Error() != "ext: no logs command" {
		t.Fatalf("err %v", err)
	}
}

func TestLogsProcessTailZeroPrintsNothingBeforeFollow(t *testing.T) {
	setupLogState(t)
	s := catalog.Service{
		Name: "tailzero",
		Launch: catalog.Launch{{
			Start:  []string{"true"},
			Detach: true,
		}},
	}
	writeProcessLog(t, "tailzero", "0", "skip-me\n")
	var out rdMutexBuf
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = Logs(ctx, s, "", 0, false, false, &out, nil) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	if out.String() != "" {
		t.Fatalf("tail 0 should not replay file: %q", out.String())
	}
}

func TestPrepareJobsRejectsInvalidLaunchKind(t *testing.T) {
	s := catalog.Service{
		Name: "bad",
		Launch: catalog.Launch{{
			Start: []string{"true"},
			Kind:  "nope",
		}},
	}
	_, _, err := prepareJobs(context.Background(), s, "", nil)
	if err == nil || !strings.Contains(err.Error(), "bad:") {
		t.Fatalf("err %v", err)
	}
}

func TestPrepareJobsComposeUnknownServiceExactError(t *testing.T) {
	proj := t.TempDir()
	body := []byte("name: demo\nservices:\n  web:\n    image: nginx:alpine\n")
	if err := os.WriteFile(filepath.Join(proj, "compose.yaml"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	spec := catalog.LaunchSpec{
		Kind:     "compose",
		Cwd:      proj,
		Files:    []string{"compose.yaml"},
		Services: []string{"web"},
	}
	s := catalog.Service{Name: "app", Launch: catalog.Launch{spec}}
	_, _, err := prepareJobs(context.Background(), s, "api", &composeclient.Client{})
	if err == nil || err.Error() != `app: unknown "api"` {
		t.Fatalf("err %v", err)
	}
}

func TestLogsTailSetMessageOnceForExternal(t *testing.T) {
	s := catalog.Service{
		Name: "ext",
		Launch: catalog.Launch{
			{Start: []string{"true"}, Logs: []string{"echo", "one"}},
			{Start: []string{"true"}, Logs: []string{"echo", "two"}},
		},
	}
	var buf bytes.Buffer
	if err := Logs(context.Background(), s, "", 3, false, true, &buf, nil); err != nil {
		t.Fatal(err)
	}
	count := strings.Count(buf.String(), "external logs ignore --tail")
	if count != 1 {
		t.Fatalf("message count %d:\n%s", count, buf.String())
	}
}

func TestLogsExternalArgvFailureReturnsExitError(t *testing.T) {
	s := catalog.Service{
		Name: "ext",
		Launch: catalog.Launch{{
			Start: []string{"true"},
			Logs:  []string{"sh", "-c", "exit 9"},
		}},
	}
	var buf bytes.Buffer
	err := Logs(context.Background(), s, "", 0, false, false, &buf, nil)
	if err == nil {
		t.Fatal("expected exit error")
	}
	if !strings.Contains(err.Error(), "exit status") {
		t.Fatalf("err %v", err)
	}
}

func TestCaptureLogsExternalWithoutLogsCommandRecordsFirstError(t *testing.T) {
	s := catalog.Service{
		Name: "mix",
		Launch: catalog.Launch{
			{Start: []string{"true"}, Logs: []string{"echo", "ok"}},
			{Start: []string{"true"}},
		},
	}
	lines, _, stream, err := CaptureLogs(context.Background(), s, "", nil)
	if err == nil || err.Error() != "mix: no logs command" {
		t.Fatalf("err %v", err)
	}
	if !stream || len(lines) != 1 || lines[0] != "0 | ok" {
		t.Fatalf("lines %#v stream %v", lines, stream)
	}
}

func TestFollowStreamsSurfacesComposeStreamError(t *testing.T) {
	proj := t.TempDir()
	body := []byte("name: demo\nservices:\n  web:\n    image: nginx:alpine\n")
	if err := os.WriteFile(filepath.Join(proj, "compose.yaml"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	s := catalog.Service{
		Name: "stack",
		Launch: catalog.Launch{{
			Kind:     "compose",
			Cwd:      proj,
			Files:    []string{"compose.yaml"},
			Services: []string{"web"},
		}},
	}
	rdWithComposeLogs(t, func(ctx context.Context, j logJob, tail int, follow bool, w io.Writer) error {
		return fmt.Errorf("compose follow failed")
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := FollowStreams(ctx, s, "", make(chan string, 1))
	if err == nil || err.Error() != "compose follow failed" {
		t.Fatalf("err %v", err)
	}
}

func TestLogsMissingProcessLogReturnsNoLogFile(t *testing.T) {
	setupLogState(t)
	s := catalog.Service{
		Name: "solo",
		Launch: catalog.Launch{{
			Start:  []string{"true"},
			Detach: true,
		}},
	}
	var buf bytes.Buffer
	err := Logs(context.Background(), s, "", 10, false, false, &buf, nil)
	if err == nil || err.Error() != "no log file" {
		t.Fatalf("err %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("buf %q", buf.String())
	}
}

func TestLockedWriterWithNilMutexStillWrites(t *testing.T) {
	var buf bytes.Buffer
	lw := &lockedWriter{w: &buf, mu: nil}
	if _, err := lw.Write([]byte("ok")); err != nil || buf.String() != "ok" {
		t.Fatalf("buf %q err %v", buf.String(), err)
	}
}
