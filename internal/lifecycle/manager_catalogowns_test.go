package lifecycle

import (
	"testing"

	"github.com/nilox94/tscatalog/internal/catalog"
)

func TestCatalogOwnsLiveProcess(t *testing.T) {
	m, procs, _, _, _, _ := fxNewManager()
	s := catalog.Service{Name: "p", Launch: catalog.Launch{fxProcessLaunch("sleep")}}
	procs.setAlive("p", 0, true)
	if !m.CatalogOwns(s) {
		t.Fatal("expected owned")
	}
}

func TestCatalogOwnsDeadProcess(t *testing.T) {
	m, _, _, _, _, _ := fxNewManager()
	s := catalog.Service{Name: "dead", Launch: catalog.Launch{fxProcessLaunch("sleep")}}
	if m.CatalogOwns(s) {
		t.Fatal("dead detach is not owned")
	}
}

func TestCatalogOwnsExternalWithStopArgv(t *testing.T) {
	m, _, _, _, _, _ := fxNewManager()
	s := catalog.Service{Launch: catalog.Launch{fxExternalLaunch([]string{"up"}, []string{"down"})}}
	if !m.CatalogOwns(s) {
		t.Fatal("external with stop counts")
	}
}

func TestCatalogOwnsExternalWithoutStopArgv(t *testing.T) {
	m, _, _, _, _, _ := fxNewManager()
	s := catalog.Service{Launch: catalog.Launch{{Start: []string{"install"}}}}
	if m.CatalogOwns(s) {
		t.Fatal("external without stop is not owned")
	}
}

func TestCatalogOwnsCompose(t *testing.T) {
	m, _, _, _, _, _ := fxNewManager()
	s := catalog.Service{Launch: catalog.Launch{{Start: []string{"docker", "compose", "up", "-d"}}}}
	if !m.CatalogOwns(s) {
		t.Fatal("compose always owned")
	}
}

func TestCatalogOwnsNoLaunch(t *testing.T) {
	m, _, _, _, _, _ := fxNewManager()
	if m.CatalogOwns(catalog.Service{Name: "empty"}) {
		t.Fatal("no launch")
	}
}
