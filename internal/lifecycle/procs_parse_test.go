//go:build unix

package lifecycle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParsePidfileTable(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantPID int
		wantID  string
		wantErr string
	}{
		{name: "empty", raw: "\n", wantErr: "bad pidfile: empty"},
		{name: "bad pid", raw: "x\n", wantErr: "bad pidfile:"},
		{name: "pid zero", raw: "0\n", wantErr: "bad pidfile: pid 0"},
		{name: "pid negative", raw: "-1\n", wantErr: "bad pidfile: pid -1"},
		{name: "pid only", raw: "42\n", wantPID: 42},
		{name: "with start id", raw: "42\nabc-123\n", wantPID: 42, wantID: "abc-123"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec, err := parsePidfile("svc", "/p", []byte(tc.raw))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err %v want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if rec.PID != tc.wantPID || rec.StartID != tc.wantID {
				t.Fatalf("%+v", rec)
			}
		})
	}
}

func TestReadPidfileLegacyFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "xdg"))

	legDir := filepath.Join(home, "Library", "Application Support", "tscatalog", "run")
	if err := os.MkdirAll(legDir, 0o700); err != nil {
		t.Fatal(err)
	}
	legPath := filepath.Join(legDir, "legacy.0.pid")
	if err := os.WriteFile(legPath, []byte("77\nsid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec, err := readPidfile("legacy", 0)
	if err != nil {
		t.Fatal(err)
	}
	if rec.PID != 77 || rec.StartID != "sid" || rec.Path != legPath {
		t.Fatalf("%+v", rec)
	}
}
