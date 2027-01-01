//go:build unix

package lifecycle

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nilox94/tscatalog/internal/catalog"
)

func TestReapRejectsMalformedArgv(t *testing.T) {
	err := Reap([]string{"only", "four", "args", "here"})
	want := "reap: want pidfile exitfile logfile stopintent -- argv"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v", err)
	}
}

func TestReapRejectsDashNotAtIndexFour(t *testing.T) {
	err := Reap([]string{"a", "b", "c", "--", "e", "f", "g"})
	want := "reap: want pidfile exitfile logfile stopintent -- argv"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v", err)
	}
}

func TestReapRejectsMissingCommandArgv(t *testing.T) {
	err := Reap([]string{"/p", "/e", "/l", "/i", "--"})
	want := "reap: want pidfile exitfile logfile stopintent -- argv"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v", err)
	}
}

func TestReapRejectsInaccessibleLogPath(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "private")
	if err := os.Mkdir(sub, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o700) })
	logf := filepath.Join(sub, "l.log")
	err := Reap([]string{filepath.Join(dir, "p"), filepath.Join(dir, "e"), logf, filepath.Join(dir, "i"), "--", "sh", "-c", "exit 0"})
	if err == nil {
		t.Fatal("expected stat/open error")
	}
}

func TestReapStartCommandFailureWritesExit127(t *testing.T) {
	dir := t.TempDir()
	exitf := filepath.Join(dir, "e.json")
	logf := filepath.Join(dir, "l.log")
	err := Reap([]string{filepath.Join(dir, "p.pid"), exitf, logf, filepath.Join(dir, "i"), "--", "/no/such/command"})
	if err == nil {
		t.Fatal("expected start error")
	}
	rec, rerr := readExit(exitf)
	if rerr != nil || rec.State != "exited" || rec.Code != 127 {
		t.Fatalf("rec=%+v err=%v", rec, rerr)
	}
}

func TestReapLogRenameFailureReturnsError(t *testing.T) {
	dir := t.TempDir()
	logf := filepath.Join(dir, "l.log")
	if err := os.WriteFile(logf, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(logf+".1", 0o700); err != nil {
		t.Fatal(err)
	}
	err := Reap([]string{filepath.Join(dir, "p"), filepath.Join(dir, "e"), logf, filepath.Join(dir, "i"), "--", "sh", "-c", "exit 0"})
	if err == nil {
		t.Fatal("expected rename failure")
	}
}

func TestReapEmptyStartIDKillsChildGroup(t *testing.T) {
	dir := t.TempDir()
	var killed int
	restore := swapProcsSys(procsSys{
		kill: func(pid int, sig syscall.Signal) error {
			if sig == syscall.SIGKILL && pid < 0 {
				killed = -pid
			}
			return syscall.Kill(pid, sig)
		},
		startID: func(int) (string, error) { return "", nil },
		now:     time.Now,
		sleep:   func(time.Duration) {},
	})
	defer restore()
	pidf := filepath.Join(dir, "p.pid")
	exitf := filepath.Join(dir, "e.json")
	logf := filepath.Join(dir, "l.log")
	err := Reap([]string{pidf, exitf, logf, filepath.Join(dir, "i"), "--", "sleep", "30"})
	if err == nil || !strings.Contains(err.Error(), "reap: start id") {
		t.Fatalf("got %v", err)
	}
	if killed <= 0 {
		t.Fatal("SIGKILL to process group expected")
	}
	if _, err := os.Stat(pidf); !os.IsNotExist(err) {
		t.Fatal("pidfile must not be written")
	}
}

func TestReapRecordsExitedNonZeroCode(t *testing.T) {
	dir := t.TempDir()
	exitf := filepath.Join(dir, "e.json")
	if err := Reap([]string{filepath.Join(dir, "p.pid"), exitf, filepath.Join(dir, "l.log"), filepath.Join(dir, "i"), "--", "sh", "-c", "exit 4"}); err != nil {
		t.Fatal(err)
	}
	rec, err := readExit(exitf)
	if err != nil || rec.State != "exited" || rec.Code != 4 {
		t.Fatalf("%+v %v", rec, err)
	}
}

func TestReapRotatesExistingLogToDotOne(t *testing.T) {
	dir := t.TempDir()
	pidf := filepath.Join(dir, "p.pid")
	exitf := filepath.Join(dir, "e.json")
	logf := filepath.Join(dir, "l.log")
	intent := filepath.Join(dir, "i")
	if err := os.WriteFile(logf, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Reap([]string{pidf, exitf, logf, intent, "--", "sh", "-c", "exit 0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(logf + ".1"); err != nil {
		t.Fatal("missing log.1")
	}
}

func TestReapWriteExitFailureRemovesPidfile(t *testing.T) {
	dir := t.TempDir()
	pidf := filepath.Join(dir, "p.pid")
	exitf := filepath.Join(dir, "e.json")
	logf := filepath.Join(dir, "l.log")
	intent := filepath.Join(dir, "i")
	if err := os.Mkdir(exitf, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Reap([]string{pidf, exitf, logf, intent, "--", "sh", "-c", "exit 0"}); err == nil {
		t.Fatal("expected write exit failure")
	}
	if _, err := os.Stat(pidf); !os.IsNotExist(err) {
		t.Fatal("pidfile should be removed on writeExit failure")
	}
}

func TestReapRecordsExitedZero(t *testing.T) {
	dir := t.TempDir()
	pidf := filepath.Join(dir, "p.pid")
	exitf := filepath.Join(dir, "e.json")
	logf := filepath.Join(dir, "l.log")
	intent := filepath.Join(dir, "i")
	if err := Reap([]string{pidf, exitf, logf, intent, "--", "sh", "-c", "exit 0"}); err != nil {
		t.Fatal(err)
	}
	rec, err := readExit(exitf)
	if err != nil || rec.State != "exited" || rec.Code != 0 {
		t.Fatalf("%+v %v", rec, err)
	}
}

func TestExitedLaunchEmptyForExternalOnlyService(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	exitf, _ := exitPath("extonly", "0")
	_ = writeExit(exitf, ExitRecord{State: "exited", Code: 1})
	s := catalog.Service{Name: "extonly", Launch: catalog.Launch{{Start: []string{"install"}}}}
	if got := exitedLaunch(s); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestExitedLaunchIgnoresExternalSlots(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	exitf, err := exitPath("mix", "1")
	if err != nil {
		t.Fatal(err)
	}
	_ = writeExit(exitf, ExitRecord{State: "exited", Code: 1})
	s := catalog.Service{
		Name:  "mix",
		Local: "http://127.0.0.1:9",
		Launch: catalog.Launch{
			{Start: []string{"install"}},
			fxProcessLaunch("sh", "-c", "exit 1"),
		},
	}
	path, _ := pidPath("mix", 1)
	_ = os.Remove(path)
	if got := exitedLaunch(s); got == "" || !strings.Contains(got, "exited") {
		t.Fatalf("got %q", got)
	}
}

func TestStartDetachedClearsStaleExitBeforeSpawn(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	s := catalog.Service{Name: "stale", Launch: catalog.Launch{{Start: []string{"sleep", "30"}, Detach: true}}}
	id := s.Launch[0].ID(0)
	exitf, _ := exitPath(s.Name, id)
	if err := writeExit(exitf, ExitRecord{State: "exited", Code: 9}); err != nil {
		t.Fatal(err)
	}
	if err := startDetached(s.Name, 0, s.Launch[0]); err != nil {
		t.Fatalf("stale exit must be cleared: %v", err)
	}
	t.Cleanup(func() { _ = stopPID(s.Name, 0, id) })
}

func TestWaitPidfileOrExitTimesOut(t *testing.T) {
	dir := t.TempDir()
	pidf := filepath.Join(dir, "p.pid")
	exitf := filepath.Join(dir, "e.json")
	now := time.Unix(0, 0)
	restore := swapProcsSys(procsSys{
		kill:    func(int, syscall.Signal) error { return nil },
		startID: func(int) (string, error) { return "x", nil },
		now:     func() time.Time { return now },
		sleep:   func(d time.Duration) { now = now.Add(d) },
	})
	defer restore()
	err := waitPidfileOrExit("svc", "0", pidf, exitf)
	if err == nil || err.Error() != "reaper did not write a pidfile" {
		t.Fatalf("got %v", err)
	}
}

func TestWaitPidfileOrExitReturnsExitReason(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	dir := t.TempDir()
	pidf := filepath.Join(dir, "p.pid")
	exitf, _ := exitPath("early", "0")
	_ = writeExit(exitf, ExitRecord{State: "exited", Code: 2})
	err := waitPidfileOrExit("early", "0", pidf, exitf)
	if err == nil || !strings.Contains(err.Error(), "exited") {
		t.Fatalf("got %v", err)
	}
}

func TestReapSignaledWithoutIntentIntegration(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	s := catalog.Service{Name: "sig", Launch: catalog.Launch{{Start: []string{"sleep", "120"}, Detach: true}}}
	if err := startDetached(s.Name, 0, s.Launch[0]); err != nil {
		t.Fatal(err)
	}
	rec, err := readPidfile(s.Name, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-rec.PID, syscall.SIGKILL) })
	_ = syscall.Kill(-rec.PID, syscall.SIGTERM)
	exitf, _ := exitPath(s.Name, s.Launch[0].ID(0))
	got := fxWaitExitFile(t, exitf)
	if got.State != "signaled" && got.State != "stopped" {
		t.Fatalf("%+v", got)
	}
}
