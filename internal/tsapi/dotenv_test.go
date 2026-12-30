package tsapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadDotEnvQuotesAndPrefix(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	body := "TS_API_KEY=\"tskey-api-abc\" # note\n" +
		"OTHER=nope\n" +
		"TS_TAILNET='example.com' # tailnet\n" +
		"TS_QUOTED=\"hash # inside\"\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TS_API_KEY", "")
	t.Setenv("TS_TAILNET", "")
	t.Setenv("TS_QUOTED", "")
	t.Setenv("OTHER", "")
	if err := LoadDotEnv(path); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("TS_API_KEY"); got != "tskey-api-abc" {
		t.Fatalf("key %q", got)
	}
	if got := os.Getenv("TS_TAILNET"); got != "example.com" {
		t.Fatalf("tailnet %q", got)
	}
	if got := os.Getenv("TS_QUOTED"); got != "hash # inside" {
		t.Fatalf("quoted %q", got)
	}
	if os.Getenv("OTHER") != "" {
		t.Fatalf("non-TS key was loaded: %q", os.Getenv("OTHER"))
	}
}

func TestLoadDotEnvMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent.env")
	if err := LoadDotEnv(path); err != nil {
		t.Fatal(err)
	}
}

func TestLoadDotEnvSkipsCommentsAndExport(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	body := "# comment\n\nexport TS_FROM_EXPORT=\"value\"\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TS_FROM_EXPORT", "")
	if err := LoadDotEnv(path); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("TS_FROM_EXPORT"); got != "value" {
		t.Fatalf("export line %q", got)
	}
}

func TestLoadDotEnvProcessEnvWins(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("TS_KEEP=from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TS_KEEP", "from-process")
	if err := LoadDotEnv(path); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("TS_KEEP"); got != "from-process" {
		t.Fatalf("env %q", got)
	}
}

func TestLoadDotEnvBadLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("TS_BAD\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := LoadDotEnv(path)
	if err == nil || !strings.Contains(err.Error(), "expected KEY=VALUE") {
		t.Fatalf("err %v", err)
	}
}

func TestLoadDotEnvSetsLineNumberOnBadLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	body := "TS_OK=1\nTS_BAD\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	err := LoadDotEnv(path)
	if err == nil || err.Error() != path+":2: expected KEY=VALUE" {
		t.Fatalf("err %v", err)
	}
}

func TestUnquoteSingleQuoteInlineComment(t *testing.T) {
	if got := unquote(`'only' # tail`); got != "only" {
		t.Fatalf("got %q", got)
	}
	if got := unquote(`bare # comment`); got != "bare" {
		t.Fatalf("got %q", got)
	}
	if got := unquote(`"open only`); got != `"open only` {
		t.Fatalf("unclosed quote left intact: %q", got)
	}
	if got := unquote(`'x' trailing`); got != `'x' trailing` {
		t.Fatalf("quoted without comment suffix: %q", got)
	}
}

func TestNewClientDefaultsTailnetWhenUnset(t *testing.T) {
	t.Setenv("TS_API_KEY", "k")
	t.Setenv("TS_TAILNET", "")
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if c.Tailnet != "-" {
		t.Fatalf("tailnet %q", c.Tailnet)
	}
}
