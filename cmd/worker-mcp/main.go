package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
)

const usage = "usage: worker-mcp [serve|attach] [-config node.json]"

func main() {
	args := os.Args[1:]
	command := ""
	if len(args) > 0 && (args[0] == "serve" || args[0] == "attach") {
		command, args = args[0], args[1:]
	}
	flags := flag.NewFlagSet("worker-mcp", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("config", "node.json", "path to the deployment-owned worker configuration")
	if flags.Parse(args) != nil || flags.NArg() != 0 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var code fault
	switch command {
	case "serve":
		code = runServeFile(ctx, *path)
	case "attach":
		code = runAttach(ctx, os.Getenv(attachEnv), os.Stdin, os.Stdout)
	default:
		code = run(ctx, *path)
	}
	if code != "" {
		fmt.Fprintln(os.Stderr, code)
		os.Exit(1)
	}
}

func runServeFile(ctx context.Context, path string) fault {
	cfg, ok := loadConfig(path, os.Getenv)
	if !ok {
		return "invalid_configuration"
	}
	return runServe(ctx, cfg, serveOptions{})
}

func run(ctx context.Context, path string) fault {
	cfg, ok := loadConfig(path, os.Getenv)
	if !ok || cfg.Kind != "worker" {
		return "invalid_configuration" // the single-attempt stdio mode is Worker mode only
	}
	return runStdio(ctx, cfg, os.Stdin, os.Stdout)
}

// runStdio serves one attempt over stdio. When another process takes the node
// it stops claiming, ends the stdio session and reports session_superseded.
func runStdio(ctx context.Context, cfg config, in io.ReadCloser, out io.Writer) fault {
	store, state, ok := openJournal(cfg.StateDir, cfg.journalScope())
	if !ok {
		return "state_unavailable"
	}
	defer store.close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	bridge := newBridge(ctx, cfg, store, state)
	defer bridge.close()
	go func() {
		select {
		case <-bridge.lostSignal:
			cancel()
		case <-ctx.Done():
		}
	}()
	code := serveStdio(ctx, in, out, bridge)
	select {
	case <-bridge.lostSignal:
		return "session_superseded"
	default:
	}
	return code
}
