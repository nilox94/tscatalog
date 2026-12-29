package catalog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHasAll(t *testing.T) {
	if !HasAll([]string{"a", "b", "c"}, []string{"b", "a"}) {
		t.Fatal("subset should match")
	}
	if HasAll([]string{"a"}, []string{"a", "b"}) {
		t.Fatal("missing element")
	}
	if !HasAll(nil, nil) || !HasAll([]string{"x"}, nil) {
		t.Fatal("empty want is true")
	}
}

func TestFileNames(t *testing.T) {
	f := &File{
		Endpoint: DefaultEndpoint,
		Services: []Service{
			{Name: "web", Local: "http://127.0.0.1:8080"},
			{Name: "foo.bar", Local: "http://127.0.0.1:8081"},
		},
	}
	got := f.Names()
	if len(got) != 2 || got[0] != "svc:web" || got[1] != "svc:foo-bar" {
		t.Fatalf("names %v", got)
	}
}

func TestExpandForRuntimeAllTopoOrder(t *testing.T) {
	f := &File{
		Endpoint: DefaultEndpoint,
		Services: []Service{
			{Name: "c", Local: "http://127.0.0.1:3", Requires: []string{"a"}, Launch: Launch{{Start: []string{"c"}}}},
			{Name: "b", Local: "http://127.0.0.1:2", Launch: Launch{{Start: []string{"b"}}}},
			{Name: "a", Local: "http://127.0.0.1:1", Launch: Launch{{Start: []string{"a"}}}},
		},
	}
	got, err := f.ExpandForRuntime(nil)
	if err != nil {
		t.Fatal(err)
	}
	wantOrder := []string{"a", "c", "b"}
	if len(got) != 3 || names(got)[0] != wantOrder[0] || names(got)[1] != wantOrder[1] || names(got)[2] != wantOrder[2] {
		t.Fatalf("topo order = %v want %v", names(got), wantOrder)
	}
	again, err := f.ExpandForRuntime(nil)
	if err != nil {
		t.Fatal(err)
	}
	if names(again)[0] != wantOrder[0] || names(again)[1] != wantOrder[1] || names(again)[2] != wantOrder[2] {
		t.Fatalf("not deterministic: %v vs %v", names(got), names(again))
	}
}

func TestExpandForRuntimeUnknownRequire(t *testing.T) {
	f := &File{
		Services: []Service{
			{Name: "app", Local: "http://127.0.0.1:1", Requires: []string{"ghost"}, Launch: Launch{{Start: []string{"x"}}}},
		},
	}
	_, err := f.ExpandForRuntime(nil)
	if err == nil || !strings.Contains(err.Error(), `requires unknown service "ghost"`) {
		t.Fatalf("err %v", err)
	}
}

func TestValidateRequiresCycle(t *testing.T) {
	f := &File{
		Endpoint: DefaultEndpoint,
		Services: []Service{
			{Name: "a", Local: "http://127.0.0.1:1", Requires: []string{"b"}, Launch: Launch{{Start: []string{"a"}}}},
			{Name: "b", Local: "http://127.0.0.1:2", Requires: []string{"a"}, Launch: Launch{{Start: []string{"b"}}}},
		},
	}
	if err := f.Validate(); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("err %v", err)
	}
}

func TestJoinURL(t *testing.T) {
	cases := []struct{ base, path, want string }{
		{"https://x.test", "/p", "https://x.test/p"},
		{"https://x.test/", "/p", "https://x.test/p"},
		{"https://x.test///", "/p/q", "https://x.test/p/q"},
		{"http://127.0.0.1:8080", "", "http://127.0.0.1:8080"},
		{"https://h/", "", "https://h"},
	}
	for _, tc := range cases {
		if got := JoinURL(tc.base, tc.path); got != tc.want {
			t.Fatalf("JoinURL(%q, %q) = %q want %q", tc.base, tc.path, got, tc.want)
		}
	}
}

func TestLaunchIDFind(t *testing.T) {
	l := Launch{
		{Name: "api", Start: []string{"api"}},
		{Start: []string{"sleep"}, Detach: true},
	}
	if l[0].ID(0) != "api" {
		t.Fatalf("named id %q", l[0].ID(0))
	}
	if l[1].ID(1) != "1" {
		t.Fatalf("index id %q", l[1].ID(1))
	}
	i, spec, err := l.Find("api")
	if err != nil || i != 0 || spec.Name != "api" {
		t.Fatalf("find by name: i=%d spec=%+v err=%v", i, spec, err)
	}
	i, spec, err = l.Find("1")
	if err != nil || i != 1 || !spec.Detach {
		t.Fatalf("find by index: i=%d spec=%+v err=%v", i, spec, err)
	}
	if _, _, err := l.Find("nope"); err == nil || !strings.Contains(err.Error(), `unknown "nope"`) {
		t.Fatalf("find miss err %v", err)
	}
}

func TestComposeSource(t *testing.T) {
	explicit := LaunchSpec{
		Kind:     string(KindCompose),
		Services: []string{"app"},
		Files:    []string{"compose.yml"},
		Start:    []string{"ignored"},
	}
	svc, files, project, err := explicit.ComposeSource()
	if err != nil || project != "" || len(svc) != 1 || svc[0] != "app" || files[0] != "compose.yml" {
		t.Fatalf("explicit %+v files=%v project=%q err=%v", svc, files, project, err)
	}

	argv := LaunchSpec{Start: []string{"docker", "compose", "-f", "stack.yml", "up", "-d", "worker"}}
	svc, files, project, err = argv.ComposeSource()
	if err != nil || project != "" || files[0] != "stack.yml" || svc[0] != "worker" {
		t.Fatalf("argv %+v files=%v project=%q err=%v", svc, files, project, err)
	}

	proc := LaunchSpec{Start: []string{"sleep", "1"}, Detach: true}
	if _, _, _, err := proc.ComposeSource(); err == nil || !strings.Contains(err.Error(), "not compose") {
		t.Fatalf("process compose err %v", err)
	}
}

func TestConfigDirDefaultHome(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".config", "tscatalog")
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}