//go:build unix

package main

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/nilox94/tscatalog/internal/catalog"
)

func catalogOnPort(t *testing.T, name string, port int) *catalog.File {
	t.Helper()
	body := fmt.Sprintf(`
endpoint: tcp:443
services:
  - name: %s
    local: http://127.0.0.1:%d
    launch:
      - start: ["true"]
`, name, port)
	cat, err := catalog.Load(writeCatalog(t, body))
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func TestRunRuntimeWithListeningPort(t *testing.T) {
	isolateHome(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	cat := catalogOnPort(t, "bound", port)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := runRuntime(ctx, cat, []string{"bound"}); err != nil {
		t.Fatalf("runtime: %v", err)
	}
}

func TestRunStopExternalNoStopArgv(t *testing.T) {
	cat, err := catalog.Load(writeCatalog(t, sampleCatalogYAML()))
	if err != nil {
		t.Fatal(err)
	}
	err = runStop(context.Background(), cat, []string{"helper"})
	if err == nil || !strings.Contains(err.Error(), "no stop argv") {
		t.Fatalf("err %v", err)
	}
}

func TestRunUpLocalOnOpenPort(t *testing.T) {
	isolateHome(t)
	clearTSEnv(t)
	installFakeTailscale(t, minimalServeJSON(), `{}`)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	body := fmt.Sprintf(`
endpoint: tcp:443
services:
  - name: upok
    local: http://127.0.0.1:%d
    unpublished: true
    launch:
      - start: ["true"]
`, port)
	cat, err := catalog.Load(writeCatalog(t, body))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := runUp(ctx, cat, []string{"upok"}, false, false, false); err != nil {
		t.Fatalf("up local: %v", err)
	}
}

func TestRunRestartUnknownService(t *testing.T) {
	isolateHome(t)
	cat, err := catalog.Load(writeCatalog(t, sampleCatalogYAML()))
	if err != nil {
		t.Fatal(err)
	}
	err = runRestart(context.Background(), cat, []string{"ghost"})
	if err == nil {
		t.Fatal("expected restart error")
	}
}

func TestRunStopUnknownService(t *testing.T) {
	cat := sampleFile()
	err := runStop(context.Background(), cat, []string{"ghost"})
	if err == nil || !strings.Contains(err.Error(), "unknown service") {
		t.Fatalf("err %v", err)
	}
}

func TestRunRuntimeRequiresExpand(t *testing.T) {
	cat := sampleFile()
	err := runRuntime(context.Background(), cat, []string{"ghost"})
	if err == nil || !strings.Contains(err.Error(), "unknown service") {
		t.Fatalf("err %v", err)
	}
}

func TestRunHealthUnpublishedLocal(t *testing.T) {
	isolateHome(t)
	clearTSEnv(t)
	installFakeTailscale(t, `{}`, `{}`)
	body := `
endpoint: tcp:443
services:
  - name: loop
    local: http://127.0.0.1:9
    unpublished: true
`
	cat, err := catalog.Load(writeCatalog(t, body))
	if err != nil {
		t.Fatal(err)
	}
	out := captureStdout(t, func() {
		err := runHealth(context.Background(), cat, nil)
		if err == nil {
			t.Fatal("expected unhealthy unpublished bind")
		}
		if !strings.Contains(err.Error(), "unhealthy") {
			t.Fatalf("err %v", err)
		}
	})
	if !strings.Contains(out, "loop") || !strings.Contains(out, "local") {
		t.Fatalf("out %q", out)
	}
}

func TestRunPSUnknown(t *testing.T) {
	cat := sampleFile()
	err := runPS(context.Background(), cat, []string{"nope"})
	if err == nil || !strings.Contains(err.Error(), "unknown service") {
		t.Fatalf("err %v", err)
	}
}

func TestCobraUpLocalUnknown(t *testing.T) {
	isolateHome(t)
	path := writeCatalog(t, sampleCatalogYAML())
	root := newRootCmd()
	root.SetArgs([]string{"-f", path, "up", "--local", "not-a-service"})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "unknown service") {
		t.Fatalf("err %v", err)
	}
}

func TestCobraHealth(t *testing.T) {
	isolateHome(t)
	clearTSEnv(t)
	installFakeTailscale(t, minimalServeJSON(), `{"MagicDNSSuffix":"x.ts.net."}`)
	path := writeCatalog(t, sampleCatalogYAML())
	root := newRootCmd()
	root.SetArgs([]string{"-f", path, "health", "localonly"})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected health failure")
	}
}