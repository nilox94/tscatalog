package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	t.Cleanup(func() { os.Stdout = old })

	var buf bytes.Buffer
	func() {
		defer func() { _ = w.Close() }()
		fn()
	}()
	if _, err := io.Copy(&buf, r); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	t.Cleanup(func() { os.Stderr = old })

	var buf bytes.Buffer
	func() {
		defer func() { _ = w.Close() }()
		fn()
	}()
	if _, err := io.Copy(&buf, r); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func clearTSEnv(t *testing.T) {
	t.Helper()
	t.Setenv("TS_API_KEY", "")
	t.Setenv("TS_OAUTH_CLIENT_ID", "")
	t.Setenv("TS_OAUTH_CLIENT_SECRET", "")
}

func minimalServeJSON() string {
	return `{"Services":{"svc:my-web":{"Endpoints":{"tcp:443":"http://127.0.0.1:8080"}},"svc:api":{"Endpoints":{"tcp:443":"http://127.0.0.1:8081"}}}}`
}

func installFakeTailscale(t *testing.T, serveJSON, statusJSON string) string {
	t.Helper()
	dir := t.TempDir()
	serveFile := filepath.Join(dir, "serve.json")
	statusFile := filepath.Join(dir, "status.json")
	if err := os.WriteFile(serveFile, []byte(serveJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statusFile, []byte(statusJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "tailscale")
	script := fmt.Sprintf(`#!/bin/sh
case "$1" in
serve)
  shift
  if [ "$1" = "get-config" ]; then
    cat %q
    exit 0
  fi
  ;;
status)
  if [ "$2" = "--json" ]; then
    cat %q
    exit 0
  fi
  ;;
esac
echo "fake tailscale: unhandled $*" >&2
exit 1
`, serveFile, statusFile)
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	oldPath := os.Getenv("PATH")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+oldPath)
	return dir
}

func isolateHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
}

func writeCatalog(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "catalog.yaml")
	if err := os.WriteFile(path, []byte(strings.TrimSpace(body)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func sampleCatalogYAML() string {
	return `
endpoint: tcp:443
services:
  - name: web
    vip: my-web
    local: http://127.0.0.1:8080
    requires: [api]
  - name: api
    local: http://127.0.0.1:8081
  - name: helper
    local: http://127.0.0.1:9
    launch:
      - start: ["true"]
        logs: ["sh", "-c", "echo helper-log-line"]
  - name: localonly
    local: http://127.0.0.1:9
    unpublished: true
`
}