package tui

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/composeclient"
	"github.com/nilox94/tscatalog/internal/host"
	"github.com/nilox94/tscatalog/internal/lifecycle"
	"github.com/nilox94/tscatalog/internal/ops"
	"github.com/nilox94/tscatalog/internal/tsapi"
)

// live probes the machine and runs catalog start, stop, and restart.
// Restart republishes published services (VIP, Serve, advertise).
type live struct {
	cat *catalog.File
	mgr *lifecycle.Manager
	pub ops.Publisher
	// local overrides mgr for Restart in tests; production leaves it nil.
	local ops.Local

	magicSuffix   func(context.Context) string
	loadServe     func(context.Context) *catalog.ServeFile
	dialCompose   func(context.Context, []catalog.Service) (*composeclient.Client, error)
	hostSummary   func(context.Context, string) string
	catalogOwns   func(catalog.Service) bool
	probe         func(context.Context, catalog.Service, string, string) lifecycle.Report
	launchStatus  func(context.Context, catalog.Service, *composeclient.Client, error) []lifecycle.LaunchStatus
}

func newLive(cat *catalog.File, mgr *lifecycle.Manager, pub ops.Publisher) *live {
	l := &live{cat: cat, mgr: mgr, pub: pub}
	l.magicSuffix = func(ctx context.Context) string {
		md, err := (host.CLI{}).MagicDNS(ctx)
		if err != nil {
			return ""
		}
		return strings.TrimSuffix(md.Suffix, ".")
	}
	l.loadServe = func(ctx context.Context) *catalog.ServeFile {
		serve, err := (host.CLI{}).GetConfig(ctx)
		if err != nil {
			return nil
		}
		return serve
	}
	l.dialCompose = lifecycle.DialCompose
	l.hostSummary = func(ctx context.Context, svcName string) string {
		hosts, err := tsapi.ListHosts(ctx, svcName)
		if err != nil {
			return "(approval unavailable)"
		}
		return tsapi.ApprovalSummary(hosts)
	}
	l.catalogOwns = mgr.CatalogOwns
	l.probe = lifecycle.Probe
	l.launchStatus = func(ctx context.Context, s catalog.Service, comp *composeclient.Client, dialErr error) []lifecycle.LaunchStatus {
		return lifecycle.LaunchStatuses(ctx, s, comp, dialErr)
	}
	return l
}

// probePrep is the shared tailnet and Docker state for one probe pass.
// Each service is probed on its own after this returns.
type probePrep struct {
	suffix  string
	serve   *catalog.ServeFile
	comp    *composeclient.Client
	dialErr error
}

// Prepare loads MagicDNS, Serve, and the Compose client. Each call is capped
// so one hung command does not hold the other rows.
func (l *live) Prepare(ctx context.Context) (probePrep, error) {
	prepCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var prep probePrep
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		prep.suffix = l.magicSuffix(prepCtx)
	}()
	go func() {
		defer wg.Done()
		prep.serve = l.loadServe(prepCtx)
	}()
	go func() {
		defer wg.Done()
		prep.comp, prep.dialErr = l.dialCompose(prepCtx, l.cat.Services)
	}()
	wg.Wait()
	return prep, nil
}

// Probe checks one service. The caller paints the row when this returns.
func (l *live) Probe(ctx context.Context, prep probePrep, s catalog.Service) Row {
	return l.probeRow(ctx, s, prep.serve, prep.suffix, prep.comp, prep.dialErr)
}

func (l *live) probeRow(ctx context.Context, s catalog.Service, serve *catalog.ServeFile, suffix string, comp *composeclient.Client, dialErr error) Row {
	hostSum := "local"
	if s.Published() {
		hostSum = l.hostSummary(ctx, s.SVCName())
	}
	pub := ""
	if s.Published() && suffix != "" {
		pub = "https://" + s.TailscaleLabel() + "." + suffix
	}
	lctx := ctx
	if composeLaunch(s) {
		var cancel context.CancelFunc
		lctx, cancel = context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
	}
	return Row{
		Service:  s,
		Report:   l.probe(ctx, s, pub, hostSum),
		Serve:    serveText(l.cat, s, serve),
		URL:      urlText(s, suffix),
		Owned:    l.catalogOwns(s),
		Fresh:    true,
		Launches: l.launchStatus(lctx, s, comp, dialErr),
	}
}

func composeLaunch(s catalog.Service) bool {
	for _, spec := range s.Launch {
		kind, err := spec.ResolveKind()
		if err == nil && kind == catalog.KindCompose {
			return true
		}
	}
	return false
}

func serveText(cat *catalog.File, s catalog.Service, serve *catalog.ServeFile) string {
	if !s.Published() {
		return "unpublished"
	}
	if serve == nil {
		return "-"
	}
	ep, ok := serve.Services[s.SVCName()]
	if !ok {
		return "-"
	}
	if v := ep.Endpoints[cat.Endpoint]; v != "" {
		return cat.Endpoint + " → " + v
	}
	if len(ep.Endpoints) == 0 {
		return "-"
	}
	keys := make([]string, 0, len(ep.Endpoints))
	for k := range ep.Endpoints {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+" → "+ep.Endpoints[k])
	}
	return strings.Join(parts, "; ")
}

func urlText(s catalog.Service, suffix string) string {
	if !s.Published() {
		return "loopback only"
	}
	if suffix == "" {
		return "https://" + s.TailscaleLabel() + ".<tailnet>.ts.net"
	}
	return "https://" + s.TailscaleLabel() + "." + suffix
}

func (l *live) Stop(ctx context.Context, name string) (string, error) {
	s, ok := l.cat.Lookup(name)
	if !ok {
		return "", fmt.Errorf("unknown service %q", name)
	}
	var buf bytes.Buffer
	err := l.mgr.Stop(ctx, s, &buf)
	return strings.TrimSpace(buf.String()), err
}

func (l *live) Restart(ctx context.Context, name string) (string, error) {
	return l.restartMany(ctx, []string{name})
}

func (l *live) RestartAll(ctx context.Context, names []string) (string, error) {
	return l.restartMany(ctx, names)
}

func (l *live) restartLocal() ops.Local {
	if l.local != nil {
		return l.local
	}
	return l.mgr
}

func (l *live) restartMany(ctx context.Context, names []string) (string, error) {
	var buf bytes.Buffer
	restarted, first := ops.RestartAndPublish(ctx, l.cat, names, l.restartLocal(), l.pub, &buf, &buf)
	out := strings.TrimSpace(buf.String())
	if first != nil {
		return out, first
	}
	if len(restarted) == 0 {
		return "", nil
	}
	if len(names) == 1 {
		return out, nil
	}
	return fmt.Sprintf("restarted %d", len(restarted)), nil
}