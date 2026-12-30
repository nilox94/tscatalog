package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/composeclient"
	"github.com/nilox94/tscatalog/internal/lifecycle"
)

type fakeLocal struct {
	calls []string
	err   map[string]error
}

func (f *fakeLocal) Restart(_ context.Context, _ *catalog.File, name string, w io.Writer) error {
	f.calls = append(f.calls, name)
	if err := f.err[name]; err != nil {
		fmt.Fprintln(w, "fail", name)
		return err
	}
	fmt.Fprintln(w, "restarted", name)
	return nil
}

type fakePub struct {
	calls [][]string
	err   error
}

func (p *fakePub) Republish(_ context.Context, _ *catalog.File, names []string, w io.Writer) error {
	p.calls = append(p.calls, append([]string(nil), names...))
	if p.err != nil {
		fmt.Fprintln(w, p.err)
		return p.err
	}
	fmt.Fprintln(w, "republished", strings.Join(names, ","))
	return nil
}

func testLive(cat *catalog.File) *live {
	l := newLive(cat, lifecycle.NewManager(), nil)
	l.local = &fakeLocal{}
	l.pub = &fakePub{}
	return l
}

func TestRestartManySingleSuccessReturnsOutput(t *testing.T) {
	cat := &catalog.File{Endpoint: catalog.DefaultEndpoint, Services: []catalog.Service{{
		Name: "stack", Unpublished: true, Local: "http://127.0.0.1:1", Launch: catalog.Launch{{Start: []string{"x"}}},
	}}}
	l := testLive(cat)
	out, err := l.restartMany(context.Background(), []string{"stack"})
	if err != nil {
		t.Fatal(err)
	}
	if out != "restarted stack" {
		t.Fatalf("out %q", out)
	}
}

func TestRestartManySeveralReturnsCount(t *testing.T) {
	cat := &catalog.File{Endpoint: catalog.DefaultEndpoint, Services: []catalog.Service{
		{Name: "a", Local: "http://127.0.0.1:1", Launch: catalog.Launch{{Start: []string{"x"}}}},
		{Name: "b", Local: "http://127.0.0.1:2", Launch: catalog.Launch{{Start: []string{"x"}}}},
	}}
	l := testLive(cat)
	out, err := l.restartMany(context.Background(), []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if out != "restarted 2" {
		t.Fatalf("out %q", out)
	}
}

func TestRestartManyErrorReturnsOutputAndError(t *testing.T) {
	cat := &catalog.File{Endpoint: catalog.DefaultEndpoint, Services: []catalog.Service{{
		Name: "web", Local: "http://127.0.0.1:1", Launch: catalog.Launch{{Start: []string{"x"}}},
	}}}
	l := testLive(cat)
	fl := l.local.(*fakeLocal)
	fl.err = map[string]error{"web": errors.New("boom")}
	out, err := l.restartMany(context.Background(), []string{"web"})
	if err == nil || err.Error() != "boom" {
		t.Fatalf("err %v", err)
	}
	if out != "fail web\nboom" {
		t.Fatalf("out %q", out)
	}
}

func TestRestartManyNoneRestartedNoErrorReturnsEmpty(t *testing.T) {
	cat := &catalog.File{Endpoint: catalog.DefaultEndpoint}
	l := testLive(cat)
	out, err := l.restartMany(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if out != "" {
		t.Fatalf("out %q", out)
	}
}

func TestStopUnknownService(t *testing.T) {
	l := testLive(&catalog.File{})
	_, err := l.Stop(context.Background(), "missing")
	if err == nil || err.Error() != `unknown service "missing"` {
		t.Fatalf("err %v", err)
	}
}

func TestProbeRowUnpublishedHostAndURL(t *testing.T) {
	cat := &catalog.File{Endpoint: catalog.DefaultEndpoint}
	s := catalog.Service{Name: "stack", Unpublished: true, Local: "http://127.0.0.1:9"}
	l := newLive(cat, lifecycle.NewManager(), nil)
	l.probe = func(_ context.Context, _ catalog.Service, _, host string) lifecycle.Report {
		return lifecycle.Report{Name: "stack", Host: host, OK: true}
	}
	l.catalogOwns = func(catalog.Service) bool { return true }
	l.launchStatus = func(context.Context, catalog.Service, *composeclient.Client, error) []lifecycle.LaunchStatus {
		return nil
	}
	row := l.probeRow(context.Background(), s, nil, "", nil, nil)
	if row.Report.Host != "local" {
		t.Fatalf("host %q", row.Report.Host)
	}
	if row.Serve != "unpublished" {
		t.Fatalf("serve %q", row.Serve)
	}
	if row.URL != "loopback only" {
		t.Fatalf("url %q", row.URL)
	}
}

func TestProbeRowPublishedNoSuffixUsesTailnetPlaceholder(t *testing.T) {
	cat := &catalog.File{Endpoint: catalog.DefaultEndpoint}
	s := catalog.Service{Name: "web", Local: "http://127.0.0.1:1", Launch: catalog.Launch{{Start: []string{"x"}}}}
	l := newLive(cat, lifecycle.NewManager(), nil)
	l.hostSummary = func(context.Context, string) string { return "approved" }
	l.probe = func(_ context.Context, _ catalog.Service, pub, host string) lifecycle.Report {
		if pub != "" {
			t.Fatalf("pub base should be empty without suffix, got %q", pub)
		}
		return lifecycle.Report{Host: host}
	}
	l.catalogOwns = func(catalog.Service) bool { return true }
	l.launchStatus = func(context.Context, catalog.Service, *composeclient.Client, error) []lifecycle.LaunchStatus {
		return nil
	}
	row := l.probeRow(context.Background(), s, nil, "", nil, nil)
	if row.URL != "https://web.<tailnet>.ts.net" {
		t.Fatalf("url %q", row.URL)
	}
}

func TestProbeRowApprovalUnavailable(t *testing.T) {
	cat := &catalog.File{Endpoint: catalog.DefaultEndpoint}
	s := catalog.Service{Name: "web", Local: "http://127.0.0.1:1", Launch: catalog.Launch{{Start: []string{"x"}}}}
	l := newLive(cat, lifecycle.NewManager(), nil)
	l.hostSummary = func(context.Context, string) string { return "(approval unavailable)" }
	var gotHost string
	l.probe = func(_ context.Context, _ catalog.Service, _, host string) lifecycle.Report {
		gotHost = host
		return lifecycle.Report{}
	}
	l.catalogOwns = func(catalog.Service) bool { return true }
	l.launchStatus = func(context.Context, catalog.Service, *composeclient.Client, error) []lifecycle.LaunchStatus {
		return nil
	}
	_ = l.probeRow(context.Background(), s, nil, "example.ts.net", nil, nil)
	if gotHost != "(approval unavailable)" {
		t.Fatalf("host %q", gotHost)
	}
}

func TestProbeRowCatalogOwnsFromInjector(t *testing.T) {
	cat := &catalog.File{Endpoint: catalog.DefaultEndpoint}
	s := catalog.Service{Name: "web", Local: "http://127.0.0.1:1", Launch: catalog.Launch{{Start: []string{"x"}}}}
	l := newLive(cat, lifecycle.NewManager(), nil)
	l.catalogOwns = func(catalog.Service) bool { return false }
	l.hostSummary = func(context.Context, string) string { return "x" }
	l.probe = func(context.Context, catalog.Service, string, string) lifecycle.Report { return lifecycle.Report{} }
	l.launchStatus = func(context.Context, catalog.Service, *composeclient.Client, error) []lifecycle.LaunchStatus {
		return nil
	}
	row := l.probeRow(context.Background(), s, nil, "", nil, nil)
	if row.Owned {
		t.Fatal("expected not owned")
	}
}

func TestComposeLaunchGetsTimeoutContext(t *testing.T) {
	cat := &catalog.File{Endpoint: catalog.DefaultEndpoint}
	s := catalog.Service{
		Name: "stack", Local: "http://127.0.0.1:1",
		Launch: catalog.Launch{{Kind: "compose", Start: []string{"docker", "compose", "up"}}},
	}
	l := newLive(cat, lifecycle.NewManager(), nil)
	l.hostSummary = func(context.Context, string) string { return "x" }
	l.probe = func(context.Context, catalog.Service, string, string) lifecycle.Report { return lifecycle.Report{} }
	l.catalogOwns = func(catalog.Service) bool { return true }
	var deadline time.Time
	l.launchStatus = func(ctx context.Context, _ catalog.Service, _ *composeclient.Client, _ error) []lifecycle.LaunchStatus {
		d, ok := ctx.Deadline()
		if !ok {
			t.Fatal("expected deadline on compose probe")
		}
		deadline = d
		return nil
	}
	_ = l.probeRow(context.Background(), s, nil, "", nil, nil)
	if time.Until(deadline) > 5*time.Second || time.Until(deadline) < 4*time.Second {
		t.Fatalf("deadline %v from now", time.Until(deadline))
	}
}

func TestServeTextTable(t *testing.T) {
	cat := &catalog.File{Endpoint: "tcp:443"}
	pub := catalog.Service{Name: "web", Local: "http://127.0.0.1:1"}
	tests := []struct {
		name   string
		svc    catalog.Service
		serve  *catalog.ServeFile
		want   string
	}{
		{"unpublished", catalog.Service{Name: "stack", Unpublished: true}, nil, "unpublished"},
		{"nil serve", pub, nil, "-"},
		{"not mapped", pub, &catalog.ServeFile{Services: map[string]catalog.ServeService{}}, "-"},
		{"endpoint match", pub, &catalog.ServeFile{Services: map[string]catalog.ServeService{
			"svc:web": {Endpoints: map[string]string{"tcp:443": "http://127.0.0.1:8080"}},
		}}, "tcp:443 → http://127.0.0.1:8080"},
		{"sorted others", pub, &catalog.ServeFile{Services: map[string]catalog.ServeService{
			"svc:web": {Endpoints: map[string]string{"tcp:80": "a", "tcp:443": "b"}},
		}}, "tcp:443 → b; tcp:80 → a"},
	}
	for _, tc := range tests {
		c := cat
		if tc.name == "sorted others" {
			c = &catalog.File{Endpoint: "tcp:9999"}
		}
		got := serveText(c, tc.svc, tc.serve)
		if got != tc.want {
			t.Fatalf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}