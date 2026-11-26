package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type block struct {
	file  string
	pos   string
	stmts int
	count int
}

// profileLine matches the coverprofile body:
//
//	github.com/nilox94/tscatalog/internal/catalog/catalog.go:11.13,13.2 1 0
var profileLine = regexp.MustCompile(`^(.+):(\d+\.\d+,\d+\.\d+) (\d+) (\d+)$`)

func parseProfiles(root, module string, paths []string) (map[string]block, error) {
	merged := make(map[string]block)
	for _, path := range paths {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		blocks, err := parseProfile(root, module, f)
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		for _, b := range blocks {
			key := b.file + ":" + b.pos
			prev, ok := merged[key]
			if !ok {
				merged[key] = b
				continue
			}
			if prev.stmts != b.stmts {
				return nil, fmt.Errorf("%s: block %s reports %d statements and %d statements", path, key, prev.stmts, b.stmts)
			}
			prev.count += b.count
			merged[key] = prev
		}
	}
	return merged, nil
}

func parseProfile(root, module string, r io.Reader) ([]block, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	if !sc.Scan() {
		if err := sc.Err(); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("empty coverprofile")
	}
	mode := strings.TrimSpace(sc.Text())
	switch mode {
	case "mode: set", "mode: count", "mode: atomic":
	default:
		return nil, fmt.Errorf("first line %q is not a coverprofile mode", mode)
	}
	var blocks []block
	lineNo := 1
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		m := profileLine.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("line %d: %q", lineNo, line)
		}
		rel, err := moduleRel(root, module, m[1])
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNo, err)
		}
		stmts, err := strconv.Atoi(m[3])
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNo, err)
		}
		count, err := strconv.Atoi(m[4])
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNo, err)
		}
		blocks = append(blocks, block{file: rel, pos: m[2], stmts: stmts, count: count})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return blocks, nil
}

func moduleRel(root, module, file string) (string, error) {
	file = filepath.ToSlash(file)
	if rel, ok := strings.CutPrefix(file, module+"/"); ok && rel != "" {
		return rel, nil
	}
	if filepath.IsAbs(file) {
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return "", err
		}
		rel = filepath.ToSlash(rel)
		if rel == ".." || strings.HasPrefix(rel, "../") {
			return "", fmt.Errorf("profile file %s is outside the module", file)
		}
		return rel, nil
	}
	// A coverprofile names files by import path. A path whose first
	// element contains a dot is another module, not a file in this one.
	first, _, _ := strings.Cut(file, "/")
	if strings.Contains(first, ".") {
		return "", fmt.Errorf("profile file %s is outside %s", file, module)
	}
	return file, nil
}

func modulePath(root string) (string, error) {
	b, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" {
			return fields[1], nil
		}
	}
	return "", fmt.Errorf("%s has no module line", filepath.Join(root, "go.mod"))
}

func filesFromBlocks(blocks map[string]block) map[string]fileStat {
	out := make(map[string]fileStat)
	for _, b := range blocks {
		s := out[b.file]
		s.path = b.file
		s.stmts += b.stmts
		if b.count > 0 {
			s.covered += b.stmts
		}
		out[b.file] = s
	}
	return out
}
