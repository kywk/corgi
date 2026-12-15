//go:build ignore

package main

import (
	"encoding/json"
	corgi "github.com/whippet/corgi/sdks/go"
	"os"
)

func main() {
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
