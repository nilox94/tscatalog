package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/syncer"
)

func TestCobraListAndDescribe(t *testing.T) {
	clearTSEnv(t)
	installFakeTailscale(t, minimalServeJSON(), `{"MagicDNSSuffix":"x.ts.net."}`)
	path := writeCatalog(t, sampleCatalogYAML())
	out := captureStdout(t, func() {
		root := newRootCmd()
		root.SetArgs([]string{"-f", path, "list"})
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(out, "web") {
		t.Fatalf("list %q", out)
	}
	out = captureStdout(t, func() {
		root := newRootCmd()
		root.SetArgs([]string{"-f", path, "describe", "api"})
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(out, "api") {
		t.Fatalf("describe %q", out)
	}
}

func TestCobraApplyDryRunMissingKey(t *testing.T) {
	path := writeCatalog(t, sampleCatalogYAML())
	t.Setenv("TS_API_KEY", "")
	root := newRootCmd()
	root.SetArgs([]string{"-f", path, "apply", "--dry-run"})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "TS_API_KEY") {
		t.Fatalf("err %v", err)
	}
}

func TestCobraCatalogLoadErrors(t *testing.T) {
	root := newRootCmd()
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetArgs([]string{"-f", filepath.Join(t.TempDir(), "missing.yaml"), "list"})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "missing.yaml") {
		t.Fatalf("err %v", err)
	}
}

func TestCobraDescribeUnknownService(t *testing.T) {
	path := writeCatalog(t, sampleCatalogYAML())
	root := newRootCmd()
	root.SetArgs([]string{"-f", path, "describe", "ghost"})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "unknown service") {
		t.Fatalf("err %v", err)
	}
}

func TestCobraApplyUnknownService(t *testing.T) {
	path := writeCatalog(t, sampleCatalogYAML())
	root := newRootCmd()
	root.SetArgs([]string{"-f", path, "apply", "ghost"})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "unknown service") {
		t.Fatalf("err %v", err)
	}
}

func TestRunListWithFakeTailscale(t *testing.T) {
	clearTSEnv(t)
	installFakeTailscale(t, minimalServeJSON(), `{"MagicDNSSuffix":"example.ts.net."}`)
	cat, err := catalog.Load(writeCatalog(t, sampleCatalogYAML()))
	if err != nil {
		t.Fatal(err)
	}
	out := captureStdout(t, func() {
		if err := runList(context.Background(), cat); err != nil {
			t.Fatal(err)
		}
	})
	for _, needle := range []string{"SERVICE", "web", "api", "http://127.0.0.1:8080", "https://my-web.example.ts.net"} {
		if !strings.Contains(out, needle) {
			t.Fatalf("missing %q in:\n%s", needle, out)
		}
	}
	note := captureStderr(t, func() {
		cat, _ := catalog.Load(writeCatalog(t, sampleCatalogYAML()))
		_ = runList(context.Background(), cat)
	})
	if note != "" && !strings.Contains(note, "note:") {
		t.Fatalf("stderr %q", note)
	}
}

func TestRunDescribeAllAndFiltered(t *testing.T) {
	clearTSEnv(t)
	installFakeTailscale(t, minimalServeJSON(), `{"MagicDNSSuffix":"lab.ts.net."}`)
	cat, err := catalog.Load(writeCatalog(t, sampleCatalogYAML()))
	if err != nil {
		t.Fatal(err)
	}

	out := captureStdout(t, func() {
		if err := runDescribe(context.Background(), cat, nil); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(out, "web") || !strings.Contains(out, "api") {
		t.Fatalf("describe all:\n%s", out)
	}

	out = captureStdout(t, func() {
		if err := runDescribe(context.Background(), cat, []string{"svc:my-web"}); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(out, "my-web") || strings.Contains(out, "helper") {
		t.Fatalf("filtered:\n%s", out)
	}

	err = runDescribe(context.Background(), cat, []string{"missing"})
	if err == nil || !strings.Contains(err.Error(), "unknown service") {
		t.Fatalf("err %v", err)
	}
}

func TestRunPlanSnapshotRequiresAPI(t *testing.T) {
	installFakeTailscale(t, `{"Services":{}}`, `{"MagicDNSSuffix":"plan.ts.net."}`)
	t.Setenv("TS_API_KEY", "")
	cat, err := catalog.Load(writeCatalog(t, sampleCatalogYAML()))
	if err != nil {
		t.Fatal(err)
	}
	err = runPlan(context.Background(), cat)
	if err == nil || !strings.Contains(err.Error(), "TS_API_KEY") {
		t.Fatalf("err %v", err)
	}
}

func TestRunApplyMissingCredential(t *testing.T) {
	t.Setenv("TS_API_KEY", "")
	cat := sampleFile()
	err := runApply(context.Background(), cat, syncer.Options{DryRun: true, Host: true})
	if err == nil || !strings.Contains(err.Error(), "TS_API_KEY") {
		t.Fatalf("err %v", err)
	}
}

func TestRunAutostartNoServices(t *testing.T) {
	cat := &catalog.File{
		Endpoint: "tcp:443",
		Services: []catalog.Service{{Name: "x", Local: "http://127.0.0.1:9"}},
	}
	msg := captureStderr(t, func() {
		if err := runAutostart(context.Background(), cat); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(msg, "no services with autostart") {
		t.Fatalf("msg %q", msg)
	}
}

func TestRunAutostartInstallUnsupportedOrRefused(t *testing.T) {
	err := runAutostartInstall("/tmp/catalog.yaml")
	if err == nil {
		t.Fatal("expected install error on non-installed binary or non-darwin")
	}
}

func TestRunLogsValidation(t *testing.T) {
	root := newRootCmd()
	cat, err := catalog.Load(writeCatalog(t, sampleCatalogYAML()))
	if err != nil {
		t.Fatal(err)
	}
	if err := runLogs(root, cat, nil, 100, false); err == nil || !strings.Contains(err.Error(), "needs a catalog service") {
		t.Fatalf("err %v", err)
	}
	if err := runLogs(root, cat, []string{"ghost"}, 100, false); err == nil || !strings.Contains(err.Error(), "unknown service") {
		t.Fatalf("err %v", err)
	}
}

func TestCobraPSAndLogs(t *testing.T) {
	isolateHome(t)
	installFakeTailscale(t, minimalServeJSON(), `{}`)
	path := writeCatalog(t, sampleCatalogYAML())

	psOut := captureStdout(t, func() {
		root := newRootCmd()
		root.SetArgs([]string{"-f", path, "ps", "helper"})
		if err := root.Execute(); err != nil {
			t.Fatalf("ps: %v", err)
		}
	})
	if !strings.Contains(psOut, "helper") {
		t.Fatalf("ps out %q", psOut)
	}

	logsOut := captureStdout(t, func() {
		root := newRootCmd()
		root.SetArgs([]string{"-f", path, "logs", "helper", "--tail", "-1"})
		if err := root.Execute(); err != nil {
			t.Fatalf("logs: %v", err)
		}
	})
	if !strings.Contains(logsOut, "helper-log-line") {
		t.Fatalf("logs out %q", logsOut)
	}
}