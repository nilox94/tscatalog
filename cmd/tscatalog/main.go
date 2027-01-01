package main

import (
	"context"
	"os"

	"charm.land/fang/v2"
)

// version is set with -ldflags -X main.version=...
var version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "__reap" {
		reapMain(os.Args[2:])
		return
	}
	a := NewApp(os.Stdout, os.Stderr)
	if err := fang.Execute(context.Background(), newRootCmd(a), fang.WithVersion(version)); err != nil {
		os.Exit(1)
	}
}
