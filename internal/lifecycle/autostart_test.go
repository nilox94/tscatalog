package lifecycle

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestPlistExactContentOmitsKeepAlive(t *testing.T) {
	a := LoginAgent{
		Executable: "/usr/local/bin/tscatalog",
		Catalog:    "/Users/me/.config/tscatalog/catalog.yaml",
		Path:       "/opt/homebrew/bin:/usr/bin:/bin",
		Log:        "/tmp/autostart.log",
	}
	raw, err := a.Plist()
	if err != nil {
		t.Fatal(err)
	}
	want := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>com.tscatalog.autostart</string>
  <key>ProgramArguments</key>
  <array>
    <string>/usr/local/bin/tscatalog</string>
    <string>autostart</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key>
    <string>/opt/homebrew/bin:/usr/bin:/bin</string>
    <key>TSCATALOG_CATALOG</key>
    <string>/Users/me/.config/tscatalog/catalog.yaml</string>
  </dict>
  <key>StandardOutPath</key>
  <string>/tmp/autostart.log</string>
  <key>StandardErrorPath</key>
  <string>/tmp/autostart.log</string>
</dict>
</plist>
`
	if string(raw) != want {
		t.Fatalf("plist:\n%s", raw)
	}
	if strings.Contains(string(raw), "KeepAlive") {
		t.Fatal("KeepAlive must stay omitted")
	}
}

func TestPlistEscapesPATH(t *testing.T) {
	raw, err := LoginAgent{
		Executable: "/bin/tscatalog",
		Catalog:    "/tmp/catalog.yaml",
		Path:       "/opt/a&b/bin:/usr/bin",
		Log:        "/tmp/autostart.log",
	}.Plist()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "a&amp;b") {
		t.Fatalf("PATH not escaped:\n%s", raw)
	}
}

func TestRejectEphemeralExecutable(t *testing.T) {
	exe := filepath.Join("/var/folders/xx/go-build123", "tscatalog")
	if err := rejectEphemeralExecutable(exe); err == nil {
		t.Fatal("expected reject")
	}
	if err := rejectEphemeralExecutable("/usr/local/bin/tscatalog"); err != nil {
		t.Fatal(err)
	}
}

func TestAutostartLogPathUnderStateRoot(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	got, err := AutostartLogPath()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "tscatalog", "logs", "autostart.log")
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestAgentPlistPathUnderLaunchAgents(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	// agentPlistPath uses UserHomeDir, not HOME on all platforms — set via t.Setenv for XDG only;
	// on macOS UserHomeDir reads HOME in tests when set.
	got, err := agentPlistPath()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, "Library", "LaunchAgents", AgentLabel+".plist")
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestPlistRejectsEmptyCatalogAndLog(t *testing.T) {
	base := LoginAgent{
		Executable: "/bin/tscatalog",
		Path:       "/usr/bin",
		Log:        "/tmp/autostart.log",
	}
	_, err := base.Plist()
	if err == nil || err.Error() != "empty catalog path" {
		t.Fatalf("catalog err %v", err)
	}
	base.Catalog = "/tmp/catalog.yaml"
	base.Log = ""
	_, err = base.Plist()
	if err == nil || err.Error() != "empty autostart log path" {
		t.Fatalf("log err %v", err)
	}
}

func TestPlistRequiresPATH(t *testing.T) {
	_, err := LoginAgent{
		Executable: "/bin/tscatalog",
		Catalog:    "/tmp/catalog.yaml",
		Log:        "/tmp/autostart.log",
	}.Plist()
	if err == nil || err.Error() != "empty PATH" {
		t.Fatalf("err %v", err)
	}
}
