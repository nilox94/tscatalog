package main

import (
	"context"
	"errors"
	"io"
	"strings"

	"tailscale.com/client/tailscale/v2"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/composeclient"
	"github.com/nilox94/tscatalog/internal/host"
	"github.com/nilox94/tscatalog/internal/lifecycle"
	"github.com/nilox94/tscatalog/internal/ops"
	"github.com/nilox94/tscatalog/internal/style"
	"github.com/nilox94/tscatalog/internal/syncer"
	"github.com/nilox94/tscatalog/internal/tsapi"
)

// App holds CLI dependencies injectable in tests.
type App struct {
	Out   io.Writer
	Errw  io.Writer
	W     io.Writer
	LC    lifecyclePort
	TN    tailnetPort
	Local ops.Local
	Pub   ops.Publisher
}

// NewApp wires real adapters for production.
func NewApp(out, errw io.Writer) *App {
	mgr := lifecycle.NewManager()
	tn := tailnetLive{}
	return &App{
		Out:   out,
		Errw:  errw,
		W:     style.Writer(out),
		LC:    lifecycleLive{mgr},
		TN:    tn,
		Local: mgr,
		Pub:   tn,
	}
}

type lifecycleLive struct{ *lifecycle.Manager }

func (lifecycleLive) Probe(ctx context.Context, s catalog.Service, publicBase, hostSummary string) lifecycle.Report {
	return lifecycle.Probe(ctx, s, publicBase, hostSummary)
}

func (lifecycleLive) LaunchStatuses(ctx context.Context, s catalog.Service, comp *composeclient.Client, dialErr error) []lifecycle.LaunchStatus {
	return lifecycle.LaunchStatuses(ctx, s, comp, dialErr)
}

func (lifecycleLive) Logs(ctx context.Context, s catalog.Service, which string, tail int, follow, tailSet bool, w io.Writer, comp *composeclient.Client) error {
	return lifecycle.Logs(ctx, s, which, tail, follow, tailSet, w, comp)
}

func (lifecycleLive) DialCompose(ctx context.Context, svcs []catalog.Service) (*composeclient.Client, error) {
	return lifecycle.DialCompose(ctx, svcs)
}

type tailnetLive struct{}

func (tailnetLive) Snapshot(ctx context.Context, wantAPI, wantHost bool) ([]tailscale.Service, *catalog.ServeFile, error) {
	var have []tailscale.Service
	var serve *catalog.ServeFile
	var errs []error
	if wantAPI {
		c, err := tsapi.NewClient()
		if err != nil {
			errs = append(errs, err)
		} else {
			list, err := c.Services().List(ctx)
			if err != nil {
				errs = append(errs, err)
			} else {
				have = list
			}
		}
	}
	if wantHost {
		cfg, err := (host.CLI{}).GetConfig(ctx)
		if err != nil {
			errs = append(errs, err)
		} else {
			serve = cfg
		}
	}
	return have, serve, errors.Join(errs...)
}

func (tailnetLive) MagicSuffix(ctx context.Context) string {
	md, err := (host.CLI{}).MagicDNS(ctx)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(md.Suffix, ".")
}

func (tailnetLive) ListHosts(ctx context.Context, svcName string) (string, bool) {
	hosts, err := tsapi.ListHosts(ctx, svcName)
	if err != nil {
		return "", true
	}
	return tsapi.ApprovalSummary(hosts), false
}

func (tailnetLive) ACL(ctx context.Context) (*tailscale.ACL, error) {
	c, err := tsapi.NewClient()
	if err != nil {
		return nil, err
	}
	return c.PolicyFile().Get(ctx)
}

func (tailnetLive) Apply(ctx context.Context, cat *catalog.File, opts syncer.Options, w io.Writer) error {
	return syncer.ApplyConfigured(ctx, cat, opts, w)
}

func (tailnetLive) Republish(ctx context.Context, cat *catalog.File, names []string, w io.Writer) error {
	return syncer.RepublishNames(ctx, cat, names, w)
}
