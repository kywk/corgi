package main

import (
	"log"
	"net/http"
	"os"
	"time"

	assistant "github.com/whippet/corgi/examples/customer-assistant"
)

func main() {
	env := os.Getenv
	cfg := assistant.Config{
		Directory: env("PRODUCT_STATE"), Tenant: env("PRODUCT_TENANT"),
		SupportURL: env("SUPPORT_URL"), ReportURL: env("REPORT_URL"),
		Passwords:  map[string]string{"alice": env("ALICE_PASSWORD"), "bob": env("BOB_PASSWORD")},
		ServiceKey: env("GATEWAY_API_KEY"),
	}
	if env("ALICE_TOKEN") != "" || env("BOB_TOKEN") != "" {
		cfg.Delegated = map[string]string{"alice": env("ALICE_TOKEN"), "bob": env("BOB_TOKEN")}
	}
	handler, err := assistant.New(cfg)
	if err != nil {
		log.Fatal(err)
	}
	server := http.Server{Addr: "127.0.0.1:8090", Handler: handler, ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second}
	log.Fatal(server.ListenAndServe())
}
