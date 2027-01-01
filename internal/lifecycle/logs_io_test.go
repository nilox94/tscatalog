package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type rdMutexBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (m *rdMutexBuf) Write(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.buf.Write(p)
}

func (m *rdMutexBuf) String() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.buf.String()
}

func TestReadTailMissingFile(t *testing.T) {
	_, err := ReadTail(filepath.Join(t.TempDir(), "missing.log"), 10)
	if err == nil || err.Error() != "no log file" {
		t.Fatalf("err %v", err)
	}
}

func TestReadTailKeepsLastNLinesInFileOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "many.log")
	var b strings.Builder
	for i := range 6 {
		fmt.Fprintf(&b, "line-%d\n", i+1)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	lines, err := ReadTail(path, 3)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"line-4", "line-5", "line-6"}
	if len(lines) != len(want) {
		t.Fatalf("got %#v want %#v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("got %#v want %#v", lines, want)
		}
	}
}

func TestReadTailCounts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	content := "one\ntwo\nthree\nfour\nfive\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if lines, err := ReadTail(path, 0); err != nil || len(lines) != 0 {
		t.Fatalf("n=0: lines %#v err %v", lines, err)
	}
	lines, err := ReadTail(path, 2)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(lines, "|") != "four|five" {
		t.Fatalf("tail 2: %#v", lines)
	}
	all, err := ReadTail(path, -1)
	if err != nil || len(all) != 5 {
		t.Fatalf("all: %#v err %v", all, err)
	}
}

func TestReadTailEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.log")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	lines, err := ReadTail(path, 5)
	if err != nil {
		t.Fatal(err)
	}
	if lines == nil || len(lines) != 0 {
		t.Fatalf("want empty slice, got %#v", lines)
	}
}

func TestReadSinceAppendAndTruncate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "grow.log")
	if err := os.WriteFile(path, []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, off, err := ReadSince(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "alpha\n" || off != 6 {
		t.Fatalf("first read %q off %d", b, off)
	}
	b, off, err = ReadSince(path, off)
	if err != nil || len(b) != 0 || off != 6 {
		t.Fatalf("no new data: b %q off %d err %v", b, off, err)
	}
	if err := os.WriteFile(path, []byte("beta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, off, err = ReadSince(path, 6)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "beta\n" {
		t.Fatalf("after truncate reset got %q", b)
	}
	if off != int64(len("beta\n")) {
		t.Fatalf("off %d", off)
	}
}

func TestFollowFilePropagatesWriteError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wfail.log")
	if err := os.WriteFile(path, []byte("seed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- FollowFile(ctx, path, errWriter{}) }()
	// FollowFile polls every 200ms; wait for the follow goroutine to seek and enter its loop.
	time.Sleep(250 * time.Millisecond)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("trigger\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Sync(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	select {
	case err := <-done:
		if err == nil || err.Error() != "write fail" {
			t.Fatalf("err %v", err)
		}
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("timeout waiting for write error")
	}
}

func TestFollowFileCancelReturnsNilWithoutWaitingForTick(t *testing.T) {
	path := filepath.Join(t.TempDir(), "idle.log")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := FollowFile(ctx, path, io.Discard); err != nil {
		t.Fatalf("cancelled follow should return nil, got %v", err)
	}
}

func TestFollowFileMissingAndCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := FollowFile(ctx, filepath.Join(t.TempDir(), "nope.log"), io.Discard); err == nil || err.Error() != "no log file" {
		t.Fatalf("missing err %v", err)
	}
}

func TestFollowFileSeesAppendedBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "follow.log")
	if err := os.WriteFile(path, []byte("seed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var out rdMutexBuf
	done := make(chan error, 1)
	go func() { done <- FollowFile(ctx, path, &out) }()
	time.Sleep(30 * time.Millisecond)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("more data\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	deadline := time.After(2 * time.Second)
	for {
		got := out.String()
		if strings.Contains(got, "more data") {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("buffer %q", got)
		case <-time.After(50 * time.Millisecond):
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestPrefixLinesAndSplitLines(t *testing.T) {
	if got := prefixLines("", []string{"a", "b"}); len(got) != 2 || got[0] != "a" {
		t.Fatalf("no prefix %#v", got)
	}
	if got := prefixLines("x | ", []string{"a"}); got[0] != "x | a" {
		t.Fatalf("prefix %#v", got)
	}
	if splitLines("") != nil {
		t.Fatal("empty splitLines")
	}
	if got := splitLines("a\nb\n"); len(got) != 2 || got[1] != "b" {
		t.Fatalf("split %#v", got)
	}
}

func TestIndexByte(t *testing.T) {
	if indexByte([]byte("abc"), 'x') != -1 {
		t.Fatal("missing byte")
	}
	if indexByte([]byte("a\nb"), '\n') != 1 {
		t.Fatal("newline index")
	}
}

func TestPrefixWriterPartialAndFlush(t *testing.T) {
	var buf bytes.Buffer
	pw := &prefixWriter{w: &buf, prefix: "slot | "}
	if n, err := pw.Write([]byte("hel")); err != nil || n != 3 || buf.Len() != 0 {
		t.Fatalf("partial n=%d buf=%q err=%v", n, buf.String(), err)
	}
	if _, err := pw.Write([]byte("lo\n")); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "slot | hello\n" {
		t.Fatalf("complete line %q", buf.String())
	}
	buf.Reset()
	if _, err := pw.Write([]byte("a\nb\nc\n")); err != nil {
		t.Fatal(err)
	}
	want := "slot | a\nslot | b\nslot | c\n"
	if buf.String() != want {
		t.Fatalf("multi write got %q", buf.String())
	}
	buf.Reset()
	if _, err := pw.Write([]byte("tail")); err != nil {
		t.Fatal(err)
	}
	if err := pw.Flush(); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "slot | tail\n" {
		t.Fatalf("flush trailing %q", buf.String())
	}
}

func TestPrefixWriterConcurrentLines(t *testing.T) {
	var buf bytes.Buffer
	var mu sync.Mutex
	pw := &prefixWriter{w: &buf, prefix: "P | ", mu: &mu}
	const n = 20
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(v int) {
			defer wg.Done()
			line := strings.Repeat("x", v%5+1) + "\n"
			_, _ = pw.Write([]byte(line))
		}(i)
	}
	wg.Wait()
	out := buf.String()
	count := strings.Count(out, "P | ")
	if count != n {
		t.Fatalf("lines %d output %q", count, out)
	}
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if !strings.HasPrefix(line, "P | ") {
			t.Fatalf("bad line %q", line)
		}
		body := strings.TrimPrefix(line, "P | ")
		if strings.Contains(body, "\n") || body == "" {
			t.Fatalf("interleaved %q", line)
		}
	}
}

func TestLockedWriterSerializesWrites(t *testing.T) {
	var buf bytes.Buffer
	var mu sync.Mutex
	lw := &lockedWriter{w: &buf, mu: &mu}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = lw.Write([]byte("chunk"))
		}()
	}
	wg.Wait()
	if len(buf.String()) != 50*len("chunk") {
		t.Fatalf("len %d", len(buf.String()))
	}
}

type errWriter struct{}

func (errWriter) Write([]byte) (int, error) { return 0, errors.New("write fail") }

func TestPrefixWriterWriteError(t *testing.T) {
	pw := &prefixWriter{w: errWriter{}, prefix: "p | "}
	if _, err := pw.Write([]byte("line\n")); err == nil {
		t.Fatal("expected error")
	}
}
