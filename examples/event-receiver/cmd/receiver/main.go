package main

import (
	"bytes"
	"flag"
	"log"
	"net/http"
	"os"
	"time"

	receiver "github.com/whippet/corgi/examples/event-receiver"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8090", "HTTP listen address")
	keyFile := flag.String("key-file", "", "File containing the current signing key")
	previousFile := flag.String("previous-key-file", "", "Optional file containing the previous signing key")
	stateDir := flag.String("state-dir", "", "Directory for durable event markers")
	flag.Parse()
	if *keyFile == "" || *stateDir == "" {
		log.Fatal("set -key-file and -state-dir")
	}
	files := []string{*keyFile}
	if *previousFile != "" {
		files = append(files, *previousFile)
	}
	var keys [][]byte
	for _, filename := range files {
		raw, err := os.ReadFile(filename)
		if err != nil || len(bytes.TrimSpace(raw)) == 0 {
			log.Fatal("could not load a signing key file")
		}
		keys = append(keys, bytes.TrimSpace(raw))
	}
	handler, err := receiver.Handler(*stateDir, keys)
	if err != nil {
		log.Fatal("could not initialize event receiver")
	}
	server := &http.Server{Addr: *addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second}
	if err := server.ListenAndServe(); err != nil {
		log.Fatal("event receiver stopped")
	}
}
