//go:build unix

package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nilox94/tscatalog/internal/catalog"
)

func TestStartReportsExitReason(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	s := catalog.Service{
		Name:   "fastfail",
		Local:  "http://127.0.0.1:9",
		Launch: catalog.Launch{{Start: []string{"sh", "-c", "echo error: broker missing >&2; exit 1"}, Detach: true}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := Start(ctx, s, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "broker missing") {
		t.Fatalf("err %v", err)
	}
	if ctx.Err() != nil {
		t.Fatal("start waited out the deadline instead of the exit")
	}
}

func TestStartDetachedAndStop(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "loop.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nwhile true; do sleep 30; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := catalog.Service{
		Name: "looptest-" + filepath.Base(dir),
		Launch: catalog.Launch{{
			Start:  []string{script},
			Detach: true,
		}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := startDetached(s.Name, 0, s.Launch[0]); err != nil {
		t.Fatal(err)
	}
	path, err := pidPath(s.Name, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); err != nil {
		t.Fatal(err)
	}
	if err := Stop(ctx, s, io.Discard); err != nil {
		t.Fatal(err)
	}
}

func TestStopPIDLegacyPath(t *testing.T) {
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
	defer func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }()
	waited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(waited)
	}()
	startID, err := processStartID(cmd.Process.Pid)
	if err != nil || startID == "" {
		t.Fatal(err)
	}
	body := fmt.Sprintf("%d\n%s\n", cmd.Process.Pid, startID)
	if err := os.WriteFile(legPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := stopPID("legacy", 0, "0"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-waited:
	case <-time.After(2 * time.Second):
		t.Fatal("legacy pid was not signaled")
	}
}

func TestStartRefusesForeignListener(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	s := catalog.Service{
		Name:   "foreign",
		Local:  fmt.Sprintf("http://127.0.0.1:%d", port),
		Launch: catalog.Launch{{Start: []string{"sleep", "60"}, Detach: true}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err = Start(ctx, s, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "not by a process tscatalog started") {
		t.Fatalf("err %v", err)
	}
}

func TestStartStartsMissingLaunchWhenPortReady(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	dir := t.TempDir()
	script := filepath.Join(dir, "loop.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nwhile true; do sleep 30; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	s := catalog.Service{
		Name:  "multislot-" + filepath.Base(dir),
		Local: fmt.Sprintf("http://127.0.0.1:%d", port),
		Launch: catalog.Launch{
			{Name: "web", Start: []string{script}, Detach: true},
			{Name: "api", Start: []string{script}, Detach: true},
		},
	}
	if err := startDetached(s.Name, 0, s.Launch[0]); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := Start(ctx, s, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !detachedAlive(s.Name, 1) {
		t.Fatal("api launch was not started")
	}
	if err := Stop(context.Background(), s, io.Discard); err != nil {
		t.Fatal(err)
	}
}

func TestStopPIDClearsStalePidfile(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path, err := pidPath("stale", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("999999\nbogus\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = stopPID("stale", 0, "0")
	var stale stalePidfileError
	if !errors.As(err, &stale) {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("pidfile was not removed: %v", err)
	}
}

func TestStopClearsStalePidfile(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	s := catalog.Service{
		Name:   "stale-stop",
		Local:  "http://127.0.0.1:1",
		Launch: catalog.Launch{{Start: []string{"sleep", "60"}, Detach: true}},
	}
	path, err := pidPath(s.Name, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("999999\nbogus\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Stop(context.Background(), s, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("pidfile was not removed: %v", err)
	}
}
