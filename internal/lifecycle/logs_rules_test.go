//go:build unix

package lifecycle

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/composeclient"
)

func composeFixture(t *testing.T) (catalog.Service, string) {
	t.Helper()
	proj := t.TempDir()
	body := []byte("name: demo\nservices:\n  web:\n    image: nginx:alpine\n  api:\n    image: nginx:alpine\n")
	if err := os.WriteFile(filepath.Join(proj, "compose.yaml"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	spec := catalog.LaunchSpec{
		Kind:     "compose",
		Cwd:      proj,
		Files:    []string{"compose.yaml"},
		Services: []string{"web", "api"},
	}
	return catalog.Service{Name: "app", Launch: catalog.Launch{spec}}, proj
}

func TestReadTailReadsLineLongerThanDefaultScannerLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wide.log")
	long := strings.Repeat("x", 128*1024)
	if err := os.WriteFile(path, []byte(long+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lines, err := ReadTail(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0] != long {
		t.Fatalf("got len=%d", len(lines[0]))
	}
}

func TestPrepareJobsCanceledContextPropagatesComposeDialError(t *testing.T) {
	s, _ := composeFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := prepareJobs(ctx, s, "", nil)
	if err == nil || err != context.Canceled {
		t.Fatalf("err %v", err)
	}
}

func TestPrepareJobsWhichComposeCanceledContextPropagatesDialError(t *testing.T) {
	s, _ := composeFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := prepareJobs(ctx, s, "web", nil)
	if err == nil || err != context.Canceled {
		t.Fatalf("err %v", err)
	}
}

func TestPrepareJobsComposeServiceAliasCanceledContextPropagatesDialError(t *testing.T) {
	s, _ := composeFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := prepareJobs(ctx, s, "api", nil)
	if err == nil || err != context.Canceled {
		t.Fatalf("err %v", err)
	}
}

func TestStreamComposeForwardsVeryLongLines(t *testing.T) {
	job := logJob{kind: catalog.KindCompose, spec: catalog.LaunchSpec{Kind: "compose"}}
	long := strings.Repeat("L", 96*1024)
	rdWithComposeLogs(t, func(ctx context.Context, j logJob, tail int, follow bool, w io.Writer) error {
		_, err := io.WriteString(w, long+"\nsecond\n")
		return err
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := make(chan string, 4)
	errCh := make(chan error, 1)
	go func() { errCh <- streamCompose(ctx, job, &composeclient.Client{}, out) }()
	first := <-out
	second := <-out
	if first != long || second != "second" {
		t.Fatalf("first len=%d second %q", len(first), second)
	}
	cancel()
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
}
