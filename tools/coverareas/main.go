// Command coverareas prints statement coverage grouped by product area.
//
//	go run ./tools/coverareas
//	go test -coverprofile=coverage.out ./...
//	go run ./tools/coverareas -profile coverage.out -json cover-areas.json
//
// The default run tests each package and merges the text profiles, so it
// does not need go tool covdata. go test ./... -coverprofile does.
// Packages with no tests are omitted by go test -cover. Their statements
// are counted here as uncovered.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

const usageText = `coverareas prints statement coverage by product area.

  go run ./tools/coverareas
  go run ./tools/coverareas -profile coverage.out -json cover-areas.json
  go run ./tools/coverareas -fail-under logs=20 -fail-under policy=70

With no -profile, each package is tested with its own coverprofile and
the text profiles are merged. That does not need go tool covdata.
Packages with no tests never appear in go test -cover; their statements
are counted here as uncovered.

The table's percent is rounded to one decimal. -fail-under compares the
unrounded ratio of covered statements to statements. The figure is for
this command's GOOS/GOARCH. A file a build tag leaves out is not in the
total.

Rules default to tools/coverareas/areas.txt, compiled into this command.
First match wins. A path ending in / is that directory. Any other path
is one file. skip drops a tree from the total. A non-test .go file with
no rule, or a rule that matches nothing, fails the command.

  -areas file
    	rule file (default: built-in rules)
  -profile file
    	read this coverprofile instead of running tests (repeatable)
  -json file
    	also write JSON. - writes JSON to stdout and skips the table
  -fail-under area=percent
    	exit 1 when that area is below percent (repeatable)
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("coverareas", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}

	var (
		areasPath string
		jsonPath  string
		profiles  stringList
		gates     gateList
	)
	fs.StringVar(&areasPath, "areas", "", "rule file (default: built-in rules)")
	fs.Var(&profiles, "profile", "coverprofile to read instead of running tests (repeatable)")
	fs.StringVar(&jsonPath, "json", "", "JSON output path, or - for stdout")
	fs.Var(&gates, "fail-under", "area=percent gate (repeatable)")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stderr, usageText)
			return 0
		}
		fmt.Fprintf(stderr, "coverareas: %v\n\n%s", err, usageText)
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "coverareas: unexpected argument %s\n\n%s", strings.Join(fs.Args(), " "), usageText)
		return 2
	}

	root, err := findRoot(".")
	if err != nil {
		fmt.Fprintf(stderr, "coverareas: %v\n", err)
		return 1
	}
	rules, err := loadRules(areasPath)
	if err != nil {
		fmt.Fprintf(stderr, "coverareas: %v\n", err)
		return 1
	}
	source, err := sourceFiles(root)
	if err != nil {
		fmt.Fprintf(stderr, "coverareas: %v\n", err)
		return 1
	}
	if err := checkRules(rules, source); err != nil {
		fmt.Fprintf(stderr, "coverareas: %v\n", err)
		return 1
	}

	rep, err := measure(root, rules, profiles)
	if err != nil {
		fmt.Fprintf(stderr, "coverareas: %v\n", err)
		return 1
	}
	if err := emit(rep, jsonPath, stdout); err != nil {
		fmt.Fprintf(stderr, "coverareas: %v\n", err)
		return 1
	}
	if err := checkThresholds(rep, gates); err != nil {
		fmt.Fprintf(stderr, "coverareas: %v\n", err)
		return 1
	}
	return 0
}

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(v string) error {
	if v == "" {
		return errors.New("empty profile path")
	}
	*s = append(*s, v)
	return nil
}

type gateList []gate

func (g *gateList) String() string { return "" }

func (g *gateList) Set(v string) error {
	gate, err := parseGate(v)
	if err != nil {
		return err
	}
	for _, prev := range *g {
		if prev.area == gate.area {
			return fmt.Errorf("duplicate -fail-under for %s", gate.area)
		}
	}
	*g = append(*g, gate)
	return nil
}
