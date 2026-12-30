package style

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/colorprofile"
)

func TestProbePadsBeforeColor(t *testing.T) {
	var buf bytes.Buffer
	w := &colorprofile.Writer{Forward: &buf, Profile: colorprofile.ANSI}
	fmt.Fprint(w, Probe(8, "down", false))
	if !strings.Contains(buf.String(), "down    ") {
		t.Fatalf("padded word should stay contiguous, got %q", buf.String())
	}
	if !strings.Contains(buf.String(), "\x1b") {
		t.Fatal("expected ANSI on an ANSI profile")
	}
}

func TestProbeEmphFaintWhite(t *testing.T) {
	var buf bytes.Buffer
	w := &colorprofile.Writer{Forward: &buf, Profile: colorprofile.ANSI}
	fmt.Fprint(w, ProbeEmph(8, "-", false))
	out := buf.String()
	if strings.Contains(out, "\x1b[2m") {
		t.Fatalf("selected faint cell should not stay dim, got %q", out)
	}
	if !strings.Contains(out, "\x1b[1;") {
		t.Fatalf("selected faint cell should be bold, got %q", out)
	}
}

func TestProbeEmphBold(t *testing.T) {
	var buf bytes.Buffer
	w := &colorprofile.Writer{Forward: &buf, Profile: colorprofile.ANSI}
	fmt.Fprint(w, ProbeEmph(8, "up", true))
	if !strings.Contains(buf.String(), "\x1b[1;") {
		t.Fatalf("emph probe should be bold, got %q", buf.String())
	}
}

func TestWriterStripsBuffer(t *testing.T) {
	var buf bytes.Buffer
	w := colorprofile.NewWriter(&buf, []string{"TERM=dumb"})
	fmt.Fprintln(w, Action("create"))
	fmt.Fprintln(w, Host("approved / ready; not-approved / draining"))
	out := buf.String()
	if strings.Contains(out, "\x1b") {
		t.Fatalf("buffer should be plain, got %q", out)
	}
	for _, want := range []string{"create", "approved / ready", "not-approved / draining"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
}

func TestActionAllKinds(t *testing.T) {
	var plain bytes.Buffer
	w := colorprofile.NewWriter(&plain, []string{"TERM=dumb"})
	for _, act := range []string{"create", "update", "unchanged", "delete", "other"} {
		fmt.Fprintln(w, Action(act))
	}
	out := plain.String()
	if strings.Contains(out, "\x1b") {
		t.Fatalf("plain action output: %q", out)
	}
	for _, act := range []string{"create", "update", "unchanged", "delete", "other"} {
		if !strings.Contains(out, act) {
			t.Fatalf("missing %q in %q", act, out)
		}
	}
}

func TestCommandCellWidth(t *testing.T) {
	if CommandCell(0, "x") != Command("x") {
		t.Fatal("zero width passes through")
	}
	if CommandCell(8, "") != "" {
		t.Fatal("empty cmd")
	}
	got := CommandCell(5, "hello-world")
	if !strings.Contains(got, "hell…") && !strings.HasSuffix(stripANSI(got), "hell…") {
		t.Fatalf("truncated %q", got)
	}
}

func TestWriterUsesEnv(t *testing.T) {
	var buf bytes.Buffer
	w := Writer(&buf)
	fmt.Fprint(w, Good("ok"))
	if buf.Len() == 0 {
		t.Fatal("expected output")
	}
}

func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\x1b' {
			for i < len(s) && s[i] != 'm' {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func TestTruncateRunesCommandWidth(t *testing.T) {
	s := strings.Repeat("a", 50)
	got := truncateRunes(s, 40)
	if utf8.RuneCountInString(got) != 40 || !strings.HasSuffix(got, "…") {
		t.Fatalf("got %q runes=%d", got, utf8.RuneCountInString(got))
	}
	if truncateRunes("short", 40) != "short" {
		t.Fatal("short string unchanged")
	}
}
