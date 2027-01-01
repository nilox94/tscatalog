package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"tailscale.com/client/tailscale/v2"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/lifecycle"
	"github.com/nilox94/tscatalog/internal/policy"
	"github.com/nilox94/tscatalog/internal/style"
)

func shortNames(cat *catalog.File) []string {
	out := make([]string, len(cat.Services))
	for i, s := range cat.Services {
		out[i] = s.Name
	}
	return out
}

func selectServices(cat *catalog.File, names []string) ([]catalog.Service, error) {
	if len(names) == 0 {
		return cat.Services, nil
	}
	out := make([]catalog.Service, 0, len(names))
	for _, name := range names {
		s, ok := cat.Lookup(name)
		if !ok {
			return nil, fmt.Errorf("unknown service %q (catalog: %s)", name, strings.Join(shortNames(cat), ", "))
		}
		out = append(out, s)
	}
	return out, nil
}

func catalogIDs(cat *catalog.File, names []string) ([]string, error) {
	svcs, err := selectServices(cat, names)
	if err != nil || len(names) == 0 {
		return nil, err
	}
	out := make([]string, len(svcs))
	for i, s := range svcs {
		out[i] = s.Name
	}
	return out, nil
}

func bindOK(value string) bool {
	return value != "" && value != "down" && value != "error"
}

func policyplan(cat *catalog.File, acl *tailscale.ACL) []policy.Change {
	return policy.ComputePlan(policy.FromCatalog(cat), acl).Changes
}

func field(w io.Writer, key, value string) {
	fmt.Fprintf(w, "  %s%s\n", style.Faint(fmt.Sprintf("%-10s", key)), value)
}

func sortedEndpointKeys(endpoints map[string]string) []string {
	keys := make([]string, 0, len(endpoints))
	for k := range endpoints {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func listServeTarget(ep catalog.ServeService, endpoint string) string {
	if v := ep.Endpoints[endpoint]; v != "" {
		return v
	}
	for _, k := range sortedEndpointKeys(ep.Endpoints) {
		return k + "→" + ep.Endpoints[k]
	}
	return ""
}

func describeServeText(ep catalog.ServeService, endpoint string) string {
	if v := ep.Endpoints[endpoint]; v != "" {
		return endpoint + " → " + v
	}
	keys := sortedEndpointKeys(ep.Endpoints)
	if len(keys) == 0 {
		return ""
	}
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+" → "+ep.Endpoints[k])
	}
	return strings.Join(parts, "; ")
}

func printShow(w io.Writer, s catalog.Service, endpoint string, api tailscale.Service, serve *catalog.ServeFile, suffix, approval string, launchRows []lifecycle.LaunchStatus) {
	fmt.Fprintln(w, style.Bold(s.Name))
	field(w, "svc", s.SVCName())
	if s.TailscaleLabel() != s.Name {
		field(w, "vip", s.TailscaleLabel())
	}
	if s.DisplayName != "" {
		field(w, "display", s.DisplayName)
	}
	if s.Comment != "" {
		field(w, "comment", s.Comment)
	}
	if len(s.Requires) > 0 {
		field(w, "requires", strings.Join(s.Requires, ", "))
	}
	if s.Unpublished {
		field(w, "publish", style.Faint("loopback only (unpublished)"))
	}
	if s.Autostart {
		field(w, "autostart", "login")
	}
	url := "https://" + s.TailscaleLabel() + ".<tailnet>.ts.net"
	if suffix != "" {
		url = "https://" + s.TailscaleLabel() + "." + suffix
	}
	field(w, "url", style.Faint(url))
	field(w, "catalog", endpoint+" → "+s.Local)

	if api.Name == "" {
		field(w, "api", style.Faint("(not defined)"))
	} else {
		ports := strings.Join(api.Ports, ",")
		if ports == "" {
			ports = "-"
		}
		addrs := strings.Join(api.Addrs, ", ")
		if addrs == "" {
			field(w, "api", "ports="+ports)
		} else {
			field(w, "api", fmt.Sprintf("ports=%s  addrs=%s", ports, addrs))
		}
		if len(api.Tags) > 0 {
			field(w, "tags", strings.Join(api.Tags, ", "))
		}
	}

	serveT := style.Faint("(not mapped)")
	if serve != nil {
		if ep, ok := serve.Services[s.SVCName()]; ok {
			if t := describeServeText(ep, endpoint); t != "" {
				serveT = t
			}
		}
	}
	field(w, "serve", serveT)
	if approval != "" {
		field(w, "host", style.Host(approval))
	}
	if table := lifecycle.FormatLaunchTable(launchRows); table != "" {
		fmt.Fprint(w, table)
	}
}

func (a *App) printURLs(ctx context.Context, cat *catalog.File) {
	suffix := a.TN.MagicSuffix(ctx)
	if suffix == "" {
		fmt.Fprintln(a.W, style.Faint("public: https://<label>.<tailnet>.ts.net"))
		return
	}
	fmt.Fprintln(a.W, style.Bold("public URLs"))
	for _, s := range cat.Services {
		if !s.Published() {
			continue
		}
		fmt.Fprintf(a.W, "  %s\n", style.Faint("https://"+s.TailscaleLabel()+"."+suffix))
	}
}

func publicBase(a *App, ctx context.Context, label string) string {
	suffix := a.TN.MagicSuffix(ctx)
	if suffix == "" {
		return ""
	}
	return "https://" + label + "." + suffix
}
