package main

import (
	_ "embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

//go:embed areas.txt
var embeddedRules string

type rule struct {
	area string
	path string
}

var areaName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

func loadRules(path string) ([]rule, error) {
	text := embeddedRules
	name := "areas.txt"
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		text = string(b)
		name = path
	}
	return parseRules(name, text)
}

func parseRules(name, text string) ([]rule, error) {
	var rules []rule
	seen := make(map[string]int)
	for i, line := range strings.Split(text, "\n") {
		if hash := strings.Index(line, "#"); hash >= 0 {
			line = line[:hash]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("%s:%d: want area and path", name, i+1)
		}
		area, path := fields[0], fields[1]
		if area != "skip" && !areaName.MatchString(area) {
			return nil, fmt.Errorf("%s:%d: area %q must be lowercase words", name, i+1, area)
		}
		if area == "total" {
			return nil, fmt.Errorf("%s:%d: area %q is reserved", name, i+1, area)
		}
		if err := validPath(path); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", name, i+1, err)
		}
		if prev, ok := seen[path]; ok {
			return nil, fmt.Errorf("%s:%d: path %s already used on line %d", name, i+1, path, prev)
		}
		seen[path] = i + 1
		rules = append(rules, rule{area: area, path: path})
	}
	if len(rules) == 0 {
		return nil, fmt.Errorf("%s: no rules", name)
	}
	return rules, nil
}

func validPath(path string) error {
	if path == "" || strings.HasPrefix(path, "/") || strings.Contains(path, "\\") || strings.Contains(path, "..") {
		return fmt.Errorf("path %q must be a module-relative slash path", path)
	}
	if strings.HasSuffix(path, "/") {
		rest := strings.TrimSuffix(path, "/")
		if rest == "" || strings.Contains(rest, "//") {
			return fmt.Errorf("path %q is not a directory prefix", path)
		}
		return nil
	}
	if !strings.HasSuffix(path, ".go") {
		return fmt.Errorf("path %q must be a directory prefix ending in / or a .go file", path)
	}
	return nil
}

func (r rule) matches(path string) bool {
	if strings.HasSuffix(r.path, "/") {
		return strings.HasPrefix(path, r.path)
	}
	return path == r.path
}

func lookup(rules []rule, path string) (string, bool) {
	for _, r := range rules {
		if r.matches(path) {
			return r.area, true
		}
	}
	return "", false
}

func areaOrder(rules []rule) []string {
	var order []string
	seen := make(map[string]bool)
	for _, r := range rules {
		if r.area == "skip" || seen[r.area] {
			continue
		}
		seen[r.area] = true
		order = append(order, r.area)
	}
	return order
}

// checkRules fails when a non-test Go file has no rule, or a rule matches
// nothing on disk. Build-tagged files count, so the map is not tied to GOOS.
func checkRules(rules []rule, files []string) error {
	hit := make([]bool, len(rules))
	var unmatched []string
	for _, file := range files {
		found := false
		for i, r := range rules {
			if r.matches(file) {
				hit[i] = true
				found = true
				break
			}
		}
		if !found {
			unmatched = append(unmatched, file)
		}
	}
	if len(unmatched) > 0 {
		return fmt.Errorf("no area for:\n%s", strings.Join(unmatched, "\n"))
	}
	var stale []string
	for i, r := range rules {
		if !hit[i] {
			stale = append(stale, r.area+" "+r.path)
		}
	}
	if len(stale) > 0 {
		return fmt.Errorf("area rule matches no Go file:\n%s", strings.Join(stale, "\n"))
	}
	return nil
}

func sourceFiles(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if path != root && (strings.HasPrefix(name, ".") || name == "vendor" || name == "node_modules" || name == "dist") {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

func findRoot(start string) (string, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("go.mod not found from %s", start)
		}
		dir = parent
	}
}
