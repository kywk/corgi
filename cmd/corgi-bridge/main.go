package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

type bridgeOptions struct {
	Supervised   bool
	GatewayURL   string
	TokenEnv     string
	TokenFile    string
	AgentCard    string
	Role         string
	Skills       string
	ModelProfile string
	MaxSlots     int
	Name         string
	TargetURL    string
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := runCLI(ctx, os.Args[1:], os.Stderr); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "corgi-bridge:", err)
			os.Exit(1)
		}
	}
}

func runCLI(ctx context.Context, args []string, errOut io.Writer) error {
	if len(args) == 0 {
		printUsage(errOut)
		return flag.ErrHelp
	}
	sub := args[0]
	if sub == "-h" || sub == "--help" || sub == "help" {
		printUsage(errOut)
		return flag.ErrHelp
	}
	if sub != "mcp" && sub != "a2a-proxy" {
		printUsage(errOut)
		return fmt.Errorf("unknown subcommand %q (expected mcp or a2a-proxy)", sub)
	}
	opts, err := parseBridgeFlags(sub, args[1:], errOut)
	if err != nil {
		return err
	}
	cfg, err := buildTransportConfig(opts, sub)
	if err != nil {
		return err
	}
	tr, err := NewTransport(cfg)
	if err != nil {
		return err
	}
	if sub == "mcp" {
		return RunMCP(ctx, tr)
	}
	proxy, err := NewA2AProxy(opts.TargetURL, tr)
	if err != nil {
		return tr.SafeErr(err)
	}
	return proxy.Run(ctx)
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage: corgi-bridge <mcp|a2a-proxy> [flags]")
	fmt.Fprintln(w, "Subcommands:")
	fmt.Fprintln(w, "  mcp         Run stdio MCP server bridged to Gateway outbound channel")
	fmt.Fprintln(w, "  a2a-proxy   Forward Gateway outbound requests to a local A2A v1.0 HTTP server")
}

func parseBridgeFlags(sub string, args []string, errOut io.Writer) (bridgeOptions, error) {
	var o bridgeOptions
	fs := flag.NewFlagSet("corgi-bridge "+sub, flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.BoolVar(&o.Supervised, "supervised", false, "Enable claim and stop tools for a trusted MCP process supervisor")
	fs.StringVar(&o.GatewayURL, "gateway-url", "", "Gateway base URL")
	fs.StringVar(&o.TokenEnv, "token-env", "CORGI_AGENT_TOKEN", "Environment variable holding agent token")
	fs.StringVar(&o.TokenFile, "token-file", "", "File path holding agent token")
	fs.StringVar(&o.AgentCard, "agent-card", "", "Path to AgentCard JSON file")
	fs.StringVar(&o.Role, "role", "worker", "Agent role: worker or manager")
	fs.StringVar(&o.Skills, "skills", "", "Comma-separated list of agent skills")
	fs.StringVar(&o.ModelProfile, "model-profile", "", "Model profile advertised to Gateway")
	fs.IntVar(&o.MaxSlots, "max-slots", 1, "Maximum concurrent task slots")
	fs.StringVar(&o.Name, "name", "", "Agent display name")
	fs.StringVar(&o.TargetURL, "target-url", "", "Target local A2A v1.0 server URL (required for a2a-proxy)")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if err := applyEnv(fs); err != nil {
		return o, err
	}
	if err := validateOptions(sub, &o); err != nil {
		return o, err
	}
	return o, nil
}

// bridgeEnv gives every flag an environment variable. A flag wins over it.
var bridgeEnv = map[string]string{
	"supervised":  "CORGI_SUPERVISED",
	"gateway-url": "CORGI_GATEWAY_URL", "token-file": "CORGI_AGENT_TOKEN_FILE", "agent-card": "CORGI_AGENT_CARD",
	"role": "CORGI_AGENT_ROLE", "skills": "CORGI_AGENT_SKILLS", "model-profile": "CORGI_MODEL_PROFILE",
	"max-slots": "CORGI_MAX_SLOTS", "name": "CORGI_AGENT_NAME", "target-url": "CORGI_TARGET_URL",
}

func applyEnv(fs *flag.FlagSet) error {
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	for name, env := range bridgeEnv {
		value := os.Getenv(env)
		// An explicit --token-env also outranks a token file from the environment.
		if value == "" || given[name] || name == "token-file" && given["token-env"] {
			continue
		}
		if fs.Set(name, value) != nil {
			return fmt.Errorf("%s has an invalid value", env)
		}
	}
	return nil
}

func validateOptions(sub string, o *bridgeOptions) error {
	if strings.TrimSpace(o.GatewayURL) == "" {
		return errors.New("set --gateway-url or CORGI_GATEWAY_URL")
	}
	o.Role = strings.ToLower(strings.TrimSpace(o.Role))
	if o.Role == "" {
		o.Role = "worker"
	}
	if o.Role != "worker" && o.Role != "manager" {
		return fmt.Errorf("invalid --role %q (must be worker or manager)", o.Role)
	}
	if o.MaxSlots < 1 {
		return errors.New("--max-slots must be >= 1")
	}
	if o.Supervised && sub != "mcp" {
		return errors.New("--supervised requires mcp")
	}
	if sub == "a2a-proxy" && strings.TrimSpace(o.TargetURL) == "" {
		return errors.New("a2a-proxy needs --target-url or CORGI_TARGET_URL")
	}
	return nil
}

func loadAgentToken(tokenEnv, tokenFile string) (string, error) {
	var raw string
	if strings.TrimSpace(tokenFile) != "" {
		b, err := os.ReadFile(tokenFile)
		if err != nil {
			return "", fmt.Errorf("read token file: %w", err)
		}
		raw = string(b)
	} else {
		envName := strings.TrimSpace(tokenEnv)
		if envName == "" {
			envName = "CORGI_AGENT_TOKEN"
		}
		raw = os.Getenv(envName)
	}
	tok := strings.TrimSpace(raw)
	if tok == "" {
		return "", errors.New("agent token is empty (set --token-file or --token-env)")
	}
	if strings.ContainsAny(tok, "\r\n\x00") {
		return "", errors.New("agent token contains invalid control characters")
	}
	return tok, nil
}

func buildTransportConfig(o bridgeOptions, sub string) (TransportConfig, error) {
	tok, err := loadAgentToken(o.TokenEnv, o.TokenFile)
	if err != nil {
		return TransportConfig{}, err
	}
	cardBytes, meta, err := buildAgentCard(o, sub)
	if err != nil {
		return TransportConfig{}, redactError(err, tok)
	}
	return TransportConfig{
		Supervised:  o.Supervised,
		GatewayURL:  o.GatewayURL,
		Token:       tok,
		AgentCard:   cardBytes,
		RuntimeMeta: meta,
	}, nil
}

func buildAgentCard(o bridgeOptions, sub string) (json.RawMessage, outbound.RuntimeMeta, error) {
	card := a2a.AgentCard{
		Name:    strings.TrimSpace(o.Name),
		Version: "1.0.0",
	}
	if strings.TrimSpace(o.AgentCard) != "" {
		b, err := os.ReadFile(o.AgentCard)
		if err != nil {
			return nil, outbound.RuntimeMeta{}, fmt.Errorf("read agent-card: %w", err)
		}
		if err := json.Unmarshal(b, &card); err != nil {
			return nil, outbound.RuntimeMeta{}, fmt.Errorf("parse agent-card: %w", err)
		}
		if o.Name != "" {
			card.Name = strings.TrimSpace(o.Name)
		}
	}
	if card.Name == "" {
		card.Name = "corgi-bridge-" + sub
	}
	if card.Version == "" {
		card.Version = "1.0.0"
	}
	meta := resolveRuntimeMeta(&card, o)
	applyRuntimeExtension(&card, meta)
	raw, err := json.Marshal(card)
	if err != nil {
		return nil, outbound.RuntimeMeta{}, err
	}
	return raw, meta, nil
}

func resolveRuntimeMeta(card *a2a.AgentCard, o bridgeOptions) outbound.RuntimeMeta {
	meta := extractExistingMeta(card)
	meta.Role = o.Role
	meta.MaxSlots = o.MaxSlots
	meta.AvailableSlots = o.MaxSlots
	if strings.TrimSpace(o.ModelProfile) != "" {
		meta.ModelProfile = strings.TrimSpace(o.ModelProfile)
	}
	if skills := parseCSV(o.Skills); len(skills) > 0 {
		meta.Skills = skills
	}
	if len(meta.Skills) == 0 {
		for _, sk := range card.Skills {
			if sk.ID != "" {
				meta.Skills = append(meta.Skills, sk.ID)
			} else if sk.Name != "" {
				meta.Skills = append(meta.Skills, sk.Name)
			}
		}
	}
	return meta
}

func extractExistingMeta(card *a2a.AgentCard) outbound.RuntimeMeta {
	var meta outbound.RuntimeMeta
	for _, ext := range card.Capabilities.Extensions {
		if ext.URI == outbound.AgentRuntimeExtURI && ext.Params != nil {
			if b, err := json.Marshal(ext.Params); err == nil {
				_ = json.Unmarshal(b, &meta)
			}
			break
		}
	}
	return meta
}

func applyRuntimeExtension(card *a2a.AgentCard, meta outbound.RuntimeMeta) {
	params := map[string]any{
		"role":           meta.Role,
		"maxSlots":       meta.MaxSlots,
		"availableSlots": meta.AvailableSlots,
	}
	if meta.ModelProfile != "" {
		params["modelProfile"] = meta.ModelProfile
	}
	if len(meta.Skills) > 0 {
		params["skills"] = meta.Skills
	}
	if len(meta.Crew) > 0 {
		params["crew"] = meta.Crew
	}
	for i := range card.Capabilities.Extensions {
		if card.Capabilities.Extensions[i].URI == outbound.AgentRuntimeExtURI {
			card.Capabilities.Extensions[i].Params = params
			return
		}
	}
	card.Capabilities.Extensions = append(card.Capabilities.Extensions, a2a.AgentExtension{
		URI:    outbound.AgentRuntimeExtURI,
		Params: params,
	})
}

func redactError(err error, tok string) error {
	if err == nil {
		return nil
	}
	if tok == "" {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), tok, "[REDACTED]"))
}

func parseCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	return out
}
