package main

import (
	"context"
	"io"

	"tailscale.com/client/tailscale/v2"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/composeclient"
	"github.com/nilox94/tscatalog/internal/lifecycle"
	"github.com/nilox94/tscatalog/internal/syncer"
)

// lifecyclePort covers local side effects only. Formatting helpers stay package-level in lifecycle.
type lifecyclePort interface {
	Prepare(ctx context.Context, svcs []catalog.Service) (context.Context, error)
	Start(ctx context.Context, s catalog.Service, w io.Writer) error
	Stop(ctx context.Context, s catalog.Service, w io.Writer) error
	Restart(ctx context.Context, cat *catalog.File, name string, w io.Writer) error
	Probe(ctx context.Context, s catalog.Service, publicBase, hostSummary string) lifecycle.Report
	LaunchStatuses(ctx context.Context, s catalog.Service, comp *composeclient.Client, dialErr error) []lifecycle.LaunchStatus
	Logs(ctx context.Context, s catalog.Service, which string, tail int, follow, tailSet bool, w io.Writer, comp *composeclient.Client) error
	DialCompose(ctx context.Context, svcs []catalog.Service) (*composeclient.Client, error)
}

// tailnetPort is VIP/Serve snapshots, MagicDNS, host approval, ACL, and apply.
type tailnetPort interface {
	Snapshot(ctx context.Context, wantAPI, wantHost bool) ([]tailscale.Service, *catalog.ServeFile, error)
	MagicSuffix(ctx context.Context) string
	ListHosts(ctx context.Context, svcName string) (hostSummary string, unavailable bool)
	ACL(ctx context.Context) (*tailscale.ACL, error)
	Apply(ctx context.Context, cat *catalog.File, opts syncer.Options, w io.Writer) error
}
