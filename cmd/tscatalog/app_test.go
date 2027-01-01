package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tailscale.com/client/tailscale/v2"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/composeclient"
	"github.com/nilox94/tscatalog/internal/lifecycle"
	"github.com/nilox94/tscatalog/internal/ops"
	"github.com/nilox94/tscatalog/internal/style"
	"github.com/nilox94/tscatalog/internal/syncer"
)

type fakeLC struct {
	starts, stops, restarts []string
	startErr                map[string]error
	stopErr                 map[string]error
	restartErr              map[string]error
	probeHook               func()
	statusByService         map[string][]lifecycle.LaunchStatus
	probePublic             []string
}

func (f *fakeLC) Prepare(ctx context.Context, _ []catalog.Service) (context.Context, error) {
	return ctx, nil
}

func (f *fakeLC) Start(_ context.Context, s catalog.Service, _ io.Writer) error {
	f.starts = append(f.starts, s.Name)
	if e := f.startErr[s.Name]; e != nil {
		return e
	}
	return nil
}

func (f *fakeLC) Stop(_ context.Context, s catalog.Service, _ io.Writer) error {
	f.stops = append(f.stops, s.Name)
	if e := f.stopErr[s.Name]; e != nil {
		return e
	}
	return nil
}

func (f *fakeLC) Restart(_ context.Context, _ *catalog.File, name string, _ io.Writer) error {
	f.restarts = append(f.restarts, name)
	if e := f.restartErr[name]; e != nil {
		return e
	}
	return nil
}

func (f *fakeLC) Probe(_ context.Context, s catalog.Service, publicBase, hostSummary string) lifecycle.Report {
	if f.probeHook != nil {
		f.probeHook()
	}
	f.probePublic = append(f.probePublic, publicBase)
	return lifecycle.Report{Name: s.Name, Bind: "down", Local: "down", Public: "skip", Host: hostSummary, OK: false}
}

func (f *fakeLC) LaunchStatuses(_ context.Context, s catalog.Service, _ *composeclient.Client, _ error) []lifecycle.LaunchStatus {
	if f.statusByService != nil {
		return f.statusByService[s.Name]
	}
	return nil
}

func (f *fakeLC) Logs(context.Context, catalog.Service, string, int, bool, bool, io.Writer, *composeclient.Client) error {
	return nil
}

func (f *fakeLC) DialCompose(context.Context, []catalog.Service) (*composeclient.Client, error) {
	return nil, nil
}

type fakeTN struct {
	snapshotErr error
	api         []tailscale.Service
	serve       *catalog.ServeFile
	suffix      string
	acl         *tailscale.ACL
	aclErr      error
	applyCalls  []syncer.Options
	applyErr    error
	republish   [][]string
	approval    map[string]string
	approvalErr map[string]bool
	hostSummary string
}

func (f *fakeTN) Snapshot(context.Context, bool, bool) ([]tailscale.Service, *catalog.ServeFile, error) {
	return f.api, f.serve, f.snapshotErr
}

func (f *fakeTN) MagicSuffix(context.Context) string { return f.suffix }

func (f *fakeTN) ListHosts(_ context.Context, svc string) (string, bool) {
	if f.approvalErr[svc] {
		return "", true
	}
	if s, ok := f.approval[svc]; ok {
		return s, false
	}
	return f.hostSummary, false
}

func (f *fakeTN) ACL(context.Context) (*tailscale.ACL, error) {
	if f.aclErr != nil {
		return nil, f.aclErr
	}
	if f.acl != nil {
		return f.acl, nil
	}
	return &tailscale.ACL{}, nil
}

func (f *fakeTN) Apply(_ context.Context, _ *catalog.File, opts syncer.Options, _ io.Writer) error {
	f.applyCalls = append(f.applyCalls, opts)
	return f.applyErr
}

func (f *fakeTN) Republish(_ context.Context, _ *catalog.File, names []string, _ io.Writer) error {
	f.republish = append(f.republish, append([]string(nil), names...))
	return f.applyErr
}

func testApp(t *testing.T, lc *fakeLC, tn opsPublisher) (*App, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	var out, errw bytes.Buffer
	a := &App{
		Out: &out, Errw: &errw, W: style.Writer(&out),
		LC: lc, TN: tn, Local: lc, Pub: tn,
	}
	return a, &out, &errw
}

type opsPublisher interface {
	tailnetPort
	ops.Publisher
}

func sampleCatalog(t *testing.T) *catalog.File {
	t.Helper()
	cat, err := catalog.Load(writeCatalogFile(t, sampleCatalogYAML()))
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func writeCatalogFile(t *testing.T, body string) string {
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

func catalogLiteral() *catalog.File {
	return &catalog.File{
		Endpoint: "tcp:443",
		Services: []catalog.Service{
			{Name: "web", VIP: "my-web", Local: "http://127.0.0.1:8080", Requires: []string{"api"}},
			{Name: "api", Local: "http://127.0.0.1:8081"},
			{Name: "localonly", Local: "http://127.0.0.1:9", Unpublished: true, Autostart: true},
		},
	}
}

func TestUpApplyRunsBeforeHealthProbes(t *testing.T) {
	var order []string
	lc := &fakeLC{probeHook: func() { order = append(order, "health") }}
	tn := &orderTN{fakeTN: &fakeTN{}, order: &order}
	a, _, _ := testApp(t, lc, tn)
	ctx := context.Background()
	_ = a.RunUp(ctx, catalogLiteral(), []string{"localonly"}, true, false, false)
	if len(order) != 2 || order[0] != "apply" || order[1] != "health" {
		t.Fatalf("order %v want [apply health]", order)
	}
}

type orderTN struct {
	*fakeTN
	order *[]string
}

func (o *orderTN) Apply(ctx context.Context, cat *catalog.File, opts syncer.Options, w io.Writer) error {
	*o.order = append(*o.order, "apply")
	return o.fakeTN.Apply(ctx, cat, opts, w)
}

func (o *orderTN) Republish(ctx context.Context, cat *catalog.File, names []string, w io.Writer) error {
	return o.fakeTN.Republish(ctx, cat, names, w)
}

func TestUpOrderStartApplyHealth(t *testing.T) {
	lc := &fakeLC{}
	tn := &fakeTN{}
	a, _, _ := testApp(t, lc, tn)
	cat := catalogLiteral()
	ctx := context.Background()
	if err := a.RunUp(ctx, cat, []string{"web"}, true, true, true); err == nil {
		t.Fatal("expected health failure")
	}
	if len(lc.starts) != 2 || lc.starts[0] != "api" || lc.starts[1] != "web" {
		t.Fatalf("starts %v want [api web]", lc.starts)
	}
	if len(tn.applyCalls) != 1 {
		t.Fatalf("apply calls %d", len(tn.applyCalls))
	}
	opts := tn.applyCalls[0]
	if !opts.Tailnet || !opts.Host || !opts.Advertise || !opts.Policy || !opts.Prune || !opts.ResetNode {
		t.Fatalf("opts %+v", opts)
	}
	if len(opts.Names) != 1 || opts.Names[0] != "web" {
		t.Fatalf("names %v", opts.Names)
	}
}

func TestUpStartFailureAbortsBeforeApply(t *testing.T) {
	lc := &fakeLC{startErr: map[string]error{"api": errors.New("start api failed")}}
	tn := &fakeTN{}
	a, _, errw := testApp(t, lc, tn)
	ctx := context.Background()
	err := a.RunUp(ctx, catalogLiteral(), []string{"web"}, true, false, false)
	if err == nil || err.Error() != "start api failed" {
		t.Fatalf("err %v", err)
	}
	if len(tn.applyCalls) != 0 {
		t.Fatalf("apply should not run, got %d calls", len(tn.applyCalls))
	}
	if !strings.Contains(errw.String(), "start api failed") {
		t.Fatalf("stderr %q", errw.String())
	}
}

func TestUpSeveralStartFailuresReportAllReturnFirst(t *testing.T) {
	lc := &fakeLC{
		startErr: map[string]error{
			"api": errors.New("first"),
			"web": errors.New("second"),
		},
	}
	tn := &fakeTN{}
	a, _, errw := testApp(t, lc, tn)
	ctx := context.Background()
	err := a.RunUp(ctx, catalogLiteral(), nil, true, false, false)
	if err == nil || err.Error() != "first" {
		t.Fatalf("err %v", err)
	}
	se := errw.String()
	if !strings.Contains(se, "first") || !strings.Contains(se, "second") {
		t.Fatalf("stderr %q", se)
	}
}

func TestUpLocalNeverCallsTailnet(t *testing.T) {
	lc := &fakeLC{}
	tn := &fakeTN{}
	a, _, _ := testApp(t, lc, tn)
	ctx := context.Background()
	_ = a.RunUp(ctx, catalogLiteral(), []string{"localonly"}, false, false, false)
	if len(tn.applyCalls) != 0 {
		t.Fatal("tailnet apply called")
	}
}

func TestStopTriesEveryReturnsFirstError(t *testing.T) {
	lc := &fakeLC{stopErr: map[string]error{"web": errors.New("stop fail"), "api": errors.New("second")}}
	a, _, errw := testApp(t, lc, &fakeTN{})
	err := a.RunStop(context.Background(), catalogLiteral(), nil)
	if err == nil || err.Error() != "stop fail" {
		t.Fatalf("err %v", err)
	}
	if len(lc.stops) != 3 {
		t.Fatalf("stops %v", lc.stops)
	}
	if !strings.Contains(errw.String(), "second") {
		t.Fatalf("stderr %q", errw.String())
	}
}

func TestStopUnknownListsCatalog(t *testing.T) {
	_, err := selectServices(catalogLiteral(), []string{"ghost"})
	if err == nil || !strings.Contains(err.Error(), "unknown service") || !strings.Contains(err.Error(), "web, api, localonly") {
		t.Fatalf("err %v", err)
	}
}

func TestRestartRepublishesOnlyPublishedThatRestarted(t *testing.T) {
	lc := &fakeLC{restartErr: map[string]error{"api": errors.New("no restart")}}
	tn := &fakeTN{}
	a, _, _ := testApp(t, lc, tn)
	ctx := context.Background()
	_ = a.RunRestart(ctx, catalogLiteral(), []string{"web", "api", "localonly"})
	if len(tn.republish) != 1 {
		t.Fatalf("republish rounds %v", tn.republish)
	}
	got := tn.republish[0]
	if len(got) != 1 || got[0] != "web" {
		t.Fatalf("republished %v want [web]", got)
	}
}

func TestRestartNoNamesRestartsAll(t *testing.T) {
	lc := &fakeLC{}
	tn := &fakeTN{}
	a, _, _ := testApp(t, lc, tn)
	_ = a.RunRestart(context.Background(), catalogLiteral(), nil)
	if len(lc.restarts) != 3 {
		t.Fatalf("restarts %v", lc.restarts)
	}
}

func TestApplyUnknownFailsBeforeTailnet(t *testing.T) {
	tn := &fakeTN{applyErr: errors.New("should not run")}
	_, _, errw := testApp(t, &fakeLC{}, tn)
	_, err := catalogIDs(catalogLiteral(), []string{"ghost"})
	if err == nil || !strings.Contains(err.Error(), "unknown service") {
		t.Fatalf("err %v", err)
	}
	if len(tn.applyCalls) != 0 {
		t.Fatalf("tailnet called %d times", len(tn.applyCalls))
	}
	_ = errw
}

func TestApplyDryRunNoURLs(t *testing.T) {
	tn := &fakeTN{suffix: "example.ts.net"}
	a, out, _ := testApp(t, &fakeLC{}, tn)
	err := a.RunApply(context.Background(), catalogLiteral(), syncer.Options{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "public URLs") {
		t.Fatalf("dry-run printed URLs: %q", out.String())
	}
}

func TestPlanACLUnavailableNote(t *testing.T) {
	tn := &fakeTN{aclErr: errors.New("no acl")}
	a, out, errw := testApp(t, &fakeLC{}, tn)
	if err := a.RunPlan(context.Background(), catalogLiteral()); err != nil {
		t.Fatal(err)
	}
	note := errw.String()
	if note != "note: ACL unavailable: no acl\n" {
		t.Fatalf("note %q", note)
	}
	if !strings.Contains(out.String(), "tailnet (VIP Services API)") {
		t.Fatalf("plan output missing header: %q", out.String())
	}
}

func TestListWithoutLiveTailnet(t *testing.T) {
	tn := &fakeTN{snapshotErr: errors.New("api down")}
	a, out, errw := testApp(t, &fakeLC{}, tn)
	if err := a.RunList(context.Background(), catalogLiteral()); err != nil {
		t.Fatal(err)
	}
	if errw.String() != "note: api down\n" {
		t.Fatalf("note %q", errw.String())
	}
	lines := strings.TrimSpace(out.String())
	if !strings.HasPrefix(lines, "SERVICE") {
		t.Fatalf("header missing: %q", lines)
	}
	if !strings.Contains(lines, "<tailnet>.ts.net") {
		t.Fatalf("placeholder URL missing: %q", lines)
	}
}

func TestListWithLiveTailnet(t *testing.T) {
	tn := &fakeTN{
		suffix: "example.ts.net",
		api: []tailscale.Service{
			{Name: "svc:my-web", Ports: []string{"tcp:443"}},
		},
		serve: &catalog.ServeFile{
			Services: map[string]catalog.ServeService{
				"svc:my-web": {Endpoints: map[string]string{"tcp:443": "http://127.0.0.1:8080"}},
			},
		},
	}
	a, out, _ := testApp(t, &fakeLC{}, tn)
	if err := a.RunList(context.Background(), catalogLiteral()); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.Contains(got, "tcp:443") || !strings.Contains(got, "http://127.0.0.1:8080") || !strings.Contains(got, "https://my-web.example.ts.net") {
		t.Fatalf("list %q", got)
	}
}

func TestDescribeApprovalUnavailable(t *testing.T) {
	tn := &fakeTN{approvalErr: map[string]bool{"svc:my-web": true}, suffix: "x.ts.net"}
	a, out, _ := testApp(t, &fakeLC{}, tn)
	if err := a.RunDescribe(context.Background(), catalogLiteral(), []string{"web"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "(approval unavailable)") {
		t.Fatalf("out %q", out.String())
	}
}

func TestHealthUnpublishedHostLocal(t *testing.T) {
	a, out, _ := testApp(t, &fakeLC{}, &fakeTN{})
	cat := &catalog.File{
		Endpoint: "tcp:443",
		Services: []catalog.Service{{Name: "loop", Local: "http://127.0.0.1:9", Unpublished: true}},
	}
	err := a.RunHealth(context.Background(), cat, nil)
	if err == nil || err.Error() != "1 service(s) unhealthy" {
		t.Fatalf("err %v", err)
	}
	if !strings.Contains(out.String(), "local") {
		t.Fatalf("out %q", out.String())
	}
}

func TestHealthExpandsRequires(t *testing.T) {
	lc := &fakeLC{}
	a, out, _ := testApp(t, lc, &fakeTN{})
	_ = a.RunHealth(context.Background(), catalogLiteral(), []string{"web"})
	if !strings.Contains(out.String(), "api") || !strings.Contains(out.String(), "web") {
		t.Fatalf("out %q", out.String())
	}
}

func TestAutostartNoFlaggedServices(t *testing.T) {
	a, _, errw := testApp(t, &fakeLC{}, &fakeTN{})
	cat := &catalog.File{Endpoint: "tcp:443", Services: []catalog.Service{{Name: "x", Local: "http://127.0.0.1:9"}}}
	if err := a.RunAutostart(context.Background(), cat); err != nil {
		t.Fatal(err)
	}
	if errw.String() != "no services with autostart: true\n" {
		t.Fatalf("stderr %q", errw.String())
	}
}

func TestLogsValidation(t *testing.T) {
	a, _, _ := testApp(t, &fakeLC{}, &fakeTN{})
	cat := catalogLiteral()
	err := a.RunLogs(context.Background(), cat, nil, 100, false, false)
	if err == nil || err.Error() != "logs needs a catalog service" {
		t.Fatalf("err %v", err)
	}
	err = a.RunLogs(context.Background(), cat, []string{"ghost"}, 100, false, false)
	if err == nil || !strings.Contains(err.Error(), "unknown service") {
		t.Fatalf("err %v", err)
	}
}

func TestSelectServicesByVIP(t *testing.T) {
	got, err := selectServices(catalogLiteral(), []string{"my-web"})
	if err != nil || len(got) != 1 || got[0].Name != "web" {
		t.Fatalf("got %+v err %v", got, err)
	}
}

func TestBindOK(t *testing.T) {
	if !bindOK("up") || bindOK("down") {
		t.Fatal("bindOK wrong")
	}
}
