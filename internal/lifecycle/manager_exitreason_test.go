//go:build unix

package lifecycle

import (
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSkipLogLineTable(t *testing.T) {
	cases := []struct {
		line string
		skip bool
	}{
		{line: "at com.example.Main.main", skip: true},
		{line: "svc | something", skip: true},
		{line: "error: real", skip: false},
		{line: "plain", skip: false},
	}
	for _, tc := range cases {
		if got := skipLogLine(tc.line); got != tc.skip {
			t.Fatalf("%q got %v", tc.line, got)
		}
	}
}

func TestCutReasonUTF8Bound(t *testing.T) {
	// 220 runes of ASCII plus more.
	long := strings.Repeat("a", 230)
	got := cutReason(long)
	if len([]rune(got)) > 221 {
		t.Fatalf("too long: %d runes", len([]rune(got)))
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("want ellipsis suffix: %q", got)
	}
	// Multi-byte runes near cut.
	emoji := strings.Repeat("é", 200) + "ERROR: x"
	got = cutReason(emoji)
	if !utf8.ValidString(got) {
		t.Fatal("invalid utf8")
	}
}

func TestLogReasonPrefersErrorSkipsNoise(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	logf, err := logPath("svc", "0")
	if err != nil {
		t.Fatal(err)
	}
	body := "at stack line\nweb | noise\nignored: ok\nsecond error: broker missing\n"
	if err := os.WriteFile(logf, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got := logReason(logf)
	if got != "second error: broker missing" {
		t.Fatalf("got %q", got)
	}
}

func TestLaunchExitReasonStateFallback(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	exitfile, err := exitPath("svc", "0")
	if err != nil {
		t.Fatal(err)
	}
	if err := writeExit(exitfile, ExitRecord{State: "signaled", Signal: "Killed"}); err != nil {
		t.Fatal(err)
	}
	got := launchExitReason("svc", "0")
	if got != "signaled" {
		t.Fatalf("got %q", got)
	}
}

func TestLaunchExitReasonWithLogLine(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	exitfile, err := exitPath("svc", "1")
	if err != nil {
		t.Fatal(err)
	}
	logf, err := logPath("svc", "1")
	if err != nil {
		t.Fatal(err)
	}
	if err := writeExit(exitfile, ExitRecord{State: "exited", Code: 1}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logf, []byte("error: connection refused\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := "exited: error: connection refused"
	if got := launchExitReason("svc", "1"); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestCutReasonFieldsCollapse(t *testing.T) {
	got := cutReason("  many   spaces  ")
	if got != "many spaces" {
		t.Fatalf("got %q", got)
	}
}

func TestCutReasonExactly220NoEllipsis(t *testing.T) {
	s := strings.Repeat("b", 220)
	if got := cutReason(s); got != s {
		t.Fatalf("len=%d got %q", len(got), got)
	}
}

func TestSkipLogLineServicePrefixBoundary(t *testing.T) {
	if skipLogLine("abcdefghijkl | ok") {
		t.Fatal("pipe at index 12 must not skip")
	}
	if !skipLogLine("abcdefghijk | ok") {
		t.Fatal("pipe at index 11 should skip")
	}
}

func TestLogReasonTailSeekOnLargeFile(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	logf, err := logPath("big", "0")
	if err != nil {
		t.Fatal(err)
	}
	padding := strings.Repeat("x", 9000) + "\nplain tail line\n"
	if err := os.WriteFile(logf, []byte(padding), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := logReason(logf); got != "plain tail line" {
		t.Fatalf("got %q", got)
	}
}

func TestLogReasonFallbackWithoutErrorKeyword(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	logf, _ := logPath("fb", "0")
	_ = os.WriteFile(logf, []byte("only message\n"), 0o644)
	if got := logReason(logf); got != "only message" {
		t.Fatalf("got %q", got)
	}
}

func TestLogReasonSeeksOnlyWhenFileLargerThanTail(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	logf, err := logPath("edge", "0")
	if err != nil {
		t.Fatal(err)
	}
	large := strings.Repeat("y", 9000) + "\ntail marker\n"
	if err := os.WriteFile(logf, []byte(large), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := logReason(logf); got != "tail marker" {
		t.Fatalf("got %q", got)
	}
	small := strings.Repeat("y", 8191) + "\nedge ok\n"
	if err := os.WriteFile(logf, []byte(small), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := logReason(logf); got != "edge ok" {
		t.Fatalf("got %q", got)
	}
}

func TestCutReasonTrimsInvalidUTF8AtByteBoundary(t *testing.T) {
	s := strings.Repeat("€", 100)
	long := s + strings.Repeat("a", 150)
	got := cutReason(long)
	if !utf8.ValidString(strings.TrimSuffix(got, "…")) {
		t.Fatalf("invalid utf8 in %q", got)
	}
	if len([]rune(got)) > 221 {
		t.Fatalf("too long: %d runes", len([]rune(got)))
	}
}

func TestLaunchExitReasonUsesRecordedState(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	exitf, _ := exitPath("st", "0")
	if err := writeExit(exitf, ExitRecord{State: "signaled", Signal: "Terminated"}); err != nil {
		t.Fatal(err)
	}
	if got := launchExitReason("st", "0"); got != "signaled" {
		t.Fatalf("got %q", got)
	}
}

func TestLaunchExitReasonWithoutLogFile(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	exitf, _ := exitPath("nolog", "0")
	_ = writeExit(exitf, ExitRecord{State: "stopped"})
	if got := launchExitReason("nolog", "0"); got != "stopped" {
		t.Fatalf("got %q", got)
	}
}
