package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEmbeddedRulesCoverTheTree(t *testing.T) {
	root := moduleRoot(t)
	rules, err := parseRules("areas.txt", embeddedRules)
	if err != nil {
		t.Fatal(err)
	}
	files, err := sourceFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkRules(rules, files); err != nil {
		t.Fatal(err)
	}

	want := map[string]string{
		"internal/lifecycle/logs.go":             "logs",
		"internal/lifecycle/check.go":            "health",
		"internal/lifecycle/compose.go":          "compose",
		"internal/lifecycle/run_unix.go":         "processes",
		"internal/lifecycle/autostart.go":        "processes",
		"internal/lifecycle/autostart_darwin.go": "processes",
		"internal/composeclient/client.go":       "compose",
		"internal/tui/view.go":                   "tui-view",
		"internal/tui/rows.go":                   "tui-view",
		"internal/tui/keys.go":                   "tui-view",
		"internal/tui/model.go":                  "tui",
		"internal/tui/live.go":                   "tui",
		"cmd/cat9s/main.go":                      "tui",
		"cmd/tscatalog/main.go":                  "cli",
		"tools/coverareas/main.go":               "skip",
	}
	for path, area := range want {
		got, ok := lookup(rules, path)
		if !ok || got != area {
			t.Errorf("%s -> %q, ok %v; want %s", path, got, ok, area)
		}
	}
	order := areaOrder(rules)
	if strings.Join(order, ",") != "catalog,cli,logs,health,compose,processes,sync,policy,host,api,tui-view,tui,style" {
		t.Fatalf("order %s", order)
	}
}

func TestParseRulesRejectsBadLines(t *testing.T) {
	cases := []string{
		"catalog internal/catalog\n",
		"Catalog internal/catalog/\n",
		"total internal/catalog/\n",
		"catalog internal/catalog/\ncatalog internal/catalog/\n",
		"catalog ../internal/catalog/\n",
		"# only a comment\n",
	}
	for _, text := range cases {
		if _, err := parseRules("areas.txt", text); err == nil {
			t.Errorf("accepted %q", text)
		}
	}
	rules, err := parseRules("areas.txt", "logs internal/lifecycle/logs.go\nprocesses internal/lifecycle/\n")
	if err != nil {
		t.Fatal(err)
	}
	if area, _ := lookup(rules, "internal/lifecycle/logs.go"); area != "logs" {
		t.Fatalf("logs.go -> %s", area)
	}
	if area, _ := lookup(rules, "internal/lifecycle/run.go"); area != "processes" {
		t.Fatalf("run.go -> %s", area)
	}
}

func TestProfileCountsABlockOnce(t *testing.T) {
	root := t.TempDir()
	module := "github.com/nilox94/tscatalog"
	one := "mode: atomic\n" +
		module + "/internal/lifecycle/logs.go:1.1,2.2 4 0\n" +
		module + "/internal/lifecycle/logs.go:3.1,4.2 2 5\n"
	two := "mode: count\n" +
		module + "/internal/lifecycle/logs.go:1.1,2.2 4 1\n"
	dir := t.TempDir()
	a := filepath.Join(dir, "a.out")
	b := filepath.Join(dir, "b.out")
	if err := os.WriteFile(a, []byte(one), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte(two), 0o644); err != nil {
		t.Fatal(err)
	}
	blocks, err := parseProfiles(root, module, []string{a, b})
	if err != nil {
		t.Fatal(err)
	}
	files := filesFromBlocks(blocks)
	st := files["internal/lifecycle/logs.go"]
	if st.stmts != 6 || st.covered != 6 {
		t.Fatalf("stmts %d covered %d, want 6 and 6", st.stmts, st.covered)
	}

	other := "mode: set\nexample.com/x/y.go:1.1,2.2 1 1\n"
	if _, err := parseProfile(root, module, strings.NewReader(other)); err == nil {
		t.Fatal("accepted a file outside the module")
	}
	rel := "mode: set\ninternal/lifecycle/logs.go:1.1,2.2 3 0\n"
	got, err := parseProfile(root, module, strings.NewReader(rel))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].file != "internal/lifecycle/logs.go" || got[0].stmts != 3 {
		t.Fatalf("%+v", got)
	}
}

func TestBuildSkipsTheToolAndRounds(t *testing.T) {
	rules, err := parseRules("areas.txt", "skip tools/\nlogs internal/lifecycle/logs.go\nprocesses internal/lifecycle/\n")
	if err != nil {
		t.Fatal(err)
	}
	files := []fileStat{
		{path: "tools/coverareas/main.go", stmts: 100, covered: 100},
		{path: "internal/lifecycle/logs.go", stmts: 418, covered: 86},
		{path: "internal/lifecycle/run.go", stmts: 10, covered: 3},
	}
	rep, err := build(rules, files, "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Statements != 428 || rep.Covered != 89 || rep.Files != 2 {
		t.Fatalf("%+v", rep)
	}
	if rep.Areas[0].Name != "logs" || rep.Areas[0].Percent != 20.6 {
		t.Fatalf("logs %+v", rep.Areas[0])
	}
	var buf bytes.Buffer
	if err := writeJSON(&buf, rep); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"percent": 20.6`) {
		t.Fatalf("json %s", buf.String())
	}
	buf.Reset()
	if err := writeTable(&buf, rep); err != nil {
		t.Fatal(err)
	}
	text := buf.String()
	if !strings.Contains(text, "linux/amd64") || !strings.Contains(text, "logs") || !strings.Contains(text, "20.6%") {
		t.Fatalf("table %s", text)
	}
	if strings.Contains(text, "tools") {
		t.Fatalf("table includes the tool:\n%s", text)
	}
}

func TestThresholdsUseTheUnroundedRatio(t *testing.T) {
	rep := Report{Areas: []Area{{
		Name: "logs", Statements: 1000, Covered: 682, Percent: roundPercent(682, 1000),
	}}}
	if err := checkThresholds(rep, []gate{{area: "logs", min: 68.2}}); err != nil {
		t.Fatal(err)
	}
	if err := checkThresholds(rep, []gate{{area: "logs", min: 68.3}}); err == nil {
		t.Fatal("gate accepted a ratio under the threshold")
	}
	if err := checkThresholds(rep, []gate{{area: "missing", min: 1}}); err == nil {
		t.Fatal("missing area accepted")
	}
	if _, err := parseGate("logs"); err == nil {
		t.Fatal("parsed a gate with no percent")
	}
	if _, err := parseGate("total=10"); err == nil {
		t.Fatal("parsed a total gate")
	}
}

func TestClassifyZeroFillsUntestedFiles(t *testing.T) {
	pkgs := []pkgInfo{
		{importPath: "example.com/m/cmd/cat9s", files: []string{"cmd/cat9s/main.go"}},
		{importPath: "example.com/m/internal/catalog", files: []string{"internal/catalog/catalog.go"}, hasTests: true},
	}
	in := map[string]fileStat{
		"internal/catalog/catalog.go": {path: "internal/catalog/catalog.go", stmts: 10, covered: 4},
	}
	got, err := classify(t.TempDir(), nil, pkgs, in, func(path string) (int, error) {
		if strings.HasSuffix(path, "main.go") {
			return 22, nil
		}
		t.Errorf("statement count called for %s", path)
		return 0, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	by := map[string]fileStat{}
	for _, f := range got {
		by[f.path] = f
	}
	if by["cmd/cat9s/main.go"].covered != 0 || by["cmd/cat9s/main.go"].stmts != 22 {
		t.Fatalf("cat9s %+v", by["cmd/cat9s/main.go"])
	}
	if by["internal/catalog/catalog.go"].covered != 4 {
		t.Fatalf("catalog %+v", by["internal/catalog/catalog.go"])
	}

	pkgs[0].hasTests = true
	_, err = classify(t.TempDir(), nil, pkgs, in, func(string) (int, error) { return 22, nil })
	if err == nil || !strings.Contains(err.Error(), "missing from the profile") {
		t.Fatalf("missing tested file: %v", err)
	}

	pkgs[0].hasTests = false
	in["other.go"] = fileStat{path: "other.go", stmts: 1, covered: 1}
	_, err = classify(t.TempDir(), nil, pkgs[:1], in, func(string) (int, error) { return 22, nil })
	if err == nil || !strings.Contains(err.Error(), "not built") {
		t.Fatalf("foreign profile file: %v", err)
	}

	rules, err := parseRules("areas.txt", "skip tools/\n")
	if err != nil {
		t.Fatal(err)
	}
	skipped := []pkgInfo{{
		importPath: "example.com/m/tools/coverareas",
		files:      []string{"tools/coverareas/main.go"},
		hasTests:   true,
	}}
	if _, err := classify(t.TempDir(), rules, skipped, nil, func(string) (int, error) {
		t.Fatal("skip file was measured")
		return 0, nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestStatementCount(t *testing.T) {
	dir := t.TempDir()
	fn := filepath.Join(dir, "p.go")
	body := "package p\n\nfunc f(x int) int {\n\tif x > 0 {\n\t\treturn x\n\t}\n\treturn 0\n}\n"
	if err := os.WriteFile(fn, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := statementCount(fn)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("statements %d, want 3", n)
	}
	types := filepath.Join(dir, "t.go")
	if err := os.WriteFile(types, []byte("package p\n\ntype T struct{ N int }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	n, err = statementCount(types)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("type-only file has %d statements", n)
	}
}

func TestHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-h"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "fail-under") {
		t.Fatalf("help %s", stderr.String())
	}
	stderr.Reset()
	if code := run([]string{"-nope"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit %d\n%s", code, stderr.String())
	}
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	root, err := findRoot(".")
	if err != nil {
		t.Fatal(err)
	}
	return root
}
