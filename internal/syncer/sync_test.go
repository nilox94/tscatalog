package syncer

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"tailscale.com/client/tailscale/v2"

	"github.com/nilox94/tscatalog/internal/catalog"
)

func sampleCatalog() *catalog.File {
	return &catalog.File{
		Endpoint: "tcp:443",
		Services: []catalog.Service{
			{Name: "web", DisplayName: "Example web UI", Local: "http://127.0.0.1:8080"},
			{Name: "api", Local: "http://127.0.0.1:8081"},
		},
	}
}

func TestApplyConfiguredHostOnlyRequiresCredential(t *testing.T) {
	t.Setenv("TS_API_KEY", "")
	t.Setenv("TS_OAUTH_CLIENT_ID", "")
	t.Setenv("TS_OAUTH_CLIENT_SECRET", "")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := ApplyConfigured(ctx, sampleCatalog(), Options{Host: true, DryRun: true}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "set TS_API_KEY (or OAuth client id/secret)") {
		t.Fatalf("err %v", err)
	}
}

func TestComputePlanCreate(t *testing.T) {
	want := sampleCatalog()
	p := ComputePlan(want, nil, nil)
	if !p.NeedsApply() {
		t.Fatal("expected apply")
	}
	if p.Tailnet[0].Action != "create" || p.Tailnet[1].Action != "create" {
		t.Fatalf("%+v", p.Tailnet)
	}
	if p.Host[0].Action != "create" {
		t.Fatalf("%+v", p.Host)
	}
}

func TestComputePlanDetectsPortMismatch(t *testing.T) {
	want := sampleCatalog()
	have := []tailscale.Service{{
		Name:  "svc:web",
		Ports: []string{"tcp:8080"},
	}}
	p := ComputePlan(want, have, nil)
	if p.Tailnet[0].Action != "update" {
		t.Fatalf("want update, got %+v", p.Tailnet[0])
	}
}

func TestComputePlanMissingHostTagIsUpdate(t *testing.T) {
	want := sampleCatalog()
	want.Access.AutoApproveHost = "tag:server"
	have := []tailscale.Service{
		{Name: "svc:web", Ports: []string{"tcp:443"}},
		{Name: "svc:api", Ports: []string{"tcp:443"}, Tags: []string{"tag:server"}},
	}
	p := ComputePlan(want, have, want.ServeConfig())
	if p.Tailnet[0].Action != "update" {
		t.Fatalf("missing service tag should PUT: %+v", p.Tailnet[0])
	}
	if p.Tailnet[1].Action != "unchanged" {
		t.Fatalf("tagged service should stay: %+v", p.Tailnet[1])
	}
}

func TestComputePlanCommentOnlyIsUnchanged(t *testing.T) {
	want := sampleCatalog()
	want.Services[0].Comment = "example UI"
	have := []tailscale.Service{
		{Name: "svc:web", Comment: "", Ports: []string{"tcp:443"}, Tags: []string{"tag:server"}},
		{Name: "svc:api", Ports: []string{"tcp:443"}},
	}
	p := ComputePlan(want, have, want.ServeConfig())
	if p.Tailnet[0].Action != "unchanged" {
		t.Fatalf("comment-only should not PUT: %+v", p.Tailnet[0])
	}
}

func TestComputePlanUnchangedNormalizesPort(t *testing.T) {
	want := sampleCatalog()
	have := []tailscale.Service{
		{Name: "svc:web", Comment: "", Ports: []string{"443"}},
		{Name: "svc:api", Ports: []string{"tcp:443"}},
	}
	serve := want.ServeConfig()
	p := ComputePlan(want, have, serve)
	if p.NeedsApply() {
		t.Fatalf("expected no changes: %+v %+v", p.Tailnet, p.Host)
	}
}

type fakeAPI struct {
	have    []tailscale.Service
	puts    []tailscale.Service
	deleted []string
	listed  int
}

func (f *fakeAPI) List(context.Context) ([]tailscale.Service, error) {
	f.listed++
	return f.have, nil
}
func (f *fakeAPI) CreateOrUpdate(_ context.Context, svc tailscale.Service) error {
	f.puts = append(f.puts, svc)
	return nil
}

func (f *fakeAPI) Delete(_ context.Context, name string) error {
	f.deleted = append(f.deleted, name)
	return nil
}

type fakeHost struct {
	cfg        *catalog.ServeFile
	served     []string
	advertised []string
	drained    []string
	cleared    []string
	log        *[]string
}

type fakePolicy struct {
	acl         *tailscale.ACL
	raw         string
	etag        string
	set         int
	setEtag     string
	validateErr error
	log         *[]string
}

func (f *fakePolicy) Get(context.Context) (*tailscale.ACL, error) { return f.acl, nil }
func (f *fakePolicy) Raw(context.Context) (string, string, error) {
	if f.raw != "" {
		etag := f.etag
		if etag == "" {
			etag = "etag-1"
		}
		return f.raw, etag, nil
	}
	return "{}\n", "etag-1", nil
}

func (f *fakePolicy) SetRaw(_ context.Context, body, etag string) error {
	if f.log != nil {
		*f.log = append(*f.log, "policy:set:"+etag)
	}
	f.set++
	f.setEtag = etag
	f.raw = body
	return nil
}
func (f *fakePolicy) ValidateRaw(_ context.Context, body string) error {
	if f.log != nil {
		*f.log = append(*f.log, "policy:validate")
	}
	if f.validateErr != nil {
		return f.validateErr
	}
	return nil
}

func (f *fakeHost) GetConfig(context.Context) (*catalog.ServeFile, error) { return f.cfg, nil }
func (f *fakeHost) EnsureHostTags(context.Context, []string, bool) error  { return nil }
func (f *fakeHost) Serve(_ context.Context, name, endpoint, local string) error {
	if f.log != nil {
		*f.log = append(*f.log, "host:serve:"+name)
	}
	f.served = append(f.served, name+" "+endpoint+" "+local)
	return nil
}

func (f *fakeHost) Advertise(_ context.Context, svc string) error {
	if f.log != nil {
		*f.log = append(*f.log, "host:advertise:"+svc)
	}
	f.advertised = append(f.advertised, svc)
	return nil
}

func (f *fakeHost) Drain(_ context.Context, svc string) error {
	if f.log != nil {
		*f.log = append(*f.log, "host:drain:"+svc)
	}
	f.drained = append(f.drained, svc)
	return nil
}

func (f *fakeHost) Clear(_ context.Context, name, endpoint string) error {
	f.cleared = append(f.cleared, name+" "+endpoint)
	return nil
}

func TestApplyWritesVIPAndServe(t *testing.T) {
	want := sampleCatalog()
	api := &fakeAPI{}
	h := &fakeHost{cfg: &catalog.ServeFile{Services: map[string]catalog.ServeService{}}}
	var buf bytes.Buffer
	err := Apply(context.Background(), want, api, h, nil, Options{Tailnet: true, Host: true, Advertise: true}, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if len(api.puts) != 2 {
		t.Fatalf("puts %d", len(api.puts))
	}
	if strings.Join(h.served, "|") != "svc:web tcp:443 http://127.0.0.1:8080|svc:api tcp:443 http://127.0.0.1:8081" {
		t.Fatalf("served %v", h.served)
	}
	if strings.Join(h.advertised, ",") != "svc:web,svc:api" {
		t.Fatalf("advertised %v", h.advertised)
	}
}

func TestApplyDryRunDoesNotMutate(t *testing.T) {
	want := sampleCatalog()
	api := &fakeAPI{}
	h := &fakeHost{}
	if err := Apply(context.Background(), want, api, h, nil, Options{DryRun: true, Tailnet: true, Host: true}, ioDiscard()); err != nil {
		t.Fatal(err)
	}
	if len(api.puts) != 0 || len(h.served) != 0 {
		t.Fatal("dry-run mutated")
	}
}

func ioDiscard() *bytes.Buffer { return &bytes.Buffer{} }

func TestApplySkipsUnchangedAndMergesTags(t *testing.T) {
	want := sampleCatalog()
	want.Services[0].Comment = "catalog comment"
	api := &fakeAPI{have: []tailscale.Service{
		{Name: "svc:web", Ports: []string{"tcp:443"}, Tags: []string{"tag:server"}, Comment: "console"},
	}}
	h := &fakeHost{cfg: &catalog.ServeFile{Services: map[string]catalog.ServeService{
		"svc:web": {Endpoints: map[string]string{"tcp:443": "http://127.0.0.1:8080"}},
	}}}
	if err := Apply(context.Background(), want, api, h, nil, Options{Tailnet: true, Host: true, Advertise: true}, ioDiscard()); err != nil {
		t.Fatal(err)
	}
	if len(api.puts) != 1 || api.puts[0].Name != "svc:api" {
		t.Fatalf("expected only api put, got %+v", api.puts)
	}
	if strings.Join(h.served, ",") != "svc:api tcp:443 http://127.0.0.1:8081" {
		t.Fatalf("should not re-serve web: %v", h.served)
	}
	if strings.Join(h.advertised, ",") != "svc:web,svc:api" {
		t.Fatalf("advertise all catalog services: %v", h.advertised)
	}
}

func TestApplyNameFilterSkipsSiblings(t *testing.T) {
	want := sampleCatalog()
	api := &fakeAPI{}
	h := &fakeHost{cfg: &catalog.ServeFile{Services: map[string]catalog.ServeService{}}}
	err := Apply(context.Background(), want, api, h, nil, Options{
		Tailnet: true, Host: true, Advertise: true, Names: []string{"svc:web"},
	}, ioDiscard())
	if err != nil {
		t.Fatal(err)
	}
	if len(api.puts) != 1 || api.puts[0].Name != "svc:web" {
		t.Fatalf("puts %+v", api.puts)
	}
	if strings.Join(h.served, "|") != "svc:web tcp:443 http://127.0.0.1:8080" {
		t.Fatalf("served %v", h.served)
	}
	if strings.Join(h.advertised, ",") != "svc:web" {
		t.Fatalf("advertised %v", h.advertised)
	}
}

func TestApplyUnchangedSkipsAdvertise(t *testing.T) {
	want := sampleCatalog()
	api := &fakeAPI{have: []tailscale.Service{
		{Name: "svc:web", Ports: []string{"tcp:443"}},
		{Name: "svc:api", Ports: []string{"tcp:443"}},
	}}
	h := &fakeHost{cfg: want.ServeConfig()}
	var buf bytes.Buffer
	err := Apply(context.Background(), want, api, h, nil, Options{Tailnet: true, Host: true, Advertise: true}, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if len(api.puts) != 0 || len(h.served) != 0 || len(h.advertised) != 0 {
		t.Fatalf("puts %v served %v advertised %v", api.puts, h.served, h.advertised)
	}
	if !strings.Contains(buf.String(), "tailnet unchanged") {
		t.Fatalf("output %q", buf.String())
	}
}

func TestApplyPolicyChangeAdvertisesEveryService(t *testing.T) {
	want := sampleCatalog()
	want.Access.AutoApproveHost = "tag:server"
	api := &fakeAPI{have: []tailscale.Service{
		{Name: "svc:web", Ports: []string{"tcp:443"}, Tags: []string{"tag:server"}},
		{Name: "svc:api", Ports: []string{"tcp:443"}, Tags: []string{"tag:server"}},
	}}
	h := &fakeHost{cfg: want.ServeConfig()}
	pol := &fakePolicy{acl: &tailscale.ACL{}}
	err := Apply(context.Background(), want, api, h, pol, Options{
		Tailnet: true, Host: true, Advertise: true, Policy: true, Names: []string{"web"},
	}, ioDiscard())
	if err != nil {
		t.Fatal(err)
	}
	if pol.set != 1 {
		t.Fatalf("policy sets %d", pol.set)
	}
	if len(api.puts) != 0 {
		t.Fatalf("vip puts %+v", api.puts)
	}
	if strings.Join(h.drained, ",") != "svc:web,svc:api" {
		t.Fatalf("drained %v", h.drained)
	}
	if strings.Join(h.advertised, ",") != "svc:web,svc:api" {
		t.Fatalf("advertised %v", h.advertised)
	}
	if strings.Join(h.served, "|") != "svc:web tcp:443 http://127.0.0.1:8080|svc:api tcp:443 http://127.0.0.1:8081" {
		t.Fatalf("served %v", h.served)
	}
}

func TestApplyPruneDeletesAbsent(t *testing.T) {
	want := sampleCatalog()
	api := &fakeAPI{have: []tailscale.Service{
		{Name: "svc:web", Ports: []string{"tcp:443"}},
		{Name: "svc:api", Ports: []string{"tcp:443"}},
		{Name: "svc:gone", Ports: []string{"tcp:443"}},
	}}
	h := &fakeHost{cfg: &catalog.ServeFile{Services: map[string]catalog.ServeService{
		"svc:web":  {Endpoints: map[string]string{"tcp:443": "http://127.0.0.1:8080"}},
		"svc:api":  {Endpoints: map[string]string{"tcp:443": "http://127.0.0.1:8081"}},
		"svc:gone": {Endpoints: map[string]string{"tcp:443": "http://127.0.0.1:9"}},
	}}}
	err := Apply(context.Background(), want, api, h, nil, Options{
		Tailnet: true, Host: true, Advertise: true, Prune: true,
	}, ioDiscard())
	if err != nil {
		t.Fatal(err)
	}
	if len(api.deleted) != 1 || api.deleted[0] != "svc:gone" {
		t.Fatalf("deleted %v", api.deleted)
	}
	if len(h.cleared) != 1 || h.cleared[0] != "svc:gone tcp:443" {
		t.Fatalf("cleared %v", h.cleared)
	}
}

func TestApplyDryRunPerformsNoMutatingCallsAndPrintsPlan(t *testing.T) {
	want := sampleCatalog()
	api := &fakeAPI{}
	h := &fakeHost{cfg: &catalog.ServeFile{Services: map[string]catalog.ServeService{}}}
	pol := &fakePolicy{acl: &tailscale.ACL{}, raw: `{"tagOwners":{}}\n`}
	var buf bytes.Buffer
	err := Apply(context.Background(), want, api, h, pol, Options{
		DryRun: true, Tailnet: true, Host: true, Policy: true, Advertise: true,
	}, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if len(api.puts) != 0 || len(api.deleted) != 0 || len(h.served) != 0 || len(h.drained) != 0 || pol.set != 0 {
		t.Fatalf("mutated puts=%d del=%d served=%v drained=%v pol=%d", len(api.puts), len(api.deleted), h.served, h.drained, pol.set)
	}
	out := buf.String()
	if !strings.Contains(out, "tailnet (VIP Services API)") || !strings.Contains(out, "svc:web") {
		t.Fatalf("expected plan output, got %q", out)
	}
}

func TestApplyWithoutPruneLeavesAbsentVIP(t *testing.T) {
	want := sampleCatalog()
	api := &fakeAPI{have: []tailscale.Service{
		{Name: "svc:web", Ports: []string{"tcp:443"}},
		{Name: "svc:api", Ports: []string{"tcp:443"}},
		{Name: "svc:orphan", Ports: []string{"tcp:443"}},
	}}
	h := &fakeHost{cfg: want.ServeConfig()}
	if err := Apply(context.Background(), want, api, h, nil, Options{
		Tailnet: true, Host: true, Prune: false, Advertise: true,
	}, ioDiscard()); err != nil {
		t.Fatal(err)
	}
	if len(api.deleted) != 0 {
		t.Fatalf("without prune deleted %v", api.deleted)
	}
}

func TestApplyPolicyValidateBeforeSetWithEtag(t *testing.T) {
	want := sampleCatalog()
	want.Access.AutoApproveHost = "tag:server"
	pol := &fakePolicy{acl: &tailscale.ACL{}, raw: "{}\n", etag: "etag-acl"}
	log := []string{}
	pol.log = &log
	api := &fakeAPI{have: []tailscale.Service{
		{Name: "svc:web", Ports: []string{"tcp:443"}, Tags: []string{"tag:server"}},
		{Name: "svc:api", Ports: []string{"tcp:443"}, Tags: []string{"tag:server"}},
	}}
	h := &fakeHost{cfg: want.ServeConfig(), log: &log}
	if err := Apply(context.Background(), want, api, h, pol, Options{
		Tailnet: true, Host: true, Policy: true, Advertise: true,
	}, ioDiscard()); err != nil {
		t.Fatal(err)
	}
	if pol.set != 1 || pol.setEtag != "etag-acl" {
		t.Fatalf("set etag %q sets %d", pol.setEtag, pol.set)
	}
	if len(log) < 2 || log[0] != "policy:validate" || !strings.HasPrefix(log[1], "policy:set:") {
		t.Fatalf("validate before set log %v", log)
	}
}

func TestApplyPolicyValidateFailureWritesNothing(t *testing.T) {
	want := sampleCatalog()
	want.Access.AutoApproveHost = "tag:server"
	pol := &fakePolicy{acl: &tailscale.ACL{}, validateErr: io.ErrClosedPipe}
	api := &fakeAPI{have: []tailscale.Service{
		{Name: "svc:web", Ports: []string{"tcp:443"}, Tags: []string{"tag:server"}},
		{Name: "svc:api", Ports: []string{"tcp:443"}, Tags: []string{"tag:server"}},
	}}
	h := &fakeHost{cfg: want.ServeConfig()}
	err := Apply(context.Background(), want, api, h, pol, Options{
		Tailnet: true, Host: true, Policy: true,
	}, ioDiscard())
	if err == nil || !strings.Contains(err.Error(), "validate ACL") {
		t.Fatalf("err %v", err)
	}
	if pol.set != 0 || len(h.drained) != 0 {
		t.Fatalf("set=%d drained=%v after validate fail", pol.set, h.drained)
	}
}

func TestApplyPolicyWriteBeforeDrainServeAdvertise(t *testing.T) {
	want := sampleCatalog()
	want.Access.AutoApproveHost = "tag:server"
	log := []string{}
	pol := &fakePolicy{acl: &tailscale.ACL{}, log: &log}
	api := &fakeAPI{have: []tailscale.Service{
		{Name: "svc:web", Ports: []string{"tcp:443"}, Tags: []string{"tag:server"}},
		{Name: "svc:api", Ports: []string{"tcp:443"}, Tags: []string{"tag:server"}},
	}}
	h := &fakeHost{cfg: want.ServeConfig(), log: &log}
	if err := Apply(context.Background(), want, api, h, pol, Options{
		Tailnet: true, Host: true, Policy: true, Advertise: true,
	}, ioDiscard()); err != nil {
		t.Fatal(err)
	}
	var setIdx, firstDrain int = -1, -1
	for i, op := range log {
		if strings.HasPrefix(op, "policy:set:") && setIdx < 0 {
			setIdx = i
		}
		if strings.HasPrefix(op, "host:drain:") && firstDrain < 0 {
			firstDrain = i
		}
	}
	if setIdx < 0 || firstDrain < 0 || setIdx >= firstDrain {
		t.Fatalf("policy must set before drain; log %v", log)
	}
}

func TestApplyNameFilterStillWritesCatalogWideACL(t *testing.T) {
	want := sampleCatalog()
	want.Access.AutoApproveHost = "tag:server"
	pol := &fakePolicy{acl: &tailscale.ACL{}, raw: "{}\n"}
	api := &fakeAPI{have: []tailscale.Service{
		{Name: "svc:web", Ports: []string{"tcp:443"}, Tags: []string{"tag:server"}},
		{Name: "svc:api", Ports: []string{"tcp:443"}, Tags: []string{"tag:server"}},
	}}
	h := &fakeHost{cfg: want.ServeConfig()}
	if err := Apply(context.Background(), want, api, h, pol, Options{
		Tailnet: true, Host: true, Policy: true, Names: []string{"web"},
	}, ioDiscard()); err != nil {
		t.Fatal(err)
	}
	if pol.set != 1 || !strings.Contains(pol.raw, "svc:api") {
		t.Fatalf("ACL merge must include all services; raw %q set=%d", pol.raw, pol.set)
	}
}

func TestFprintPlanEmitsExactChangeLines(t *testing.T) {
	want := sampleCatalog()
	have := []tailscale.Service{{Name: "svc:web", Ports: []string{"tcp:8080"}}}
	serve := want.ServeConfig()
	plan := ComputePlan(want, have, serve)
	var buf bytes.Buffer
	FprintPlan(&buf, plan)
	plain := stripANSIForTest(buf.String())
	if !strings.Contains(plain, "svc:web") || !strings.Contains(plain, "update") {
		t.Fatalf("missing update line: %q", plain)
	}
	if plan.Tailnet[0].Action != "update" {
		t.Fatalf("plan action %q", plan.Tailnet[0].Action)
	}
	if !strings.Contains(plain, plan.Tailnet[0].Detail) {
		t.Fatalf("detail %q not in %q", plan.Tailnet[0].Detail, plain)
	}
}

func stripANSIForTest(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\x1b' {
			for i < len(s) && s[i] != 'm' {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func TestMergeForPutKeepsTags(t *testing.T) {
	got := mergeForPut(
		tailscale.Service{Name: "svc:web", Ports: []string{"tcp:443"}, Comment: "new", Tags: []string{"tag:server"}},
		tailscale.Service{Name: "svc:web", Ports: []string{"tcp:8080"}, Tags: []string{"tag:server"}, Addrs: []string{"100.1.2.3", "fd7a::1"}},
	)
	if got.Tags[0] != "tag:server" {
		t.Fatalf("tags %v", got.Tags)
	}
	if len(got.Addrs) != 2 || got.Addrs[0] != "100.1.2.3" {
		t.Fatalf("addrs should be kept on update: %v", got.Addrs)
	}
	if got.Comment != "new" || !catalog.PortsEqual(got.Ports, []string{"tcp:443"}) {
		t.Fatalf("%+v", got)
	}
}
