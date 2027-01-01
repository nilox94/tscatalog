package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/nilox94/tscatalog/internal/catalog"
)

func TestApplyDefaultEnablesPolicyMerge(t *testing.T) {
	tn := &fakeTN{}
	a, _, _ := testApp(t, &fakeLC{}, tn)
	root := newRootCmd(a)
	root.SetContext(context.Background())
	path := writeCatalogFile(t, sampleCatalogYAML())
	root.SetArgs([]string{"-f", path, "apply"})
	if err := execute(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if !tn.applyCalls[0].Policy {
		t.Fatalf("opts %+v", tn.applyCalls[0])
	}
}

func TestApplyTailnetOnlySkipsPolicyMerge(t *testing.T) {
	tn := &fakeTN{}
	a, _, _ := testApp(t, &fakeLC{}, tn)
	root := newRootCmd(a)
	root.SetContext(context.Background())
	path := writeCatalogFile(t, sampleCatalogYAML())
	root.SetArgs([]string{"-f", path, "apply", "--tailnet-only"})
	if err := execute(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	o := tn.applyCalls[0]
	if !o.Tailnet || o.Host || o.Policy {
		t.Fatalf("opts %+v", o)
	}
}

func TestApplyPassesPruneAndResetNodeFlags(t *testing.T) {
	tn := &fakeTN{}
	a, _, _ := testApp(t, &fakeLC{}, tn)
	root := newRootCmd(a)
	root.SetContext(context.Background())
	path := writeCatalogFile(t, sampleCatalogYAML())
	root.SetArgs([]string{"-f", path, "apply", "--prune", "--reset-node", "--no-policy"})
	if err := execute(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	o := tn.applyCalls[0]
	if !o.Prune || !o.ResetNode || o.Policy {
		t.Fatalf("opts %+v", o)
	}
}

func TestApplyFlagMatrix(t *testing.T) {
	tn := &fakeTN{}
	a, _, _ := testApp(t, &fakeLC{}, tn)
	root := newRootCmd(a)
	root.SetContext(context.Background())
	path := writeCatalogFile(t, sampleCatalogYAML())
	root.SetArgs([]string{"-f", path, "apply", "--dry-run", "--host-only", "web"})
	if err := execute(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if len(tn.applyCalls) != 1 {
		t.Fatalf("calls %d", len(tn.applyCalls))
	}
	o := tn.applyCalls[0]
	if !o.DryRun || !o.Host || o.Tailnet || !o.Advertise || o.Policy {
		t.Fatalf("host-only opts %+v", o)
	}
	if len(o.Names) != 1 || o.Names[0] != "web" {
		t.Fatalf("names %v", o.Names)
	}

	tn2 := &fakeTN{}
	a2, _, _ := testApp(t, &fakeLC{}, tn2)
	root2 := newRootCmd(a2)
	root2.SetContext(context.Background())
	root2.SetArgs([]string{"-f", path, "apply", "--policy-only"})
	if err := execute(context.Background(), root2); err != nil {
		t.Fatal(err)
	}
	o2 := tn2.applyCalls[0]
	if !(o2.Policy && !o2.Tailnet && !o2.Host && !o2.Advertise) {
		t.Fatalf("policy-only opts %+v", o2)
	}
}

func TestApplyMutuallyExclusiveFlags(t *testing.T) {
	a := NewApp(ioDiscard{}, ioDiscard{})
	root := newRootCmd(a)
	root.SetContext(context.Background())
	path := writeCatalogFile(t, sampleCatalogYAML())
	root.SetArgs([]string{"-f", path, "apply", "--policy-only", "--host-only"})
	err := execute(context.Background(), root)
	if err == nil {
		t.Fatal("expected flag error")
	}
}

func TestLogsFollowDoesNotTakeFileShorthand(t *testing.T) {
	a := NewApp(ioDiscard{}, ioDiscard{})
	root := newRootCmd(a)
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetArgs([]string{"logs", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	logs, _, err := root.Find([]string{"logs"})
	if err != nil {
		t.Fatal(err)
	}
	follow := logs.Flags().Lookup("follow")
	if follow == nil || follow.Shorthand != "" {
		t.Fatalf("follow shorthand %q", follow.Shorthand)
	}
	if !bytes.Contains(buf.Bytes(), []byte("--follow")) {
		t.Fatalf("help %s", buf.String())
	}
}

func TestShellCompletionListsCatalogNames(t *testing.T) {
	path := writeCatalogFile(t, sampleCatalogYAML())
	cat, err := catalog.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	names := shortNames(cat)
	if len(names) != 4 || names[0] != "web" {
		t.Fatalf("names %v", names)
	}
}

func TestCobraFileFlagIsCatalog(t *testing.T) {
	tn := &fakeTN{}
	a, out, _ := testApp(t, &fakeLC{}, tn)
	root := newRootCmd(a)
	root.SetOut(out)
	root.SetErr(out)
	path := writeCatalogFile(t, sampleCatalogYAML())
	root.SetContext(context.Background())
	root.SetArgs([]string{"-f", path, "list"})
	if err := execute(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "web") {
		t.Fatalf("out %q", out.String())
	}
}

type ioDiscard struct{}

func (ioDiscard) Write(p []byte) (int, error) { return len(p), nil }
