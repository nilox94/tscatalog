package lifecycle

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nilox94/tscatalog/internal/catalog"
)

func TestExpandHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := expandHome(""); got != "" {
		t.Fatalf("empty: %q", got)
	}
	if got := expandHome("~"); got != home {
		t.Fatalf("tilde: %q", got)
	}
	if got := expandHome("~/work"); got != filepath.Join(home, "work") {
		t.Fatalf("tilde slash: %q", got)
	}
	if got := expandHome("/abs"); got != "/abs" {
		t.Fatalf("abs: %q", got)
	}
}

func TestCommandUsesExpandedCwd(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	sub := filepath.Join(home, "svc")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	spec := catalog.LaunchSpec{Start: []string{"echo"}, Cwd: "~/svc"}
	if command(spec).Dir != sub {
		t.Fatalf("dir %q", command(spec).Dir)
	}
	spec2 := catalog.LaunchSpec{Stop: []string{"true"}, Cwd: "~/svc"}
	if commandStop(spec2).Dir != sub {
		t.Fatalf("stop dir %q", commandStop(spec2).Dir)
	}
}

func TestChildEnvironOmitsTSPrefix(t *testing.T) {
	t.Setenv("TS_API_KEY", "secret")
	t.Setenv("PLAIN", "ok")
	foundPlain, foundTS := false, false
	for _, kv := range childEnviron() {
		if kv == "PLAIN=ok" {
			foundPlain = true
		}
		if len(kv) >= 3 && kv[:3] == "TS_" {
			foundTS = true
		}
	}
	if !foundPlain || foundTS {
		t.Fatalf("plain=%v ts=%v", foundPlain, foundTS)
	}
}
