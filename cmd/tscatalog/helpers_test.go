package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"tailscale.com/client/tailscale/v2"

	"github.com/nilox94/tscatalog/internal/catalog"
)

func sampleFile() *catalog.File {
	return &catalog.File{
		Endpoint: "tcp:443",
		Services: []catalog.Service{
			{
				Name:        "web",
				DisplayName: "Example web",
				Local:       "http://127.0.0.1:8080",
				Comment:     "UI",
				VIP:         "my-web",
				Requires:    []string{"api"},
			},
			{Name: "api", Local: "http://127.0.0.1:8081"},
			{Name: "localonly", Local: "http://127.0.0.1:9", Unpublished: true, Autostart: true},
		},
	}
}

func TestShortNames(t *testing.T) {
	got := shortNames(sampleFile())
	want := []string{"web", "api", "localonly"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

func TestSelectServicesEmptyIsAll(t *testing.T) {
	cat := sampleFile()
	got, err := selectServices(cat, nil)
	if err != nil || len(got) != 3 {
		t.Fatalf("err %v len %d", err, len(got))
	}
	got, err = selectServices(cat, []string{})
	if err != nil || len(got) != 3 {
		t.Fatalf("empty slice: err %v len %d", err, len(got))
	}
}

func TestSelectServicesUnknown(t *testing.T) {
	_, err := selectServices(sampleFile(), []string{"nope"})
	if err == nil || !strings.Contains(err.Error(), "unknown service") || !strings.Contains(err.Error(), "web") {
		t.Fatalf("err %v", err)
	}
}

func TestSelectServicesByVIP(t *testing.T) {
	got, err := selectServices(sampleFile(), []string{"my-web"})
	if err != nil || len(got) != 1 || got[0].Name != "web" {
		t.Fatalf("got %+v err %v", got, err)
	}
}

func TestCatalogIDsEmpty(t *testing.T) {
	ids, err := catalogIDs(sampleFile(), nil)
	if err != nil || ids != nil {
		t.Fatalf("ids %v err %v", ids, err)
	}
	ids, err = catalogIDs(sampleFile(), []string{"web"})
	if err != nil || len(ids) != 1 || ids[0] != "web" {
		t.Fatalf("ids %v err %v", ids, err)
	}
}

func TestBindOK(t *testing.T) {
	cases := map[string]bool{
		"up": true, "open": true, "200": true,
		"": false, "down": false, "error": false,
	}
	for in, want := range cases {
		if bindOK(in) != want {
			t.Fatalf("%q -> %v want %v", in, bindOK(in), want)
		}
	}
}

func TestField(t *testing.T) {
	var buf bytes.Buffer
	field(&buf, "url", "https://x.example")
	out := buf.String()
	if !strings.Contains(out, "url") || !strings.Contains(out, "https://x.example") {
		t.Fatalf("out %q", out)
	}
}

func TestPrintShowPublishedService(t *testing.T) {
	s := sampleFile().Services[0]
	serve := &catalog.ServeFile{
		Services: map[string]catalog.ServeService{
			"svc:my-web": {Endpoints: map[string]string{"tcp:443": "http://127.0.0.1:8080"}},
		},
	}
	api := tailscale.Service{Name: "svc:my-web", Ports: []string{"tcp:443"}, Tags: []string{"tag:server"}}
	var buf bytes.Buffer
	printShow(context.Background(), &buf, s, "tcp:443", api, serve, "tailnet.ts.net", "approved", nil, nil)
	out := buf.String()
	for _, needle := range []string{
		"web", "svc:my-web", "my-web", "Example web", "UI", "api",
		"https://my-web.tailnet.ts.net", "tcp:443", "ports=tcp:443", "tag:server",
		"tcp:443 → http://127.0.0.1:8080", "approved",
	} {
		if !strings.Contains(out, needle) {
			t.Fatalf("missing %q in:\n%s", needle, out)
		}
	}
}

func TestPrintShowUnpublishedAndMissingAPI(t *testing.T) {
	s := sampleFile().Services[2]
	var buf bytes.Buffer
	printShow(context.Background(), &buf, s, "tcp:443", tailscale.Service{}, nil, "", "local", nil, nil)
	out := buf.String()
	for _, needle := range []string{
		"localonly", "loopback only", "autostart", "login", "(not defined)", "(not mapped)",
	} {
		if !strings.Contains(out, needle) {
			t.Fatalf("missing %q in:\n%s", needle, out)
		}
	}
}

func TestPolicyplan(t *testing.T) {
	acl := &tailscale.ACL{}
	changes := policyplan(sampleFile(), acl)
	if changes == nil {
		t.Fatal("expected policy changes slice")
	}
}

func TestMagicSuffixWithoutTailscale(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if got := magicSuffix(context.Background()); got != "" {
		t.Fatalf("suffix %q want empty without tailscale", got)
	}
}

func TestPublicBaseWithoutSuffix(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if got := publicBase(context.Background(), "web"); got != "" {
		t.Fatalf("base %q", got)
	}
}

func TestPrintURLsPlaceholder(t *testing.T) {
	ctx := context.Background()
	cat := sampleFile()
	noTS := t.TempDir()
	oldPath := os.Getenv("PATH")
	t.Setenv("PATH", noTS)
	t.Cleanup(func() { t.Setenv("PATH", oldPath) })

	out := captureStdout(t, func() { printURLs(ctx, cat) })
	if !strings.Contains(out, "<label>.<tailnet>.ts.net") {
		t.Fatalf("placeholder missing: %q", out)
	}
}

func TestPrintURLsWithSuffix(t *testing.T) {
	ctx := context.Background()
	cat := sampleFile()
	installFakeTailscale(t, minimalServeJSON(), `{"MagicDNSSuffix":"example.ts.net."}`)
	out := captureStdout(t, func() { printURLs(ctx, cat) })
	if !strings.Contains(out, "public URLs") {
		t.Fatalf("header missing: %q", out)
	}
	if !strings.Contains(out, "https://my-web.example.ts.net") || !strings.Contains(out, "https://api.example.ts.net") {
		t.Fatalf("published URLs missing localonly skip: %q", out)
	}
	if strings.Contains(out, "localonly") {
		t.Fatalf("should skip unpublished: %q", out)
	}
}

func TestSnapshotPartialWithoutAPIKey(t *testing.T) {
	clearTSEnv(t)
	installFakeTailscale(t, minimalServeJSON(), `{"MagicDNSSuffix":"x.ts.net."}`)

	have, serve, err := snapshot(context.Background(), true, true)
	if err == nil {
		t.Fatal("expected API error")
	}
	if serve == nil || len(serve.Services) == 0 {
		t.Fatalf("serve cfg missing: %v", serve)
	}
	if len(have) != 0 {
		t.Fatalf("have %v", have)
	}
}