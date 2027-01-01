//go:build unix

package lifecycle

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nilox94/tscatalog/internal/catalog"
)

func fxPollUntil(t *testing.T, deadline time.Duration, ok func() bool) {
	t.Helper()
	end := time.Now().Add(deadline)
	for {
		if ok() {
			return
		}
		if time.Now().After(end) {
			t.Fatal("poll deadline")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStartReportsExitReason(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	s := catalog.Service{
		Name:   "fastfail",
		Local:  "http://127.0.0.1:9",
		Launch: catalog.Launch{{Start: []string{"sh", "-c", "echo error: broker missing >&2; exit 1"}, Detach: true}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := NewManager().Start(ctx, s, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "broker missing") {
		t.Fatalf("got %v", err)
	}
	if !strings.HasPrefix(err.Error(), "fastfail") {
		t.Fatalf("got %v", err)
	}
	if ctx.Err() != nil {
		t.Fatal("start should return on exit, not timeout")
	}
}

func TestStartDetachedAndStopLeavesNoSurvivors(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	script := filepath.Join(dir, "loop.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nwhile true; do sleep 30; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := catalog.Service{
		Name:   "looptest",
		Launch: catalog.Launch{{Start: []string{script}, Detach: true}},
	}
	if err := startDetached(s.Name, 0, s.Launch[0]); err != nil {
		t.Fatal(err)
	}
	rec, err := readPidfile(s.Name, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := NewManager().Stop(ctx, s, io.Discard); err != nil {
		t.Fatal(err)
	}
	fxPollUntil(t, 5*time.Second, func() bool {
		err := syscall.Kill(rec.PID, 0)
		return errorsIsESRCH(err)
	})
	child := exec.Command("pgrep", "-P", fmt.Sprintf("%d", rec.PID))
	if out, err := child.CombinedOutput(); err == nil && len(strings.TrimSpace(string(out))) > 0 {
		t.Fatalf("descendants left: %s", out)
	}
}

func TestStopPIDLegacyPathIntegration(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "xdg-state"))

	legDir := filepath.Join(home, "Library", "Application Support", "tscatalog", "run")
	if err := os.MkdirAll(legDir, 0o700); err != nil {
		t.Fatal(err)
	}
	legPath := filepath.Join(legDir, "legacy.0.pid")
	script := filepath.Join(t.TempDir(), "short.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(script)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	startID, err := processStartID(cmd.Process.Pid)
	if err != nil || startID == "" {
		t.Fatal(err)
	}
	body := fmt.Sprintf("%d\n%s\n", cmd.Process.Pid, startID)
	if err := os.WriteFile(legPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	if err := stopPID("legacy", 0, "0"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("legacy pid was not signaled")
	}
}

func errorsIsESRCH(err error) bool {
	return err != nil && (err == syscall.ESRCH || strings.Contains(err.Error(), "no such process"))
}
