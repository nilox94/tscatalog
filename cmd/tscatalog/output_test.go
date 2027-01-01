package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"tailscale.com/client/tailscale/v2"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/lifecycle"
	"github.com/nilox94/tscatalog/internal/style"
	"github.com/nilox94/tscatalog/internal/syncer"
)

func TestPSPrintsWarningsBeforeLaunchTable(t *testing.T) {
	cat := &catalog.File{
		Endpoint: "tcp:443",
		Services: []catalog.Service{{
			Name:  "ext",
			Local: "http://127.0.0.1:9",
			Launch: catalog.Launch{{
				Start: []string{"true"},
			}},
		}},
	}
	rows := []lifecycle.LaunchStatus{{
		Service: "ext",
		ID:      "ext.0",
		Shape:   lifecycle.ShapeProcess,
		State:   lifecycle.LaunchRunning,
		PID:     42,
		Detail:  "ok",
	}}
	lc := &fakeLC{statusByService: map[string][]lifecycle.LaunchStatus{"ext": rows}}
	a, out, _ := testApp(t, lc, &fakeTN{})
	if err := a.RunPS(context.Background(), cat, []string{"ext"}); err != nil {
		t.Fatal(err)
	}
	wantPrefix := "ext: no status command; ps cannot tell if it is running\n" +
		"ext: no logs command\n"
	wantTable := lifecycle.FormatPS(rows)
	got := out.String()
	if !strings.HasPrefix(got, wantPrefix) {
		t.Fatalf("warnings first\ngot:\n%q\nwant prefix:\n%q", got, wantPrefix)
	}
	if !strings.HasSuffix(got, wantTable) {
		t.Fatalf("table suffix\ngot:\n%q\nwant suffix:\n%q", got, wantTable)
	}
}

func TestPSIncludesComposeDialGoneRow(t *testing.T) {
	rows := []lifecycle.LaunchStatus{{
		Service: "stack",
		ID:      "stack.0",
		Shape:   lifecycle.ShapeContainer,
		State:   lifecycle.LaunchGone,
		Detail:  "dial tcp: connection refused",
	}}
	cat := &catalog.File{
		Endpoint: "tcp:443",
		Services: []catalog.Service{{Name: "stack", Local: "http://127.0.0.1:9"}},
	}
	lc := &fakeLC{statusByService: map[string][]lifecycle.LaunchStatus{"stack": rows}}
	a, out, _ := testApp(t, lc, &fakeTN{})
	if err := a.RunPS(context.Background(), cat, nil); err != nil {
		t.Fatal(err)
	}
	if out.String() != lifecycle.FormatPS(rows) {
		t.Fatalf("ps %q", out.String())
	}
}

func TestListShowsDashWhenServiceHasNoAPIPorts(t *testing.T) {
	tn := &fakeTN{
		api: []tailscale.Service{{Name: "svc:api", Ports: []string{}}},
	}
	a, out, _ := testApp(t, &fakeLC{}, tn)
	if err := a.RunList(context.Background(), catalogLiteral()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "api") || strings.Contains(out.String(), "svc:api") {
		t.Fatalf("list %q", out.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	for _, line := range lines {
		if strings.Contains(line, "api") && strings.Contains(line, "tcp:") {
			t.Fatalf("empty ports should show dash, got %q", line)
		}
	}
}

func TestListExactRowsWithAndWithoutTailnet(t *testing.T) {
	cat := catalogLiteral()
	ctx := context.Background()

	tnOff := &fakeTN{snapshotErr: errors.New("offline")}
	a0, out0, _ := testApp(t, &fakeLC{}, tnOff)
	if err := a0.RunList(ctx, cat); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"web", "api", "localonly"} {
		if !strings.Contains(out0.String(), name) {
			t.Fatalf("missing %s in %q", name, out0.String())
		}
	}
	if strings.Contains(out0.String(), "example.ts.net") {
		t.Fatal("suffix without MagicDNS")
	}

	tnOn := &fakeTN{
		suffix: "example.ts.net",
		api:    []tailscale.Service{{Name: "svc:my-web", Ports: []string{"tcp:443", "tcp:80"}}},
		serve: &catalog.ServeFile{Services: map[string]catalog.ServeService{
			"svc:my-web": {Endpoints: map[string]string{"tcp:443": "http://127.0.0.1:8080"}},
			"svc:api":    {Endpoints: map[string]string{"tcp:8080": "http://127.0.0.1:8081"}},
		}},
	}
	a1, out1, _ := testApp(t, &fakeLC{}, tnOn)
	if err := a1.RunList(ctx, cat); err != nil {
		t.Fatal(err)
	}
	got := out1.String()
	if !strings.Contains(got, "tcp:443,tcp:80") {
		t.Fatalf("api ports %q", got)
	}
	if !strings.Contains(got, "https://my-web.example.ts.net") {
		t.Fatalf("url %q", got)
	}
	if !strings.Contains(got, "tcp:8080→http://127.0.0.1:8081") {
		t.Fatalf("fallback serve %q", got)
	}
}

func TestDescribeSingleServiceHasNoLeadingBlankLine(t *testing.T) {
	a, out, _ := testApp(t, &fakeLC{}, &fakeTN{})
	if err := a.RunDescribe(context.Background(), catalogLiteral(), []string{"api"}); err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(out.String(), "\n") {
		t.Fatalf("leading blank: %q", out.String())
	}
}

func TestDescribeWithNoNameFilterShowsEveryService(t *testing.T) {
	a, out, _ := testApp(t, &fakeLC{}, &fakeTN{})
	if err := a.RunDescribe(context.Background(), catalogLiteral(), nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"web", "api", "localonly"} {
		if !strings.Contains(out.String(), name) {
			t.Fatalf("missing %s in %q", name, out.String())
		}
	}
}

func TestDescribeAPIWithAddrsOmitsAddrsClauseWhenEmpty(t *testing.T) {
	var buf bytes.Buffer
	printShow(&buf, catalog.Service{Name: "s", Local: "http://127.0.0.1:1"},
		"tcp:443", tailscale.Service{Name: "svc:s", Ports: []string{"tcp:1"}}, nil, "", "", nil)
	if strings.Contains(buf.String(), "addrs=") {
		t.Fatalf("expected ports only: %q", buf.String())
	}
}

func TestDescribeAPIWithAddrsPrintsAddrs(t *testing.T) {
	var buf bytes.Buffer
	printShow(&buf, catalog.Service{Name: "s", Local: "http://127.0.0.1:1"},
		"tcp:443", tailscale.Service{Name: "svc:s", Ports: []string{"tcp:1"}, Addrs: []string{"1.2.3.4"}}, nil, "", "", nil)
	if !strings.Contains(buf.String(), "addrs=1.2.3.4") {
		t.Fatalf("addrs missing: %q", buf.String())
	}
}

func TestDescribeExactPublishedService(t *testing.T) {
	svc := catalog.Service{
		Name:        "web",
		VIP:         "my-web",
		DisplayName: "Example",
		Comment:     "note",
		Local:       "http://127.0.0.1:8080",
		Requires:    []string{"api"},
	}
	launch := []lifecycle.LaunchStatus{{
		Service: "web",
		ID:      "web.0",
		Shape:   lifecycle.ShapeProcess,
		State:   lifecycle.LaunchRunning,
		PID:     9,
		Command: "sleep",
	}}
	var buf bytes.Buffer
	api := tailscale.Service{Name: "svc:my-web", Ports: []string{"tcp:443"}, Tags: []string{"tag:app"}}
	serve := &catalog.ServeFile{Services: map[string]catalog.ServeService{
		"svc:my-web": {Endpoints: map[string]string{"tcp:443": "http://127.0.0.1:8080"}},
	}}
	printShow(style.Writer(&buf), svc, "tcp:443", api, serve, "lab.ts.net", "approved", launch)
	got := buf.String()
	for _, needle := range []string{
		"web", "svc:my-web", "my-web", "Example", "note", "api",
		"https://my-web.lab.ts.net", "ports=tcp:443", "tag:app",
		"tcp:443 → http://127.0.0.1:8080", "approved",
		"KIND", "web.0", "sleep",
	} {
		if !strings.Contains(got, needle) {
			t.Fatalf("missing %q in:\n%s", needle, got)
		}
	}
}

func TestDescribeServeUsesSortedEndpointsWhenPrimaryMissing(t *testing.T) {
	var buf bytes.Buffer
	svc := catalog.Service{Name: "x", Local: "http://127.0.0.1:1"}
	serve := &catalog.ServeFile{Services: map[string]catalog.ServeService{
		"svc:x": {Endpoints: map[string]string{"tcp:80": "http://a", "tcp:443": "http://b"}},
	}}
	printShow(&buf, svc, "tcp:999", tailscale.Service{}, serve, "", "", nil)
	got := buf.String()
	want := "tcp:443 → http://b; tcp:80 → http://a"
	if !strings.Contains(got, want) {
		t.Fatalf("serve order %q want %q", got, want)
	}
}

func TestDescribeOmitsOptionalFieldsWhenUnset(t *testing.T) {
	var buf bytes.Buffer
	svc := catalog.Service{Name: "plain", Local: "http://127.0.0.1:1"}
	printShow(&buf, svc, "tcp:443", tailscale.Service{}, nil, "", "", nil)
	got := buf.String()
	for _, forbidden := range []string{"vip", "display", "comment", "requires", "loopback only", "autostart", "tags"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("unexpected field %q in %q", forbidden, got)
		}
	}
	if !strings.Contains(got, "(not defined)") || !strings.Contains(got, "(not mapped)") {
		t.Fatalf("missing api/serve placeholders: %q", got)
	}
}

func TestDescribeUnpublishedAutostartAndBlankBetweenServices(t *testing.T) {
	cat := catalogLiteral()
	lc := &fakeLC{}
	tn := &fakeTN{suffix: "t.ts.net", approval: map[string]string{"svc:my-web": "ok"}}
	a, out, _ := testApp(t, lc, tn)
	if err := a.RunDescribe(context.Background(), cat, []string{"localonly", "web"}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.Contains(got, "loopback only (unpublished)") || !strings.Contains(got, "autostart") {
		t.Fatalf("unpublished fields %q", got)
	}
	if !strings.Contains(got, "\n\nlocalonly") && !strings.Contains(got, "localonly\n\n") {
		// blank line between blocks: second service starts after blank
		parts := strings.Split(got, "\n\n")
		if len(parts) < 2 {
			t.Fatalf("blank separator missing: %q", got)
		}
	}
}

func TestApplyPrintsPublicURLsWhenNotDryRun(t *testing.T) {
	tn := &fakeTN{suffix: "ex.ts.net"}
	a, out, _ := testApp(t, &fakeLC{}, tn)
	if err := a.RunApply(context.Background(), catalogLiteral(), syncer.Options{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "public URLs") || !strings.Contains(out.String(), "https://my-web.ex.ts.net") {
		t.Fatalf("urls %q", out.String())
	}
}

func TestHealthPublishedPassesMagicDNSBaseToProbe(t *testing.T) {
	lc := &fakeLC{}
	tn := &fakeTN{suffix: "probe.ts.net", hostSummary: "approved"}
	a, _, _ := testApp(t, lc, tn)
	_ = a.RunHealth(context.Background(), catalogLiteral(), []string{"api"})
	if len(lc.probePublic) != 1 || lc.probePublic[0] != "https://api.probe.ts.net" {
		t.Fatalf("public bases %v", lc.probePublic)
	}
}

func TestHealthPublishedHostStaysDashWhenApprovalUnavailable(t *testing.T) {
	tn := &fakeTN{suffix: "x.ts.net", approvalErr: map[string]bool{"svc:api": true}}
	a, out, _ := testApp(t, &fakeLC{}, tn)
	_ = a.RunHealth(context.Background(), catalogLiteral(), []string{"api"})
	if !strings.Contains(out.String(), "api") || strings.Contains(out.String(), "approved") {
		t.Fatalf("host column should stay dash: %q", out.String())
	}
}

func TestPlanPrintsPlaceholderURLsWhenNoSuffix(t *testing.T) {
	a, out, _ := testApp(t, &fakeLC{}, &fakeTN{})
	if err := a.RunPlan(context.Background(), catalogLiteral()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "public: https://<label>.<tailnet>.ts.net") {
		t.Fatalf("plan footer %q", out.String())
	}
}

func TestCatalogIDsResolvesVIPLabel(t *testing.T) {
	ids, err := catalogIDs(catalogLiteral(), []string{"my-web"})
	if err != nil || len(ids) != 1 || ids[0] != "web" {
		t.Fatalf("ids %v err %v", ids, err)
	}
}

func TestCatalogIDsNilWhenNoNames(t *testing.T) {
	ids, err := catalogIDs(catalogLiteral(), nil)
	if err != nil || ids != nil {
		t.Fatalf("ids %v err %v", ids, err)
	}
}

func TestDescribeUnknownNameBeforeSnapshot(t *testing.T) {
	a, _, _ := testApp(t, &fakeLC{}, &fakeTN{snapshotErr: errors.New("should not fetch")})
	err := a.RunDescribe(context.Background(), catalogLiteral(), []string{"nope"})
	if err == nil || !strings.Contains(err.Error(), "unknown service") {
		t.Fatalf("err %v", err)
	}
}

func TestDescribePrintsOverlayNoteOnSnapshotError(t *testing.T) {
	a, _, errw := testApp(t, &fakeLC{}, &fakeTN{snapshotErr: errors.New("live down")})
	if err := a.RunDescribe(context.Background(), catalogLiteral(), []string{"api"}); err != nil {
		t.Fatal(err)
	}
	if errw.String() != "note: live overlay unavailable: live down\n" {
		t.Fatalf("note %q", errw.String())
	}
}

func TestSelectServicesEmptyReturnsAllServices(t *testing.T) {
	got, err := selectServices(catalogLiteral(), nil)
	if err != nil || len(got) != 3 {
		t.Fatalf("len %d err %v", len(got), err)
	}
}

func TestRestartSuccessfulRepublishPrintsURLs(t *testing.T) {
	tn := &fakeTN{suffix: "r.ts.net"}
	lc := &fakeLC{}
	a, out, _ := testApp(t, lc, tn)
	if err := a.RunRestart(context.Background(), catalogLiteral(), []string{"web"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "https://my-web.r.ts.net") {
		t.Fatalf("restart urls %q", out.String())
	}
}
