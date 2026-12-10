package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

func main() {
	os.Exit(run())
}

func run() int {
	name, args := filepath.Base(os.Args[0]), os.Args[1:]
	if name == "app-runtime" {
		if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
			fmt.Fprintln(os.Stderr, "Usage: app-runtime APP [ARG ...]")
			if len(args) == 0 {
				return 2
			}
			return 0
		}
		name, args = args[0], args[1:]
	}

	config, err := loadManifest()
	if err != nil {
		fmt.Fprintf(os.Stderr, "app-runtime: %v\n", err)
		return 125
	}
	app, ok := config.Apps[name]
	if !ok {
		fmt.Fprintf(os.Stderr, "app-runtime: app %q is not defined in apps.yaml\n", name)
		return 125
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	code, err := runContainer(ctx, app, args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "app-runtime: %s: %v\n", name, err)
		return 125
	}
	return code
}
