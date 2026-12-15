//go:build ignore

package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	corgi "github.com/whippet/corgi/sdks/go"
	"net/http"
	"os"
)

func main() {
	if endpoint := os.Getenv("CR_TEST_ENDPOINT"); endpoint != "" {
		cert, err := os.ReadFile(os.Getenv("SSL_CERT_FILE"))
		roots := x509.NewCertPool()
		if err != nil || !roots.AppendCertsFromPEM(cert) {
			panic("missing fixture certificate")
		}
		client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}}
		result, err := corgi.Register(context.Background(), corgi.Options{HTTPClient: client, Endpoint: endpoint, APIKey: os.Getenv("CR_TEST_KEY"), Manifest: &corgi.ManifestInput{Path: os.Args[1]}})
		if err != nil {
			panic(err)
		}
		if len(result.Projects) != 1 || result.Projects[0].Registration == nil || len(result.Projects[0].Registration.Items) != 9 {
			panic("missing registration items")
		}
		return
	}
	for _, path := range os.Args[1:] {
		manifest, err := corgi.Validate(corgi.ManifestInput{Path: path})
		if err != nil {
			panic(err)
		}
		project, err := manifest.HandshakeProject("manifest")
		if err != nil {
			panic(err)
		}
		submission, err := manifest.Registration(manifest.Resources)
		if err != nil {
			panic(err)
		}
		if err = json.NewEncoder(os.Stdout).Encode([]json.RawMessage{project, submission}); err != nil {
			panic(err)
		}
	}
}
