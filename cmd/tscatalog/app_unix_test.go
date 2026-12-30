//go:build unix

package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/lifecycle"
	"github.com/nilox94/tscatalog/internal/style"
)

func TestPSAndLogsWithRealManager(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	path := writeCatalogFile(t, sampleCatalogYAML())
	cat, err := catalog.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	mgr := lifecycle.NewManager()
	tn := &fakeTN{}
	var out bytes.Buffer
	a := &App{
		Out: &out, Errw: &out, W: style.Writer(&out),
		LC: lifecycleLive{mgr}, TN: tn,
		Local: mgr, Pub: tn,
	}
	if err := a.RunPS(context.Background(), cat, []string{"helper"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "helper") {
		t.Fatalf("ps %q", out.String())
	}
	out = bytes.Buffer{}
	if err := a.RunLogs(context.Background(), cat, []string{"helper"}, -1, false, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "helper-log-line") {
		t.Fatalf("logs %q", out.String())
	}
}
