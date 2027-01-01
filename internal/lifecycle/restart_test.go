package lifecycle

import (
	"testing"

	"github.com/nilox94/tscatalog/internal/catalog"
)

func TestDecide(t *testing.T) {
	down := Report{Bind: "down", Local: "down", OK: false}
	downUnapproved := Report{Bind: "down", Local: "down", Host: "not-approved / ready", OK: false}
	downDraining := Report{Bind: "down", Local: "down", Host: "approved / draining", OK: false}
	wedged := Report{Bind: ":8080", Local: "500", OK: false}
	wedgedUnapproved := Report{Bind: ":8080", Local: "500", Host: "not-approved / ready", OK: false}
	healthy := Report{Bind: ":8080", Local: "tcp", Host: "approved / ready", OK: true}
	unapproved := Report{Bind: ":8080", Local: "tcp", Host: "not-approved / ready", OK: false}
	draining := Report{Bind: ":8080", Local: "200", Host: "approved / draining", OK: false}

	withLaunch := catalog.Service{
		Name:   "web",
		Local:  "http://127.0.0.1:8080",
		Launch: catalog.Launch{{Start: []string{"run"}}},
	}
	withCheck := withLaunch
	withCheck.Check.Expect = []int{200}
	noLaunch := catalog.Service{Name: "web", Local: "http://127.0.0.1:8080"}

	cases := []struct {
		name   string
		svc    catalog.Service
		rep    Report
		owned  bool
		action Action
		note   string
	}{
		{name: "down starts", svc: withLaunch, rep: down, action: ActionStart},
		{name: "down not approved", svc: withLaunch, rep: downUnapproved, note: "host is not-approved; restart will not fix it"},
		{name: "down draining", svc: withLaunch, rep: downDraining, note: "host is draining; restart will not fix it"},
		{name: "unhealthy not approved", svc: withCheck, rep: wedgedUnapproved, owned: true, note: "host is not-approved; restart will not fix it"},
		{name: "down without launch", svc: noLaunch, rep: down, note: "no launch in catalog"},
		{name: "owned wedge restarts", svc: withCheck, rep: wedged, owned: true, action: ActionRestart},
		{name: "healthy bind unhealthy public owned restarts", svc: withCheck, rep: Report{Bind: ":8080", Local: "tcp", Host: "approved / ready", OK: false}, owned: true, action: ActionRestart},
		{name: "bind error uses local note", svc: withLaunch, rep: Report{Bind: "error", Local: "parse error", OK: false}, note: "parse error"},
		{name: "bind error empty local", svc: withLaunch, rep: Report{Bind: "error", Local: "", OK: false}, note: "bad local address"},
		{name: "foreign wedge", svc: withCheck, rep: wedged, note: "something else holds http://127.0.0.1:8080"},
		{name: "healthy", svc: withLaunch, rep: healthy, note: "local process is healthy"},
		{name: "not approved", svc: withLaunch, rep: unapproved, note: "host is not-approved; restart will not fix it"},
		{name: "draining", svc: withCheck, rep: draining, note: "host is draining; restart will not fix it"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Decide(tc.svc, tc.rep, tc.owned)
			if got.Action != tc.action || got.Note != tc.note {
				t.Fatalf("got action=%d note=%q", got.Action, got.Note)
			}
		})
	}
}

func TestDecideRestartsWhenLocalHealthyButPublicBadAndOwned(t *testing.T) {
	s := catalog.Service{
		Name:   "web",
		Local:  "http://127.0.0.1:8080",
		Check:  catalog.Check{Expect: []int{200}},
		Launch: catalog.Launch{{Start: []string{"run"}}},
	}
	rep := Report{Bind: ":8080", Local: "tcp", Host: "approved / ready", OK: false}
	got := Decide(s, rep, true)
	if got.Action != ActionRestart || got.Note != "" {
		t.Fatalf("got action=%d note=%q", got.Action, got.Note)
	}
}

func TestDecideForeignWedgeWhenNotOwned(t *testing.T) {
	s := catalog.Service{
		Name:   "helper",
		Local:  "http://127.0.0.1:8080",
		Launch: catalog.Launch{{Start: []string{"install"}}},
	}
	m, _, _, _, _, _ := fxNewManager()
	got := Decide(s, Report{Bind: ":8080", Local: "500", OK: false}, m.CatalogOwns(s))
	if got.Action != ActionNone || got.Note != "something else holds http://127.0.0.1:8080" {
		t.Fatalf("got action=%d note=%q", got.Action, got.Note)
	}
}
