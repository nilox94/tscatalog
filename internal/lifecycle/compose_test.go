package lifecycle

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/nilox94/tscatalog/internal/catalog"
	"github.com/nilox94/tscatalog/internal/composeclient"
)

func TestComposeProjectResolvesRelativeFilesAgainstCwd(t *testing.T) {
	if prev, ok := os.LookupEnv("COMPOSE_FILE"); ok {
		os.Unsetenv("COMPOSE_FILE")
		t.Cleanup(func() { _ = os.Setenv("COMPOSE_FILE", prev) })
	} else {
		os.Unsetenv("COMPOSE_FILE")
	}
	if prev, ok := os.LookupEnv("COMPOSE_PROJECT_NAME"); ok {
		os.Unsetenv("COMPOSE_PROJECT_NAME")
		t.Cleanup(func() { _ = os.Setenv("COMPOSE_PROJECT_NAME", prev) })
	}

	proj := t.TempDir()
	away := t.TempDir()
	body := []byte("name: demo\nservices:\n  web:\n    image: nginx:alpine\n")
	if err := os.WriteFile(filepath.Join(proj, "compose.yaml"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(away); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })

	spec := catalog.LaunchSpec{
		Kind:     "compose",
		Cwd:      proj,
		Files:    []string{"compose.yaml"},
		Services: []string{"web"},
	}
	p, err := composeProject(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.Services["web"]; !ok {
		t.Fatalf("services %#v", p.Services)
	}
}

func TestNeedsComposeFalseWithoutComposeLaunch(t *testing.T) {
	svcs := []catalog.Service{{
		Name:   "proc",
		Launch: catalog.Launch{{Start: []string{"true"}, Detach: true}},
	}}
	if NeedsCompose(svcs) {
		t.Fatal("process-only catalog should not need compose")
	}
	if NeedsCompose(nil) {
		t.Fatal("empty slice")
	}
}

func TestNeedsComposeTrueWhenAnyComposeSpec(t *testing.T) {
	svcs := []catalog.Service{{
		Name: "stack",
		Launch: catalog.Launch{{
			Kind:  "compose",
			Files: []string{"compose.yaml"},
		}},
	}}
	if !NeedsCompose(svcs) {
		t.Fatal("compose launch must need compose client")
	}
}

func TestWithComposeNilLeavesContext(t *testing.T) {
	ctx := context.Background()
	if WithCompose(ctx, nil) != ctx {
		t.Fatal("nil client is a no-op attach")
	}
}

func TestWithComposeStoresClient(t *testing.T) {
	c := &composeclient.Client{}
	ctx := WithCompose(context.Background(), c)
	if composeFrom(ctx) != c {
		t.Fatal("client not attached")
	}
}

func TestAbsComposeFilesEmptyReturnsNil(t *testing.T) {
	got, err := absComposeFiles("/tmp", nil)
	if err != nil || got != nil {
		t.Fatalf("got %#v err %v", got, err)
	}
	got, err = absComposeFiles("/tmp", []string{})
	if err != nil || got != nil {
		t.Fatalf("empty slice %#v err %v", got, err)
	}
}

func TestAbsComposeFilesAbsolutePathsUnchanged(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "compose.yaml")
	got, err := absComposeFiles("/wrong", []string{abs})
	if err != nil || len(got) != 1 || got[0] != abs {
		t.Fatalf("got %#v err %v", got, err)
	}
}

func TestAbsComposeFilesRelativeUsesCwdWhenDirEmpty(t *testing.T) {
	proj := t.TempDir()
	if err := os.WriteFile(filepath.Join(proj, "stack.yaml"), []byte("name: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(proj); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	got, err := absComposeFiles("", []string{"stack.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(proj, "stack.yaml")
	if len(got) != 1 {
		t.Fatalf("got %#v", got)
	}
	gp, err := filepath.EvalSymlinks(got[0])
	if err != nil {
		gp = got[0]
	}
	wp, err := filepath.EvalSymlinks(want)
	if err != nil {
		wp = want
	}
	if gp != wp {
		t.Fatalf("got %q want %q", gp, wp)
	}
}
