package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/whippet/corgi/runtime/workermcp"
)

const usage = "usage: corgi-worker-mcp [serve|attach] [-config node.json]"

func main() {
	args := os.Args[1:]
	command := ""
	if len(args) > 0 && (args[0] == "serve" || args[0] == "attach") {
		command, args = args[0], args[1:]
	}
	flags := flag.NewFlagSet("corgi-worker-mcp", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("config", "node.json", "path to the deployment-owned worker configuration")
	if flags.Parse(args) != nil || flags.NArg() != 0 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := workermcp.Run(ctx, command, *path, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
