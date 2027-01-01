//go:build unix

package lifecycle

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/nilox94/tscatalog/internal/catalog"
)

func TestCatalogOwnsLivePIDFileIntegration(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	startID, err := processStartID(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	path, err := pidPath("owned", 0)
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf("%d\n%s\n", cmd.Process.Pid, startID)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	s := catalog.Service{Name: "owned", Launch: catalog.Launch{{Start: []string{"sleep", "30"}, Detach: true}}}
	if !NewManager().CatalogOwns(s) {
		t.Fatal("live pidfile should be owned")
	}
}

func TestRestartLaunchesWhenDownIntegration(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not installed")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	script := filepath.Join(dir, "serve.py")
	body := fmt.Sprintf("import socket\ns=socket.create_server(('127.0.0.1', %d))\nwhile True:\n    c,_=s.accept()\n    c.close()\n", port)
	if err := os.WriteFile(script, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	s := catalog.Service{
		Name:   "uptest",
		Local:  fmt.Sprintf("http://127.0.0.1:%d", port),
		Launch: catalog.Launch{{Start: []string{"python3", script}, Detach: true}},
	}
	cat := &catalog.File{Endpoint: catalog.DefaultEndpoint, Services: []catalog.Service{s}}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	t.Cleanup(func() { _ = NewManager().Stop(context.Background(), s, io.Discard) })
	if err := NewManager().Restart(ctx, cat, "uptest", io.Discard); err != nil {
		t.Fatal(err)
	}
	if !NewManager().CatalogOwns(s) {
		t.Fatal("launched process should be owned")
	}
}
