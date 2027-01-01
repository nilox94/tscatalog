package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"tailscale.com/client/tailscale/v2"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/lifecycle"
	"github.com/nilox94/tscatalog/internal/ops"
	"github.com/nilox94/tscatalog/internal/style"
	"github.com/nilox94/tscatalog/internal/syncer"
)

func (a *App) RunPlan(ctx context.Context, cat *catalog.File) error {
	api, serve, err := a.TN.Snapshot(ctx, true, true)
	if err != nil {
		return err
	}
	p := syncer.ComputePlan(cat, api, serve)
	acl, err := a.TN.ACL(ctx)
	if err != nil {
		fmt.Fprintf(a.Errw, "note: ACL unavailable: %v\n", err)
	} else {
		p.Policy = policyplan(cat, acl)
	}
	syncer.FprintPlan(a.W, p)
	a.printURLs(ctx, cat)
	return nil
}

func (a *App) RunApply(ctx context.Context, cat *catalog.File, opts syncer.Options) error {
	if err := a.TN.Apply(ctx, cat, opts, a.W); err != nil {
		return err
	}
	if !opts.DryRun {
		a.printURLs(ctx, cat)
	}
	return nil
}

func (a *App) RunList(ctx context.Context, cat *catalog.File) error {
	have, serve, err := a.TN.Snapshot(ctx, true, true)
	if err != nil {
		fmt.Fprintf(a.Errw, "note: %v\n", err)
	}
	byName := map[string][]string{}
	for _, s := range have {
		byName[s.Name] = s.Ports
	}
	fmt.Fprintf(a.W, "%-14s %-10s %-28s %s\n", "SERVICE", "API PORTS", "SERVE", "URL")
	suffix := a.TN.MagicSuffix(ctx)
	for _, s := range cat.Services {
		apiPorts := "-"
		if p := byName[s.SVCName()]; len(p) > 0 {
			apiPorts = strings.Join(p, ",")
		}
		serveT := "-"
		if serve != nil {
			if ep, ok := serve.Services[s.SVCName()]; ok {
				serveT = listServeTarget(ep, cat.Endpoint)
			}
		}
		url := "https://" + s.TailscaleLabel() + ".<tailnet>.ts.net"
		if suffix != "" {
			url = "https://" + s.TailscaleLabel() + "." + suffix
		}
		serveCell := fmt.Sprintf("%-28s", serveT)
		if serveT == "-" {
			serveCell = style.Faint(serveCell)
		}
		fmt.Fprintf(
			a.W, "%s %s %s %s\n",
			style.Bold(fmt.Sprintf("%-14s", s.Name)),
			fmt.Sprintf("%-10s", apiPorts),
			serveCell,
			style.Faint(url),
		)
	}
	return nil
}

func (a *App) RunDescribe(ctx context.Context, cat *catalog.File, names []string) error {
	svcs := cat.Services
	if len(names) > 0 {
		svcs = make([]catalog.Service, 0, len(names))
		for _, name := range names {
			s, ok := cat.Lookup(name)
			if !ok {
				return fmt.Errorf("unknown service %q (catalog: %s)", name, strings.Join(shortNames(cat), ", "))
			}
			svcs = append(svcs, s)
		}
	}

	have, serve, err := a.TN.Snapshot(ctx, true, true)
	if err != nil {
		fmt.Fprintf(a.Errw, "note: live overlay unavailable: %v\n", err)
	}
	byName := map[string]tailscale.Service{}
	for _, s := range have {
		byName[s.Name] = s
	}
	suffix := a.TN.MagicSuffix(ctx)
	comp, dialErr := a.LC.DialCompose(ctx, svcs)

	for i, s := range svcs {
		if i > 0 {
			fmt.Fprintln(a.W)
		}
		approval, unavailable := a.TN.ListHosts(ctx, s.SVCName())
		if unavailable {
			approval = "(approval unavailable)"
		}
		rows := a.LC.LaunchStatuses(ctx, s, comp, dialErr)
		printShow(a.W, s, cat.Endpoint, byName[s.SVCName()], serve, suffix, approval, rows)
	}
	return nil
}

func (a *App) RunRuntime(ctx context.Context, cat *catalog.File, names []string) error {
	svcs, err := cat.ExpandForRuntime(names)
	if err != nil {
		return err
	}
	ctx, err = a.LC.Prepare(ctx, svcs)
	if err != nil {
		return err
	}
	var first error
	for _, s := range svcs {
		if err := a.LC.Start(ctx, s, a.W); err != nil {
			fmt.Fprintln(a.Errw, err)
			if first == nil {
				first = err
			}
		}
	}
	return first
}

func (a *App) RunStop(ctx context.Context, cat *catalog.File, names []string) error {
	svcs, err := selectServices(cat, names)
	if err != nil {
		return err
	}
	ctx, err = a.LC.Prepare(ctx, svcs)
	if err != nil {
		return err
	}
	var first error
	for _, s := range svcs {
		if err := a.LC.Stop(ctx, s, a.W); err != nil {
			fmt.Fprintln(a.Errw, err)
			if first == nil {
				first = err
			}
		}
	}
	return first
}

func (a *App) RunUp(ctx context.Context, cat *catalog.File, names []string, publish, prune, resetNode bool) error {
	if err := a.RunRuntime(ctx, cat, names); err != nil {
		return err
	}
	if publish {
		ids, err := catalogIDs(cat, names)
		if err != nil {
			return err
		}
		opts := syncer.Options{
			Tailnet: true, Host: true, Advertise: true, Policy: true, Names: ids,
			Prune: prune, ResetNode: resetNode,
		}
		if err := a.RunApply(ctx, cat, opts); err != nil {
			return err
		}
	}
	return a.RunHealth(ctx, cat, names)
}

func (a *App) RunRestart(ctx context.Context, cat *catalog.File, names []string) error {
	if len(names) == 0 {
		names = shortNames(cat)
	}
	pub := republishPrinter{a: a}
	_, first := ops.RestartAndPublish(ctx, cat, names, a.Local, pub, a.W, a.Errw)
	return first
}

type republishPrinter struct {
	a *App
}

func (p republishPrinter) Republish(ctx context.Context, cat *catalog.File, names []string, w io.Writer) error {
	if err := p.a.Pub.Republish(ctx, cat, names, w); err != nil {
		return err
	}
	p.a.printURLs(ctx, cat)
	return nil
}

func (a *App) RunHealth(ctx context.Context, cat *catalog.File, names []string) error {
	svcs, err := cat.ExpandForRuntime(names)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.W, "%-14s %-8s %-10s %-10s %s\n", "SERVICE", "BIND", "LOCAL", "PUBLIC", "HOST")
	var failed int
	for _, s := range svcs {
		host := "-"
		if s.Published() {
			if summary, unavailable := a.TN.ListHosts(ctx, s.SVCName()); !unavailable {
				host = summary
			}
		} else {
			host = "local"
		}
		pub := publicBase(a, ctx, s.TailscaleLabel())
		if !s.Published() {
			pub = ""
		}
		r := a.LC.Probe(ctx, s, pub, host)
		fmt.Fprintf(
			a.W, "%s %s %s %s %s\n",
			fmt.Sprintf("%-14s", r.Name),
			style.Probe(8, r.Bind, bindOK(r.Bind)),
			style.Probe(10, r.Local, lifecycle.ValueOK(r.Local, s.Check.LocalExpect())),
			style.Probe(10, r.Public, lifecycle.ValueOK(r.Public, s.Check.PublicExpect())),
			style.Host(r.Host),
		)
		if !r.OK {
			failed++
		}
	}
	if failed == 0 {
		return nil
	}
	return fmt.Errorf("%d service(s) unhealthy", failed)
}

func (a *App) RunPS(ctx context.Context, cat *catalog.File, names []string) error {
	svcs, err := selectServices(cat, names)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	comp, dialErr := a.LC.DialCompose(ctx, svcs)
	for _, s := range svcs {
		for _, spec := range s.Launch {
			for _, warning := range spec.Warnings() {
				fmt.Fprintf(a.W, "%s: %s\n", s.Name, warning)
			}
		}
	}
	var rows []lifecycle.LaunchStatus
	for _, s := range svcs {
		rows = append(rows, a.LC.LaunchStatuses(ctx, s, comp, dialErr)...)
	}
	fmt.Fprint(a.W, lifecycle.FormatPS(rows))
	return nil
}

func (a *App) RunLogs(ctx context.Context, cat *catalog.File, args []string, tail int, follow, tailSet bool) error {
	if len(args) == 0 {
		return fmt.Errorf("logs needs a catalog service")
	}
	s, ok := cat.Lookup(args[0])
	if !ok {
		return fmt.Errorf("unknown service %q (catalog: %s)", args[0], strings.Join(shortNames(cat), ", "))
	}
	which := ""
	if len(args) > 1 {
		which = args[1]
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	comp, err := a.LC.DialCompose(ctx, []catalog.Service{s})
	if err != nil {
		return err
	}
	return a.LC.Logs(ctx, s, which, tail, follow, tailSet, a.Out, comp)
}

func (a *App) RunAutostart(ctx context.Context, cat *catalog.File) error {
	names := cat.AutostartNames()
	if len(names) == 0 {
		fmt.Fprintln(a.Errw, "no services with autostart: true")
		return nil
	}
	return a.RunUp(ctx, cat, names, false, false, false)
}

func (a *App) RunAutostartInstall(catalogFile string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	logf, err := lifecycle.AutostartLogPath()
	if err != nil {
		return err
	}
	pathEnv := os.Getenv("PATH")
	if err := lifecycle.InstallLoginAgent(lifecycle.LoginAgent{
		Executable: exe,
		Catalog:    catalogFile,
		Path:       pathEnv,
		Log:        logf,
	}); err != nil {
		return err
	}
	fmt.Fprintf(a.W, "installed %s (PATH and TSCATALOG_CATALOG snapshotted)\n", lifecycle.AgentLabel)
	return nil
}
