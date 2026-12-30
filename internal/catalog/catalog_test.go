package catalog

import (
	"os"
	"path/filepath"
	"testing"

	"tailscale.com/client/tailscale/v2"
)

func TestLoadAndServeConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "catalog.yaml")
	raw := []byte(`
endpoint: tcp:443
services:
  - name: web
    displayName: Example web UI
    local: http://127.0.0.1:8080
  - name: api
    local: http://127.0.0.1:8081
    comment: API
`)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if f.Endpoint != "tcp:443" {
		t.Fatalf("endpoint %q", f.Endpoint)
	}
	sc := f.ServeConfig()
	got := sc.Services["svc:web"].Endpoints["tcp:443"]
	if got != "http://127.0.0.1:8080" {
		t.Fatalf("serve mapping %q", got)
	}
	vips := f.VIPServices()
	if len(vips) != 2 {
		t.Fatalf("vips %d", len(vips))
	}
	want := tailscale.Service{
		Name:  "svc:web",
		Ports: []string{"tcp:443"},
	}
	if vips[0].Name != want.Name || !PortsEqual(vips[0].Ports, want.Ports) {
		t.Fatalf("vip[0] = %+v", vips[0])
	}
}

func TestRejectsInvalidDottedName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "catalog.yaml")
	raw := []byte(`
endpoint: tcp:443
services:
  - name: bad..name
    local: http://127.0.0.1:8080
`)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected invalid name error")
	}
}

func TestLoadDottedServiceName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "catalog.yaml")
	raw := []byte(`
endpoint: tcp:443
services:
  - name: foo.bar
    local: http://127.0.0.1:8080
`)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if f.Services[0].SVCName() != "svc:foo-bar" {
		t.Fatalf("svc name %q", f.Services[0].SVCName())
	}
}

func TestRejectsNonLoopback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "catalog.yaml")
	if err := os.WriteFile(path, []byte(`
services:
  - name: bad
    local: http://0.0.0.0:8080
`), 0o644); err != nil {
		t.Fatal(err)
	}
	want := `service "bad": local "http://0.0.0.0:8080": must bind loopback (127.0.0.1), not 0.0.0.0`
	if _, err := Load(path); err == nil || err.Error() != want {
		t.Fatalf("err %v want %q", err, want)
	}
}

func TestRejectsBarePortLocal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "catalog.yaml")
	if err := os.WriteFile(path, []byte(`
services:
  - name: bad
    local: "8080"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	want := `service "bad": local "8080": scheme must be http or https`
	if _, err := Load(path); err == nil || err.Error() != want {
		t.Fatalf("err %v want %q", err, want)
	}
}

func TestLookup(t *testing.T) {
	f, err := Load(filepath.Join("..", "..", "catalog.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	s, ok := f.Lookup("svc:web")
	if !ok || s.Name != "web" || s.Local != "http://127.0.0.1:8080" {
		t.Fatalf("lookup web: ok=%v %+v", ok, s)
	}
	if _, ok := f.Lookup("missing"); ok {
		t.Fatal("expected miss")
	}
}

func TestLookupVIPAndSVCLabel(t *testing.T) {
	f := &File{Services: []Service{
		{Name: "abc.xyz", VIP: "docs", Local: "http://127.0.0.1:8080"},
	}}
	for _, q := range []string{"abc.xyz", "docs", "svc:docs", "svc:abc.xyz"} {
		s, ok := f.Lookup(q)
		if !ok || s.Name != "abc.xyz" {
			t.Fatalf("lookup %q: ok=%v %+v", q, ok, s)
		}
	}
}

func TestRejectsDuplicateTailscaleLabel(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "catalog.yaml")
	raw := []byte(`
endpoint: tcp:443
services:
  - name: web
    local: http://127.0.0.1:8080
  - name: docs
    vip: web
    local: http://127.0.0.1:8081
`)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	want := `service "docs": tailscale label "web" already used by "web"`
	if _, err := Load(path); err == nil || err.Error() != want {
		t.Fatalf("err %v want %q", err, want)
	}
}

func TestAutostartRequiresLaunch(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "catalog.yaml")
	if err := os.WriteFile(path, []byte(`
endpoint: tcp:443
services:
  - name: web
    local: http://127.0.0.1:8080
    autostart: true
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected autostart without launch to fail")
	}
}

func TestAutostartNames(t *testing.T) {
	f := &File{
		Endpoint: DefaultEndpoint,
		Services: []Service{
			{Name: "web", Local: "http://127.0.0.1:8080", Launch: Launch{{Start: []string{"x"}}}},
			{Name: "api", Local: "http://127.0.0.1:8081", Autostart: true, Requires: []string{"db"}, Launch: Launch{{Start: []string{"y"}, Detach: true}}},
			{Name: "db", Local: "http://127.0.0.1:8082", Launch: Launch{{Start: []string{"z"}, Detach: true}}},
		},
	}
	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}
	names := f.AutostartNames()
	if len(names) != 1 || names[0] != "api" {
		t.Fatalf("autostart names %v", names)
	}
	got, err := f.ExpandForRuntime(names)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "db" || got[1].Name != "api" {
		t.Fatalf("runtime %v", []string{got[0].Name, got[1].Name})
	}
}

func TestExampleCatalog(t *testing.T) {
	f, err := Load(filepath.Join("..", "..", "catalog.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"web", "api", "worker", "edge"}
	if len(f.Services) != len(want) {
		t.Fatalf("got %d services", len(f.Services))
	}
	for i, name := range want {
		if f.Services[i].Name != name {
			t.Fatalf("services[%d]=%s want %s", i, f.Services[i].Name, name)
		}
	}
	worker := f.Services[2]
	if !worker.Unpublished || len(worker.Requires) != 1 || worker.Requires[0] != "api" {
		t.Fatalf("worker unpublished=%v requires=%v", worker.Unpublished, worker.Requires)
	}
	edge := f.Services[3].Launch[0]
	if edge.Kind != string(KindCompose) || len(edge.Files) != 1 || edge.Files[0] != "compose.yaml" {
		t.Fatalf("edge launch kind=%s files=%v", edge.Kind, edge.Files)
	}
}
