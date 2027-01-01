package catalog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestPortsEqualMatchesDuplicateNormalizedPorts(t *testing.T) {
	a := []string{"443", "tcp:443"}
	b := []string{"tcp:443", "443"}
	if !PortsEqual(a, b) {
		t.Fatal("duplicate normalized ports must still compare equal")
	}
}

func TestPortsEqualTreats443AndTCP443AsSamePort(t *testing.T) {
	if !PortsEqual([]string{"443"}, []string{"tcp:443"}) {
		t.Fatal("normalized ports must match for VIP unchanged detection")
	}
	if PortsEqual([]string{"443"}, []string{"tcp:8443"}) {
		t.Fatal("different ports must not match")
	}
}

func TestHostTagsOmitWhenAutoApproveHostUnset(t *testing.T) {
	f := &File{Access: Access{}}
	if got := f.HostTags(); got != nil {
		t.Fatalf("tags %v want nil", got)
	}
}

func TestVIPServiceOmitsTagsWhenHostUntagged(t *testing.T) {
	s := Service{Name: "web", Local: "http://127.0.0.1:8080"}
	vip := s.VIPService("tcp:443", nil)
	if len(vip.Tags) != 0 {
		t.Fatalf("tags %v", vip.Tags)
	}
}

func TestHasAllRequiresEveryWantedTagForVIPUpdate(t *testing.T) {
	if HasAll([]string{"tag:a"}, []string{"tag:a", "tag:b"}) {
		t.Fatal("missing catalog host tag must force VIP update")
	}
}

func TestLaunchEmptyScalarClearsLaunch(t *testing.T) {
	var l Launch
	if err := l.UnmarshalYAML(&yaml.Node{Kind: yaml.ScalarNode, Value: ""}); err != nil {
		t.Fatal(err)
	}
	if l != nil {
		t.Fatal("empty scalar should clear launch")
	}
}

func TestLaunchNullYAMLClearsLaunch(t *testing.T) {
	var l Launch
	if err := l.UnmarshalYAML(&yaml.Node{Tag: "!!null"}); err != nil {
		t.Fatal(err)
	}
	if l != nil {
		t.Fatalf("null launch %+v", l)
	}
}

func TestLaunchExplicitComposeRejectsStartArgv(t *testing.T) {
	if _, err := loadService(t, "      kind: compose\n      services: [app]\n      start: [x]\n"); err == nil || !strings.Contains(err.Error(), `kind compose does not use start`) {
		t.Fatalf("err %v", err)
	}
}

func TestLaunchExternalRejectsComposeFields(t *testing.T) {
	if _, err := loadService(t, "      start: [helper]\n      services: [db]\n"); err == nil || !strings.Contains(err.Error(), `kind external does not use services`) {
		t.Fatalf("err %v", err)
	}
}

func TestLaunchRejectsEmptyComposeServiceName(t *testing.T) {
	if _, err := loadService(t, "      kind: compose\n      services: [\"\"]\n"); err == nil || !strings.Contains(err.Error(), `service ""`) {
		t.Fatalf("err %v", err)
	}
}

func TestLaunchRejectsEmptyComposeFile(t *testing.T) {
	if _, err := loadService(t, "      kind: compose\n      services: [app]\n      files: [\"\"]\n"); err == nil || !strings.Contains(err.Error(), "empty file") {
		t.Fatalf("err %v", err)
	}
}

func TestLaunchRejectsAllDigitName(t *testing.T) {
	if _, err := loadService(t, "      name: \"42\"\n      start: [sleep]\n      detach: true\n"); err == nil || !strings.Contains(err.Error(), `name "42"`) {
		t.Fatalf("err %v", err)
	}
}

func TestComposeUpRejectsTooFewTokens(t *testing.T) {
	if _, _, _, ok := composeUp([]string{"docker", "compose"}); ok {
		t.Fatal("missing up is not compose")
	}
}

func TestComposeUpRejectsMissingFlagValue(t *testing.T) {
	if _, _, _, ok := composeUp([]string{"docker", "compose", "-f", "up"}); ok {
		t.Fatal("missing file after -f is not compose")
	}
	if _, _, _, ok := composeUp([]string{"docker", "compose", "-p", "up"}); ok {
		t.Fatal("missing project after -p is not compose")
	}
}

func TestComposeUpRejectsSecondProjectName(t *testing.T) {
	_, _, _, ok := composeUp([]string{"docker", "compose", "-p", "a", "-p", "b", "up"})
	if ok {
		t.Fatal("two project names invalid")
	}
}

func TestLaunchFindRejectsOutOfRangeIndex(t *testing.T) {
	l := Launch{{Start: []string{"a"}}}
	if _, _, err := l.Find("1"); err == nil || !strings.Contains(err.Error(), `unknown "1"`) {
		t.Fatalf("err %v", err)
	}
}

func TestLaunchFindByDecimalIndexRequiresCanonicalDigits(t *testing.T) {
	l := Launch{
		{Start: []string{"a"}},
		{Start: []string{"b"}, Detach: true},
	}
	if _, _, err := l.Find("01"); err == nil || !strings.Contains(err.Error(), `unknown "01"`) {
		t.Fatalf("leading-zero index err %v", err)
	}
	i, spec, err := l.Find("1")
	if err != nil || i != 1 || !spec.Detach {
		t.Fatalf("index 1: i=%d spec=%+v err=%v", i, spec, err)
	}
}

func TestLaunchWarningsOnlyForExternalWithoutStatusLogs(t *testing.T) {
	proc := LaunchSpec{Start: []string{"sleep"}, Detach: true}
	if got := proc.Warnings(); got != nil {
		t.Fatalf("process warnings %v", got)
	}
}

func TestResolvePathPrefersEnvOverMissingXDGFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "only-env.yaml")
	t.Setenv("TSCATALOG_CATALOG", missing)
	cfg := filepath.Join(t.TempDir(), "xdg")
	t.Setenv("XDG_CONFIG_HOME", cfg)
	xdgFile := filepath.Join(cfg, "tscatalog", DefaultFilename)
	if err := os.MkdirAll(filepath.Dir(xdgFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(xdgFile, []byte("services:\n  - name: x\n    local: http://127.0.0.1:1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ResolvePath("")
	if err != nil {
		t.Fatal(err)
	}
	if got != missing {
		t.Fatalf("got %q want env %q", got, missing)
	}
}
