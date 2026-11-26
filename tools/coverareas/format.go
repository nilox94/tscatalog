package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
)

// Report is the JSON document written for CI. Percent fields are one
// decimal. Gate comparisons use Covered/Statements, not Percent.
type Report struct {
	GOOS       string `json:"goos"`
	GOARCH     string `json:"goarch"`
	Files      int    `json:"files"`
	Statements int    `json:"statements"`
	Covered    int    `json:"covered"`
	Percent    pct    `json:"percent"`
	Areas      []Area `json:"areas"`
}

// Area is one product behavior.
type Area struct {
	Name       string `json:"name"`
	Files      int    `json:"files"`
	Statements int    `json:"statements"`
	Covered    int    `json:"covered"`
	Percent    pct    `json:"percent"`
}

// pct prints a percentage with one decimal place.
type pct float64

func (p pct) MarshalJSON() ([]byte, error) {
	return []byte(strconv.FormatFloat(float64(p), 'f', 1, 64)), nil
}

func roundPercent(covered, stmts int) pct {
	if stmts == 0 {
		return 0
	}
	return pct(math.Round(float64(covered)/float64(stmts)*1000) / 10)
}

func build(rules []rule, files []fileStat, goos, goarch string) (Report, error) {
	groups := make(map[string][]fileStat)
	for _, f := range files {
		area, ok := lookup(rules, f.path)
		if !ok {
			return Report{}, fmt.Errorf("%s matches no area", f.path)
		}
		if area == "skip" {
			continue
		}
		groups[area] = append(groups[area], f)
	}
	rep := Report{GOOS: goos, GOARCH: goarch}
	for _, name := range areaOrder(rules) {
		fs := groups[name]
		if len(fs) == 0 {
			continue
		}
		a := Area{Name: name, Files: len(fs)}
		for _, f := range fs {
			a.Statements += f.stmts
			a.Covered += f.covered
		}
		a.Percent = roundPercent(a.Covered, a.Statements)
		rep.Areas = append(rep.Areas, a)
		rep.Files += a.Files
		rep.Statements += a.Statements
		rep.Covered += a.Covered
	}
	rep.Percent = roundPercent(rep.Covered, rep.Statements)
	return rep, nil
}

func emit(rep Report, jsonPath string, stdout io.Writer) error {
	if jsonPath == "-" {
		return writeJSON(stdout, rep)
	}
	if err := writeTable(stdout, rep); err != nil {
		return err
	}
	if jsonPath == "" {
		return nil
	}
	var buf bytes.Buffer
	if err := writeJSON(&buf, rep); err != nil {
		return err
	}
	return os.WriteFile(jsonPath, buf.Bytes(), 0o644)
}

func writeJSON(w io.Writer, rep Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(rep); err != nil {
		return err
	}
	return nil
}

func writeTable(w io.Writer, rep Report) error {
	nameW := len("total")
	for _, a := range rep.Areas {
		if len(a.Name) > nameW {
			nameW = len(a.Name)
		}
	}
	if _, err := fmt.Fprintf(w, "statement coverage by area, %s/%s\n\n", rep.GOOS, rep.GOARCH); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "%-*s  %5s  %10s  %7s  %s\n", nameW, "area", "files", "statements", "covered", "percent"); err != nil {
		return err
	}
	for _, a := range rep.Areas {
		if _, err := fmt.Fprintf(w, "%-*s  %5d  %10d  %7d  %6.1f%%\n", nameW, a.Name, a.Files, a.Statements, a.Covered, a.Percent); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintln(w); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "%-*s  %5d  %10d  %7d  %6.1f%%\n", nameW, "total", rep.Files, rep.Statements, rep.Covered, rep.Percent)
	return err
}

type gate struct {
	area string
	min  float64
}

func parseGate(v string) (gate, error) {
	area, spec, ok := strings.Cut(v, "=")
	if !ok || area == "" || spec == "" {
		return gate{}, fmt.Errorf("-fail-under %q, want area=percent", v)
	}
	if area == "skip" || area == "total" || !areaName.MatchString(area) {
		return gate{}, fmt.Errorf("-fail-under area %q is not a product area", area)
	}
	min, err := strconv.ParseFloat(spec, 64)
	if err != nil {
		return gate{}, fmt.Errorf("-fail-under %q: %w", v, err)
	}
	if min < 0 || min > 100 {
		return gate{}, fmt.Errorf("-fail-under %s=%.1f is outside 0 to 100", area, min)
	}
	return gate{area: area, min: min}, nil
}

func checkThresholds(rep Report, gates []gate) error {
	by := make(map[string]Area, len(rep.Areas))
	for _, a := range rep.Areas {
		by[a.Name] = a
	}
	var msgs []string
	for _, g := range gates {
		a, ok := by[g.area]
		if !ok {
			msgs = append(msgs, fmt.Sprintf("area %s is not in this report", g.area))
			continue
		}
		ratio := 0.0
		if a.Statements > 0 {
			ratio = float64(a.Covered) / float64(a.Statements) * 100
		}
		if a.Statements == 0 || ratio < g.min {
			msgs = append(msgs, fmt.Sprintf("%s is %.1f%% (%d/%d), below %g", a.Name, roundPercent(a.Covered, a.Statements), a.Covered, a.Statements, g.min))
		}
	}
	if len(msgs) == 0 {
		return nil
	}
	return fmt.Errorf("%s", strings.Join(msgs, "\n"))
}
