package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/lifecycle"
	"github.com/nilox94/tscatalog/internal/syncer"
	"github.com/nilox94/tscatalog/internal/tsapi"
)

const rootLong = `One catalog file starts local processes. Published rows are at
https://<label>.<tailnet>.ts.net on port 443.

Catalog file (when -f is omitted): TSCATALOG_CATALOG, even if that file is missing.
Otherwise $XDG_CONFIG_HOME/tscatalog/catalog.yaml, or ~/.config/tscatalog/catalog.yaml
when XDG_CONFIG_HOME is unset, if that file exists. Otherwise ./catalog.yaml if it exists.

The tailscale CLI must be on PATH and logged in.

Auth for the control plane comes from the environment, or from .env next to the catalog.
Only TS_* keys in that file are loaded. Process environment wins.
Compose can interpolate TS_*.
A container receives one only if its Compose file passes it through.
  TS_API_KEY                  access token (tskey-api-…, not a device auth key)
  TS_OAUTH_CLIENT_ID/SECRET   alternative to an API key (scope: all)
  TS_TAILNET                  default "-" (the credential's tailnet)

The tailnet name is not stored in the catalog.
The label is the vip field. When vip is empty, it is the service name with dots replaced by hyphens.`

func newRootCmd(a *App) *cobra.Command {
	var file string
	var cat *catalog.File
	var catPath string

	root := &cobra.Command{
		Use:           "tscatalog",
		Short:         "Start local processes and publish Tailscale HTTPS names",
		Long:          rootLong,
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			var err error
			catPath, err = catalog.ResolvePath(file)
			if err != nil {
				return err
			}
			if err := tsapi.LoadDotEnv(filepath.Join(filepath.Dir(catPath), ".env")); err != nil {
				return err
			}
			cat, err = catalog.Load(catPath)
			return err
		},
	}
	root.PersistentFlags().StringVarP(&file, "file", "f", "", "catalog file (default: auto-discover)")

	completeNames := func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		catPath, err := catalog.ResolvePath(file)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		c, err := catalog.Load(catPath)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return shortNames(c), cobra.ShellCompDirectiveNoFileComp
	}
	named := func(use, short, long string, run func(context.Context, *catalog.File, []string) error) *cobra.Command {
		return &cobra.Command{
			Use:               use + " [name ...]",
			Short:             short,
			Long:              long,
			ValidArgsFunction: completeNames,
			RunE: func(cmd *cobra.Command, args []string) error {
				return run(cmd.Context(), cat, args)
			},
		}
	}

	root.AddCommand(&cobra.Command{
		Use:   "plan",
		Short: "Diff VIP Services, local Serve, and the tailnet ACL against the catalog",
		Long:  "Full catalog diff. Does not include local processes or health probes.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.RunPlan(cmd.Context(), cat)
		},
	})

	var dry, tailnetOnly, hostOnly, policyOnly, noPolicy, prune, resetNode bool
	apply := &cobra.Command{
		Use:   "apply [name ...]",
		Short: "Reconcile VIP Services, Serve, advertisements, and the ACL",
		Long: `Names limit VIP puts, Serve mappings, and steady-state advertise
to those catalog services. The ACL merge is always the whole catalog.
After an ACL write, every service is drained, re-served, and advertised
so auto-approval can attach.

No names means every catalog service. When the selected rows and the
ACL are already in sync, apply prints "tailnet unchanged" and does not
advertise.

--prune deletes VIP Services and Serve mappings whose svc: name is not
in this catalog, and rewrites the catalog 443 grant. tagOwners stay a
union. Without --prune, removing a row does not delete tailnet state.

--reset-node retries tailscale up with --reset when the node tag cannot
be requested otherwise. That drops settings the command did not repeat.

Arguments may be a catalog name, a vip label, or svc:<label>.`,
		ValidArgsFunction: completeNames,
		RunE: func(cmd *cobra.Command, args []string) error {
			ids, err := catalogIDs(cat, args)
			if err != nil {
				return err
			}
			opts := syncer.Options{
				DryRun:    dry,
				Tailnet:   !hostOnly && !policyOnly,
				Host:      !tailnetOnly && !policyOnly,
				Advertise: !tailnetOnly && !policyOnly,
				Policy:    (!noPolicy && !hostOnly && !tailnetOnly) || policyOnly,
				Names:     ids,
				Prune:     prune,
				ResetNode: resetNode,
			}
			return a.RunApply(cmd.Context(), cat, opts)
		},
	}
	af := apply.Flags()
	af.BoolVar(&dry, "dry-run", false, "print the plan and exit")
	af.BoolVar(&tailnetOnly, "tailnet-only", false, "only update VIP Services via the API")
	af.BoolVar(&hostOnly, "host-only", false, "only update local Serve mappings")
	af.BoolVar(&policyOnly, "policy-only", false, "only merge the tailnet ACL")
	af.BoolVar(&noPolicy, "no-policy", false, "skip ACL merge")
	af.BoolVar(&prune, "prune", false, "delete VIP Services and Serve mappings absent from this catalog")
	af.BoolVar(&resetNode, "reset-node", false, "allow tailscale up --reset when requesting node tags")
	apply.MarkFlagsMutuallyExclusive("policy-only", "host-only")
	apply.MarkFlagsMutuallyExclusive("policy-only", "tailnet-only")
	apply.MarkFlagsMutuallyExclusive("policy-only", "no-policy")
	root.AddCommand(apply)

	root.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List catalog services with API ports and Serve targets",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.RunList(cmd.Context(), cat)
		},
	})

	var localOnly bool
	up := named("up", "Start selected services, reconcile the tailnet, then probe",
		`Phases, in order: start catalog programs, apply, health.
Names limit those starts, VIP puts, Serve, steady-state advertise, and probes.
The ACL merge is always the whole catalog. After an ACL write, every
service is drained, re-served, and advertised.

No names means every catalog service. --local skips apply.
--prune and --reset-node are passed through to apply.
"Already listening" means the local port is open; up does not restart
a process that still holds that port.`,
		func(ctx context.Context, c *catalog.File, names []string) error {
			return a.RunUp(ctx, c, names, !localOnly, prune, resetNode)
		})
	up.Flags().BoolVar(&localOnly, "local", false, "start and probe only; skip VIP, Serve, advertise, and ACL")
	up.Flags().BoolVar(&prune, "prune", false, "delete VIP Services and Serve mappings absent from this catalog")
	up.Flags().BoolVar(&resetNode, "reset-node", false, "allow tailscale up --reset when requesting node tags")
	restart := named("restart", "Stop then start selected services, then republish on the tailnet",
		`When the local port is already open, restart stops the catalog-owned
process first (stop argv, detached pid, or compose down), then starts again.
Published services then get the same VIP, Serve, and advertise pass as apply
for those names only. Unpublished services are local-only.`,
		a.RunRestart)
	root.AddCommand(
		up,
		named("stop", "Run catalog stop argv, or signal a process tscatalog detached",
			`A detached process is signaled as a group: SIGTERM, then SIGKILL after 10s.
A child that calls setsid leaves the group and is not signaled.`, a.RunStop),
		restart,
		named("health", "Probe TCP + HTTP locally, HTTPS on the public URL, and host approval",
			`TCP bind, then local HTTP when check.path or check.expect is set.
No path and no expect: local is tcp when the port is open, down when it is not.
A path with no expect accepts local 200 only.
Public HTTPS uses check.public, or 200, 204, 301, 302, 303, 307, and 308.
Unpublished rows skip that check (public skip, host local).
timeout is a deadline. refused is connection refused. A number is the HTTP status.
A published row with no public URL or no approval lookup is public unknown and fails.
not-approved fails the probe. A name expands to its requires.`, a.RunHealth),
		named("describe", "Print catalog services with VIP, Serve, approval, and public URL",
			"Arguments may be a catalog name, a vip label, or svc:<label>.", a.RunDescribe),
	)

	ps := &cobra.Command{
		Use:   "ps [name ...]",
		Short: "Show processes and containers",
		Long: `A process row is a child this program detached (pid and exit from the reaper).
A container row is one Compose service.
A row with shape - is a start/stop helper, not a process or a container.`,
		ValidArgsFunction: completeNames,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.RunPS(cmd.Context(), cat, args)
		},
	}
	var follow bool
	var tail int
	logsCmd := &cobra.Command{
		Use:   "logs [service] [name]",
		Short: "Show output for a service",
		Long: `logs <service> prints every launch row of that service.
logs <service> <name> uses the NAME column from ps.
--follow keeps reading. -f is the catalog file, not follow.
--tail -1 shows every line. A row with shape - runs its logs argv unchanged.`,
		ValidArgsFunction: completeNames,
		Args:              cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.RunLogs(cmd.Context(), cat, args, tail, follow, cmd.Flags().Changed("tail"))
		},
	}
	logsCmd.Flags().BoolVar(&follow, "follow", false, "keep reading until interrupted")
	logsCmd.Flags().IntVar(&tail, "tail", 100, "lines to show (-1 is all)")
	root.AddCommand(ps, logsCmd, newAutostartCmd(a, func() *catalog.File { return cat }, func() string { return catPath }))
	return root
}

func newAutostartCmd(a *App, cat func() *catalog.File, catalogFile func() string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "autostart",
		Short: "Start services flagged autostart (local only)",
		Long: `Starts every catalog service with autostart: true, plus their requires,
the same way as up --local. No VIP, Serve, advertise, or ACL writes.

On macOS, install writes one login LaunchAgent that runs this command.
The agent is one-shot (no KeepAlive): stop leaves the process down until
the next up, restart, or login.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.RunAutostart(cmd.Context(), cat())
		},
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "install",
		Short: "Install the macOS login agent (snapshots PATH and catalog path)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.RunAutostartInstall(catalogFile())
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "uninstall",
		Short: "Remove the macOS login agent",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return lifecycle.UninstallLoginAgent()
		},
	})
	return cmd
}

func reapMain(args []string) {
	if err := lifecycle.Reap(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// execute is a seam for tests that avoid fang.
func execute(ctx context.Context, root *cobra.Command) error {
	root.SetContext(ctx)
	return root.Execute()
}
