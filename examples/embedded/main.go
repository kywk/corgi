package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/whippet/corgi"
)

func main() {
	input := flag.String("input", "請整理會議紀錄", "送給已發布目標的文字")
	flag.Parse()
	if flag.NArg() != 2 || flag.Arg(0) != "run" && flag.Arg(0) != "status" {
		log.Fatal("usage: embedded [-input text] run <message-id> | embedded status <task-id>")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := run(ctx, flag.Arg(0), flag.Arg(1), *input); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, command, id, input string) error {
	key, err := base64.StdEncoding.DecodeString(os.Getenv("GATEWAY_ENCRYPTION_KEY"))
	if err != nil || len(key) != 32 {
		return errors.New("GATEWAY_ENCRYPTION_KEY must encode 32 bytes in base64")
	}
	cfg := gateway.Config{
		DatabaseURL:   os.Getenv("GATEWAY_DATABASE_URL"),
		EncryptionKey: key,
		PublicBaseURL: os.Getenv("GATEWAY_PUBLIC_BASE_URL"),
		Artifacts:     &gateway.ArtifactConfig{Backend: "local", LocalDir: os.Getenv("GATEWAY_ARTIFACT_DIR")},
	}
	base, err := url.Parse(cfg.PublicBaseURL)
	if err != nil || base.Scheme != "https" || base.Hostname() == "" {
		return errors.New("GATEWAY_PUBLIC_BASE_URL must be an HTTPS URL")
	}
	project := os.Getenv("GATEWAY_PROJECT")
	alias, token := os.Getenv("GATEWAY_AGENT_ALIAS"), os.Getenv("GATEWAY_API_KEY")
	if !projectRef.MatchString(project) || !publicationAlias.MatchString(alias) || token == "" {
		return errors.New("configure GATEWAY_PROJECT, GATEWAY_AGENT_ALIAS and GATEWAY_API_KEY")
	}
	app, err := gateway.OpenWithAdmin(ctx, cfg, gateway.AdminConfig{Identity: hostAdminIdentity})
	if err != nil {
		return err
	}
	defer app.Close()
	h := host{handler: app.Handler(), base: *base, project: project, alias: alias, token: token}
	result, err := h.call(ctx, command, id, input)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
