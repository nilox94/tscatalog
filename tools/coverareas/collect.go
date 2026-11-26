package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

type fileStat struct {
	path    string
	stmts   int
	covered int
}

type pkgInfo struct {
	importPath string
	files      []string
	hasTests   bool
}

func measure(root string, rules []rule, profiles []string) (Report, error) {
	module, err := modulePath(root)
	if err != nil {
		return Report{}, err
	}
	pkgs, err := listPackages(root, module)
	if err != nil {
		return Report{}, err
	}
	var blocks map[string]block
	if len(profiles) == 0 {
		blocks, err = runTests(root, module, pkgs)
	} else {
		blocks, err = parseProfiles(root, module, profiles)
	}
	if err != nil {
		return Report{}, err
	}
	files, err := classify(root, rules, pkgs, filesFromBlocks(blocks), statementCount)
	if err != nil {
		return Report{}, err
	}
	return build(rules, files, runtime.GOOS, runtime.GOARCH)
}

func listPackages(root, module string) ([]pkgInfo, error) {
	cmd := exec.Command("go", "list", "-json", "./...")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("go list: %s", bytes.TrimSpace(ee.Stderr))
		}
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	var pkgs []pkgInfo
	for {
		var p struct {
			ImportPath   string
			Dir          string
			GoFiles      []string
			CgoFiles     []string
			TestGoFiles  []string
			XTestGoFiles []string
		}
		err := dec.Decode(&p)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("go list: %w", err)
		}
		relDir, err := filepath.Rel(root, p.Dir)
		if err != nil {
			return nil, err
		}
		info := pkgInfo{
			importPath: p.ImportPath,
			hasTests:   len(p.TestGoFiles)+len(p.XTestGoFiles) > 0,
		}
		if info.importPath == "" {
			info.importPath = module
			if relDir != "." {
				info.importPath = module + "/" + filepath.ToSlash(relDir)
			}
		}
		for _, name := range append(append([]string{}, p.GoFiles...), p.CgoFiles...) {
			rel := name
			if relDir != "." {
				rel = filepath.ToSlash(filepath.Join(relDir, name))
			}
			info.files = append(info.files, rel)
		}
		pkgs = append(pkgs, info)
	}
	return pkgs, nil
}

func runTests(root, module string, pkgs []pkgInfo) (map[string]block, error) {
	tmp, err := os.MkdirTemp("", "coverareas-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)

	var profiles []string
	n := 0
	for _, pkg := range pkgs {
		if !pkg.hasTests {
			continue
		}
		profile := filepath.Join(tmp, fmt.Sprintf("p%d.out", n))
		n++
		cmd := exec.Command("go", "test", "-count=1", "-covermode=atomic", "-coverprofile", profile, pkg.importPath)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			msg := strings.TrimSpace(string(out))
			if msg == "" {
				msg = err.Error()
			}
			return nil, fmt.Errorf("%s\n%s", pkg.importPath, msg)
		}
		if _, statErr := os.Stat(profile); statErr != nil {
			// A package whose non-test files have no statements still
			// passes. classify reports a tested file that was left out.
			continue
		}
		profiles = append(profiles, profile)
	}
	if len(profiles) == 0 {
		return map[string]block{}, nil
	}
	return parseProfiles(root, module, profiles)
}

func classify(root string, rules []rule, pkgs []pkgInfo, inProfile map[string]fileStat, stmts func(path string) (int, error)) ([]fileStat, error) {
	var measured []fileStat
	seen := make(map[string]bool)
	var missing []string
	for _, pkg := range pkgs {
		for _, file := range pkg.files {
			seen[file] = true
			if area, ok := lookup(rules, file); ok && area == "skip" {
				continue
			}
			if st, ok := inProfile[file]; ok {
				if st.stmts > 0 {
					measured = append(measured, st)
				}
				continue
			}
			n, err := stmts(filepath.Join(root, filepath.FromSlash(file)))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", file, err)
			}
			if n == 0 {
				continue
			}
			if pkg.hasTests {
				missing = append(missing, fmt.Sprintf("%s (%d statements)", file, n))
				continue
			}
			measured = append(measured, fileStat{path: file, stmts: n})
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return nil, fmt.Errorf("tested files missing from the profile:\n%s", strings.Join(missing, "\n"))
	}
	var foreign []string
	for file := range inProfile {
		if seen[file] {
			continue
		}
		if area, ok := lookup(rules, file); ok && area == "skip" {
			continue
		}
		foreign = append(foreign, file)
	}
	if len(foreign) > 0 {
		sort.Strings(foreign)
		return nil, fmt.Errorf("profile files not built for %s/%s:\n%s", runtime.GOOS, runtime.GOARCH, strings.Join(foreign, "\n"))
	}
	return measured, nil
}

var stmtLine = regexp.MustCompile(`^(\d+),\s+//\s+\d+$`)

func statementCount(path string) (int, error) {
	cmd := exec.Command("go", "tool", "cover", "-mode=count", path)
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return 0, fmt.Errorf("go tool cover: %s", bytes.TrimSpace(ee.Stderr))
		}
		return 0, err
	}
	return sumNumStmt(string(out))
}

func sumNumStmt(out string) (int, error) {
	const key = "\tNumStmt:"
	i := strings.Index(out, key)
	if i < 0 {
		return 0, fmt.Errorf("cover output has no NumStmt section")
	}
	rest := out[i+len(key):]
	end := strings.Index(rest, "\n\t},")
	if end < 0 {
		return 0, fmt.Errorf("cover output NumStmt section is truncated")
	}
	sum := 0
	sc := bufio.NewScanner(strings.NewReader(rest[:end]))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "[") {
			continue
		}
		m := stmtLine.FindStringSubmatch(line)
		if m == nil {
			return 0, fmt.Errorf("cover NumStmt line %q", line)
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			return 0, err
		}
		sum += n
	}
	if err := sc.Err(); err != nil {
		return 0, err
	}
	return sum, nil
}
