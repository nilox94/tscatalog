package lifecycle

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWriteExitAtomicRename(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "exit.json")
	if err := writeExit(path, ExitRecord{State: "exited", Code: 2}); err != nil {
		t.Fatal(err)
	}
	rec, err := readExit(path)
	if err != nil || rec.State != "exited" || rec.Code != 2 {
		t.Fatalf("%+v %v", rec, err)
	}
	if rec.At.IsZero() {
		t.Fatal("At should be set")
	}
}

func TestWriteExitSetsAtWhenZero(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "e.json")
	before := time.Now()
	if err := writeExit(path, ExitRecord{State: "exited"}); err != nil {
		t.Fatal(err)
	}
	rec, _ := readExit(path)
	if rec.At.Before(before) {
		t.Fatal("At not stamped")
	}
}

func TestWriteExitRenameFailureCleansTemp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "exit.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	err := writeExit(path, ExitRecord{State: "exited"})
	if err == nil {
		t.Fatal("expected rename failure")
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if len(e.Name()) >= 6 && e.Name()[:6] == ".exit-" {
			t.Fatalf("left temp %s", e.Name())
		}
	}
}
