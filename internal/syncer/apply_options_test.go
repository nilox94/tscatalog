package syncer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"tailscale.com/client/tailscale/v2"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/policy"
)

type countingAPI struct {
	fakeAPI
}

func (c *countingAPI) List(ctx context.Context) ([]tailscale.Service, error) {
	return c.fakeAPI.List(ctx)
}

func (c *countingAPI) listedCount() int { return c.fakeAPI.listed }

type trackingHostEnsure struct {
	fakeHost
	ensureCalls int
}

func (h *trackingHostEnsure) EnsureHostTags(context.Context, []string, bool) error {
	h.ensureCalls++
	return nil
}

func TestApplyPolicyOnlyNeverListsVIPOrServe(t *testing.T) {
	want := sampleCatalog()
	want.Access.AutoApproveHost = "tag:server"
	api := &countingAPI{}
	h := &fakeHost{cfg: want.ServeConfig()}
	pol := &fakePolicy{acl: &tailscale.ACL{}, raw: "{}\n"}
	if err := Apply(context.Background(), want, api, h, pol, Options{
		Policy: true, DryRun: true,
	}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if api.listedCount() != 0 {
		t.Fatalf("policy-only must not list VIP services, calls=%d", api.listedCount())
	}
	if len(h.served) != 0 {
		t.Fatal("policy-only must not serve")
	}
}

func TestApplyHostOnlyNeverTouchesControlPlane(t *testing.T) {
	want := sampleCatalog()
	api := &countingAPI{}
	h := &stubHost{}
	var buf bytes.Buffer
	if err := Apply(context.Background(), want, api, h, nil, Options{
		Host: true, Advertise: false, DryRun: true,
	}, &buf); err != nil {
		t.Fatal(err)
	}
	if api.listedCount() != 0 || len(api.puts) != 0 {
		t.Fatalf("host-only list=%d puts=%d", api.listedCount(), len(api.puts))
	}
	if h.getConfigCalls != 1 {
		t.Fatalf("host-only must read serve config once, got %d", h.getConfigCalls)
	}
	if !strings.Contains(stripANSIForTest(buf.String()), "host (tailscale serve)") {
		t.Fatalf("expected host plan in output %q", buf.String())
	}
}

func TestApplyTailnetOnlyNeverReadsServeConfig(t *testing.T) {
	want := sampleCatalog()
	api := &countingAPI{}
	h := &stubHost{listErr: errors.New("get-config must not run")}
	if err := Apply(context.Background(), want, api, h, nil, Options{
		Tailnet: true, DryRun: true,
	}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if h.getConfigCalls != 0 {
		t.Fatalf("tailnet-only get-config calls=%d", h.getConfigCalls)
	}
}

type stubHost struct {
	getConfigCalls int
	listErr        error
}

func (s *stubHost) GetConfig(context.Context) (*catalog.ServeFile, error) {
	s.getConfigCalls++
	if s.listErr != nil {
		return nil, s.listErr
	}
	return &catalog.ServeFile{Services: map[string]catalog.ServeService{}}, nil
}
func (s *stubHost) EnsureHostTags(context.Context, []string, bool) error { return nil }
func (s *stubHost) Serve(context.Context, string, string, string) error  { return nil }
func (s *stubHost) Advertise(context.Context, string) error              { return nil }
func (s *stubHost) Drain(context.Context, string) error                  { return nil }
func (s *stubHost) Clear(context.Context, string, string) error          { return nil }

func TestApplyEmptyScopesDefaultToFullReconcile(t *testing.T) {
	want := sampleCatalog()
	api := &countingAPI{}
	h := &fakeHost{cfg: &catalog.ServeFile{Services: map[string]catalog.ServeService{}}}
	pol := &fakePolicy{acl: &tailscale.ACL{}, raw: "{}\n"}
	if err := Apply(context.Background(), want, api, h, pol, Options{}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if api.listedCount() == 0 || pol.set == 0 {
		t.Fatalf("default scope must touch tailnet and policy: list=%d pol.set=%d", api.listedCount(), pol.set)
	}
}

func TestApplyPruneDeletesOnlyWithTailnetFlag(t *testing.T) {
	want := sampleCatalog()
	api := &countingAPI{fakeAPI: fakeAPI{have: []tailscale.Service{
		{Name: "svc:web", Ports: []string{"tcp:443"}},
		{Name: "svc:orphan", Ports: []string{"tcp:443"}},
	}}}
	h := &fakeHost{cfg: want.ServeConfig()}
	if err := Apply(context.Background(), want, api, h, nil, Options{
		Prune: true, Host: true, Tailnet: false, DryRun: true,
	}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if len(api.deleted) != 0 {
		t.Fatalf("prune without tailnet must not delete VIP: %v", api.deleted)
	}
}

func TestApplySkipsEnsureHostTagsWithoutAutoApproveHost(t *testing.T) {
	want := sampleCatalog()
	want.Access.AutoApproveHost = ""
	api := &countingAPI{}
	h := &trackingHostEnsure{fakeHost: fakeHost{cfg: want.ServeConfig()}}
	if err := Apply(context.Background(), want, api, h, nil, Options{
		Host: true, Tailnet: true, DryRun: true,
	}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if h.ensureCalls != 0 {
		t.Fatalf("ensure host tags calls=%d with empty access host", h.ensureCalls)
	}
}

func TestComputePlanHostCreateWhenPublicEndpointMissing(t *testing.T) {
	want := sampleCatalog()
	serve := &catalog.ServeFile{Services: map[string]catalog.ServeService{
		"svc:web": {Endpoints: map[string]string{}},
	}}
	plan := ComputePlan(want, nil, serve)
	if plan.Host[0].Action != "create" {
		t.Fatalf("missing endpoint mapping is create: %+v", plan.Host[0])
	}
	if plan.Host[0].Detail != "tcp:443 → http://127.0.0.1:8080" {
		t.Fatalf("detail %q", plan.Host[0].Detail)
	}
}

func TestFprintPlanOmitsEmptySections(t *testing.T) {
	var buf bytes.Buffer
	FprintPlan(&buf, Plan{
		Tailnet: []Change{{Name: "svc:web", Action: "create", Detail: "x"}},
	})
	plain := stripANSIForTest(buf.String())
	if !strings.Contains(plain, "tailnet (VIP Services API)") {
		t.Fatalf("missing tailnet header: %q", plain)
	}
	if strings.Contains(plain, "host (tailscale serve)") || strings.Contains(plain, "policy (ACL)") {
		t.Fatalf("should not print empty sections: %q", plain)
	}
	buf.Reset()
	FprintPlan(&buf, Plan{Policy: []policy.Change{{Name: "grants", Action: "create", Detail: "d"}}})
	plain = stripANSIForTest(buf.String())
	if !strings.Contains(plain, "policy (ACL)") || strings.Contains(plain, "tailnet") {
		t.Fatalf("policy-only print %q", plain)
	}
}

func TestFilterPlanIncludesDeleteRowsWhenNamesFiltered(t *testing.T) {
	want := sampleCatalog()
	plan := Plan{
		Tailnet: []Change{
			{Name: "svc:web", Action: "unchanged"},
			{Name: "svc:api", Action: "unchanged"},
			{Name: "svc:gone", Action: "delete", Detail: "not in catalog"},
		},
		Host: []Change{
			{Name: "svc:web", Action: "unchanged"},
			{Name: "svc:api", Action: "unchanged"},
			{Name: "svc:gone", Action: "delete", Detail: "not in catalog"},
		},
	}
	shown := filterPlan(want, plan, []string{"web"})
	var deletes []string
	for _, c := range shown.Tailnet {
		if c.Action == "delete" {
			deletes = append(deletes, c.Name)
		}
	}
	if strings.Join(deletes, ",") != "svc:gone" {
		t.Fatalf("name filter still shows prune deletes: %v", shown.Tailnet)
	}
}

func TestScopeNeedsApplyTrueForPolicyOnlyChange(t *testing.T) {
	want := sampleCatalog()
	plan := Plan{
		Tailnet: []Change{{Action: "unchanged"}, {Action: "unchanged"}},
		Host:    []Change{{Action: "unchanged"}, {Action: "unchanged"}},
		Policy:  []policy.Change{{Name: "grants", Action: "update"}},
	}
	if !scopeNeedsApply(want, plan, Options{Policy: true}) {
		t.Fatal("policy-only diff must need apply")
	}
}

func TestScopeNeedsApplyTrueForPruneDeletePlan(t *testing.T) {
	want := sampleCatalog()
	plan := Plan{Tailnet: []Change{{Action: "delete", Name: "svc:gone"}}}
	if !scopeNeedsApply(want, plan, Options{Prune: true, Tailnet: true}) {
		t.Fatal("prune delete row must need apply")
	}
}

func TestUnionTagsIgnoresEmptyAddedTag(t *testing.T) {
	got := unionTags([]string{"tag:a"}, []string{"", "tag:b"})
	if strings.Join(got, ",") != "tag:a,tag:b" {
		t.Fatalf("union %v", got)
	}
}

func TestPruneHostNilServeReturnsNothing(t *testing.T) {
	if got := pruneHost(sampleCatalog(), nil); got != nil {
		t.Fatalf("nil serve prune %v", got)
	}
}

func TestPlanNeedsApplyFalseWhenEveryRowUnchanged(t *testing.T) {
	p := Plan{
		Tailnet: []Change{{Action: "unchanged"}},
		Host:    []Change{{Action: "unchanged"}},
		Policy:  []policy.Change{{Action: "unchanged"}},
	}
	if p.NeedsApply() {
		t.Fatal("all unchanged should not need apply")
	}
}

func TestFilterPlanOmitsUnselectedServicesFromShownTailnet(t *testing.T) {
	want := sampleCatalog()
	plan := Plan{
		Tailnet: []Change{
			{Name: "svc:web", Action: "create", Detail: "web"},
			{Name: "svc:api", Action: "create", Detail: "api"},
		},
	}
	shown := filterPlan(want, plan, []string{"web"})
	if len(shown.Tailnet) != 1 || shown.Tailnet[0].Name != "svc:web" {
		t.Fatalf("filtered %+v", shown.Tailnet)
	}
}

func TestFilterPlanAppendsHostDeleteRowsWhenNamesFiltered(t *testing.T) {
	want := sampleCatalog()
	plan := Plan{
		Host: []Change{
			{Name: "svc:web", Action: "unchanged"},
			{Name: "svc:gone", Action: "delete", Detail: "not in catalog"},
		},
	}
	shown := filterPlan(want, plan, []string{"web"})
	var del bool
	for _, c := range shown.Host {
		if c.Action == "delete" {
			del = true
		}
	}
	if !del {
		t.Fatalf("host prune delete missing: %+v", shown.Host)
	}
}

func TestScopeNeedsApplyIgnoresTailnetWhenTailnetDisabled(t *testing.T) {
	want := sampleCatalog()
	plan := Plan{
		Tailnet: []Change{{Action: "create"}, {Action: "create"}},
		Host:    []Change{{Action: "unchanged"}, {Action: "unchanged"}},
	}
	if scopeNeedsApply(want, plan, Options{Host: true}) {
		t.Fatal("tailnet diff must not force apply when tailnet scope off")
	}
}

func TestScopeNeedsApplyIgnoresHostWhenHostDisabled(t *testing.T) {
	want := sampleCatalog()
	plan := Plan{
		Tailnet: []Change{{Action: "unchanged"}, {Action: "unchanged"}},
		Host:    []Change{{Action: "create"}, {Action: "create"}},
	}
	if scopeNeedsApply(want, plan, Options{Tailnet: true}) {
		t.Fatal("host diff must not force apply when host scope off")
	}
}

func TestApplyPruneDeletesOrphanWhenTailnetEnabled(t *testing.T) {
	want := sampleCatalog()
	api := &countingAPI{fakeAPI: fakeAPI{have: []tailscale.Service{
		{Name: "svc:web", Ports: []string{"tcp:443"}},
		{Name: "svc:api", Ports: []string{"tcp:443"}},
		{Name: "svc:stray", Ports: []string{"tcp:443"}},
	}}}
	h := &fakeHost{cfg: want.ServeConfig()}
	if err := Apply(context.Background(), want, api, h, nil, Options{
		Prune: true, Tailnet: true, Host: false, Advertise: false,
	}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if strings.Join(api.deleted, ",") != "svc:stray" {
		t.Fatalf("deleted %v", api.deleted)
	}
}

func TestApplyPruneClearsHostMappingForAbsentService(t *testing.T) {
	want := sampleCatalog()
	cfg := want.ServeConfig()
	cfg.Services["svc:stray"] = catalog.ServeService{Endpoints: map[string]string{"tcp:443": "http://127.0.0.1:9"}}
	api := &countingAPI{fakeAPI: fakeAPI{have: []tailscale.Service{
		{Name: "svc:web", Ports: []string{"tcp:443"}},
		{Name: "svc:api", Ports: []string{"tcp:443"}},
	}}}
	h := &fakeHost{cfg: cfg}
	if err := Apply(context.Background(), want, api, h, nil, Options{
		Prune: true, Host: true, Tailnet: false, Advertise: false,
	}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if strings.Join(h.cleared, ",") != "svc:stray tcp:443" {
		t.Fatalf("cleared %v", h.cleared)
	}
}

func TestApplyWithoutPruneOmitsGrantPrunePlanLine(t *testing.T) {
	want := sampleCatalog()
	want.Access.AutoApproveHost = "tag:server"
	pol := &fakePolicy{acl: &tailscale.ACL{Grants: []tailscale.Grant{{
		Destination: []string{"svc:web", "svc:stale"},
		IP:          []string{"443"},
	}}}, raw: `{"grants":[{"dst":["svc:web","svc:stale"],"ip":["443"]}]}`}
	var buf bytes.Buffer
	if err := Apply(context.Background(), want, &countingAPI{}, &fakeHost{cfg: want.ServeConfig()}, pol, Options{
		Policy: true, Prune: false, DryRun: true,
	}, &buf); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "prune dst to catalog") {
		t.Fatalf("without --prune must not plan grant prune: %q", buf.String())
	}
}

func TestApplyDryRunShowsPolicyGrantPruneWhenGrantStale(t *testing.T) {
	want := sampleCatalog()
	want.Access.AutoApproveHost = "tag:server"
	pol := &fakePolicy{acl: &tailscale.ACL{Grants: []tailscale.Grant{{
		Source:      []string{"autogroup:member"},
		Destination: []string{"svc:web", "svc:stale"},
		IP:          []string{"443"},
	}}}, raw: `{"grants":[{"src":["autogroup:member"],"dst":["svc:web","svc:stale"],"ip":["443"]}]}`}
	var buf bytes.Buffer
	if err := Apply(context.Background(), want, &countingAPI{}, &fakeHost{cfg: want.ServeConfig()}, pol, Options{
		Policy: true, Prune: true, DryRun: true,
	}, &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stripANSIForTest(buf.String()), "prune dst to catalog") {
		t.Fatalf("output %q", buf.String())
	}
}

func TestApplyEnsureHostTagsWhenAutoApproveHostSet(t *testing.T) {
	want := sampleCatalog()
	want.Access.AutoApproveHost = "tag:server"
	h := &trackingHostEnsure{fakeHost: fakeHost{cfg: &catalog.ServeFile{Services: map[string]catalog.ServeService{}}}}
	api := &countingAPI{}
	if err := Apply(context.Background(), want, api, h, nil, Options{
		Host: true, Tailnet: true,
	}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if h.ensureCalls != 1 {
		t.Fatalf("ensure calls %d", h.ensureCalls)
	}
}

func TestGrantNeedsPruneFalseWhenGrantMissingIP(t *testing.T) {
	dst := []string{"svc:web"}
	acl := &tailscale.ACL{Grants: []tailscale.Grant{{
		Destination: []string{"svc:web", "svc:gone"},
		IP:          nil,
	}}}
	if grantNeedsPrune(acl, dst) {
		t.Fatal("grant without IP is not a catalog grant candidate")
	}
}
