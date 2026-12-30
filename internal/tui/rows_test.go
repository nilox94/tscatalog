package tui

import (
	"testing"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/lifecycle"
)

func TestOrderPutsPublishedFailuresFirst(t *testing.T) {
	rows := []Row{
		svc("api", true, true),
		svc("stack", false, false),
		svc("web", true, false),
	}
	rows[2].Report.Bind = "down"
	got := order(rows, "")
	if names(got) != "web,api,stack" {
		t.Fatalf("order = %s", names(got))
	}
	if !needsRestart(got[0]) || needsRestart(got[1]) || !needsRestart(got[2]) {
		t.Fatalf("restart set = %v %v %v", needsRestart(got[0]), needsRestart(got[1]), needsRestart(got[2]))
	}
}

func TestNeedsRestartFalseWhenNotFreshOrNoLaunch(t *testing.T) {
	row := svc("web", true, false)
	row.Fresh = false
	if needsRestart(row) {
		t.Fatal("stale row")
	}
	row = svc("web", true, false)
	row.Service.Launch = nil
	if needsRestart(row) {
		t.Fatal("no launch")
	}
}

func TestNeedsRestartSkipsUnpublishedUnlessDownAndActionable(t *testing.T) {
	up := catalog.Service{Name: "stack", Unpublished: true, Local: "http://127.0.0.1:1", Launch: catalog.Launch{{Start: []string{"x"}}}}
	rep := lifecycle.Report{Bind: ":9", OK: true}
	if needsRestart(Row{Service: up, Report: rep, Fresh: true, Owned: true}) {
		t.Fatal("unpublished bind up")
	}
	down := catalog.Service{Name: "stack", Unpublished: true, Local: "http://127.0.0.1:1", Launch: catalog.Launch{{Start: []string{"x"}}}}
	repDown := lifecycle.Report{Bind: "down", OK: false}
	if !needsRestart(Row{Service: down, Report: repDown, Fresh: true, Owned: true}) {
		t.Fatal("unpublished down should restart when owned")
	}
}

func TestNeedsRestartPublishedSkipsNotOwnedPortHolder(t *testing.T) {
	row := svc("api", true, false)
	row.Owned = false
	row.Report = lifecycle.Report{Bind: ":8080", Local: "busy", OK: false}
	if needsRestart(row) {
		t.Fatal("foreign holder")
	}
}

func TestOrderFiltersByNameAndVIP(t *testing.T) {
	web := svc("web", true, true)
	api := svc("api.internal", true, true)
	api.Service.VIP = "api"
	got := order([]Row{web, api}, "api")
	if names(got) != "api.internal" {
		t.Fatalf("got %s", names(got))
	}
}

func svc(name string, published, ok bool) Row {
	s := catalog.Service{
		Name:        name,
		Local:       "http://127.0.0.1:8080",
		Unpublished: !published,
		Launch:      catalog.Launch{{Start: []string{"run"}}},
	}
	rep := lifecycle.Report{Name: name, Bind: ":8080", Local: "tcp", Host: "approved / ready", OK: ok}
	if !ok {
		rep.Bind = "down"
		rep.Local = "down"
	}
	return Row{Service: s, Report: rep, Fresh: true, Owned: true}
}

func names(rows []Row) string {
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = row.Service.Name
	}
	return join(out)
}

func join(parts []string) string {
	if len(parts) == 0 {
		return ""
	}
	s := parts[0]
	for _, p := range parts[1:] {
		s += "," + p
	}
	return s
}
