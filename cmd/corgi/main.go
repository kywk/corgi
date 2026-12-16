package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	corgi "github.com/whippet/corgi/sdks/go"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	exit := run(ctx, os.Args[1:], os.Stdout, os.Stderr, nil)
	stop()
	os.Exit(exit)
}

type options struct {
	command, file, name string
	ready, verify       bool
	timeout             time.Duration
}

// Never pass user input to flag diagnostics, including on parse errors.
func parse(args []string) (options, bool) {
	o := options{file: "corgi.yaml", timeout: 60 * time.Second}
	var words []string
	seen := map[string]bool{}
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		if !strings.HasPrefix(arg, "-") {
			words = append(words, arg)
			continue
		}
		flag, value, has := strings.Cut(arg, "=")
		if seen[flag] {
			return o, false
		}
		seen[flag] = true
		switch flag {
		case "--json", "--ready", "--verify-only":
			if has {
				return o, false
			}
		case "--file", "--timeout":
			if !has {
				if len(args) == 0 || strings.HasPrefix(args[0], "-") {
					return o, false
				}
				value, args = args[0], args[1:]
			}
			if value == "" {
				return o, false
			}
			if flag == "--file" {
				o.file = value
			} else {
				d, err := time.ParseDuration(value)
				if err != nil || d <= 0 {
					return o, false
				}
				o.timeout = d
			}
		default:
			return o, false
		}
	}
	if len(words) < 2 {
		return o, false
	}
	o.ready, o.verify = seen["--ready"], seen["--verify-only"]
	cmd := strings.Join(words[:2], " ")
	switch cmd {
	case "manifest validate", "manifest plan", "manifest register", "manifest status", "agent list":
		o.command = cmd
		return o, len(words) == 2 && !o.ready && !seen["--timeout"] && !(cmd == "manifest register" && o.verify)
	case "agent status", "agent wait":
		o.command = cmd
		if len(words) != 3 {
			return o, false
		}
		o.name = words[2]
		return o, cmd == "agent wait" || !o.ready && !seen["--timeout"]
	}
	return o, false
}

func run(ctx context.Context, args []string, out, diag io.Writer, client *http.Client) int {
	o, valid := parse(args)
	r := report{Command: o.command, Items: []item{}}
	if !valid {
		r.fail(2, "usage", nil)
		fmt.Fprintln(diag, "corgi manifest validate|plan|register|status 或 agent list|status NAME|wait NAME [--ready] [--timeout 60s] [--file FILE] [--json] [--verify-only]")
	} else {
		o.execute(ctx, client, &r)
	}
	if ctx.Err() == context.Canceled {
		r.fail(130, "interrupted", nil)
	}
	r.OK = r.exit == 0
	r.redact(os.Getenv("CORGI_API_KEY"))
	if slices.Contains(args, "--json") {
		if json.NewEncoder(out).Encode(r) != nil {
			return 6
		}
	} else {
		for _, v := range r.Items {
			fmt.Fprint(out, v.Name, " ", v.Status)
			if v.Dimensions != nil {
				fmt.Fprintf(out, " enabled=%t online=%s available=%t ready=%t", v.Enabled, v.Online, v.Available, v.Ready)
			}
			for _, reason := range v.Reasons {
				fmt.Fprint(out, " ", reason)
			}
			fmt.Fprintln(out)
		}
		if r.RegistrationID != "" {
			fmt.Fprintln(out, "registrationId", r.RegistrationID)
		}
	}
	if !r.OK {
		fmt.Fprintln(diag, "corgi", r.Code)
	}
	return r.exit
}

func (o options) execute(ctx context.Context, client *http.Client, r *report) {
	input := corgi.ManifestInput{Path: o.file}
	m, err := corgi.Validate(input)
	if err != nil {
		r.problem(err)
		return
	}
	if o.command == "manifest validate" {
		r.Code = "valid"
		for _, v := range m.Resources {
			r.Items = append(r.Items, item{Name: v.Name, Status: "valid", Kind: v.Kind})
		}
		for _, v := range m.Agents {
			r.Items = append(r.Items, item{Name: v.Name, Status: "valid", Kind: "agent"})
		}
		return
	}
	opts := corgi.Options{Endpoint: os.Getenv("CORGI_ENDPOINT"), APIKey: os.Getenv("CORGI_API_KEY"), Manifest: &input, Registration: "verify-only", HTTPClient: client}
	switch o.command {
	case "agent list":
		r.list(ctx, opts, m)
	case "agent status", "agent wait":
		if !slices.ContainsFunc(m.Agents, func(a corgi.RequirementIndex) bool { return a.Name == o.name }) {
			r.fail(2, "unknown_agent", nil)
			return
		}
		o.agent(ctx, opts, r)
	default:
		var result corgi.PlanResult
		if o.command == "manifest register" {
			opts.Registration = "auto"
			reg, e := corgi.Register(ctx, opts)
			result, err = reg.PlanResult, e
		} else {
			result, err = corgi.Plan(ctx, opts)
		}
		if len(result.Projects) == 1 {
			r.manifest(m, result.Projects[0])
		}
		if err != nil {
			r.problem(err)
		}
	}
}
