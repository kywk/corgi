// Standalone A2A HTTP+JSON echo agent for integration tests.
//go:debug httpmuxgo121=0

package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

type object = map[string]any

func messageID() string {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		log.Fatal(err)
	}
	return fmt.Sprintf("%x", id)
}

func main() {
	base, token := strings.TrimRight(os.Getenv("PUBLIC_URL"), "/"), os.Getenv("UPSTREAM_TOKEN")
	if token == "" {
		log.Fatal("require UPSTREAM_TOKEN")
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "0"
	}
	listener, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		log.Fatal(err)
	}
	cert, key := os.Getenv("TLS_CERT"), os.Getenv("TLS_KEY")
	scheme := "http"
	if cert != "" || key != "" {
		scheme = "https"
	}
	local := scheme + "://" + listener.Addr().String()
	if base == "" {
		base = local
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/agent-card.json", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(object{
			"name": "echo", "description": "Echo text", "version": "1.0.0", "capabilities": object{},
			"supportedInterfaces": []object{{"url": base + "/http", "protocolBinding": "HTTP+JSON", "protocolVersion": "1.0"}},
			"defaultInputModes":   []string{"application/json"}, "defaultOutputModes": []string{"application/json"},
			"skills":               []object{{"id": "echo", "name": "echo", "description": "Echo text", "tags": []string{"echo"}}},
			"securitySchemes":      object{"bearer": object{"httpAuthSecurityScheme": object{"scheme": "bearer"}}},
			"securityRequirements": []object{{"schemes": object{"bearer": object{}}}},
		})
	})
	mux.HandleFunc("POST /http/message:send", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Message struct {
				MessageID, Role string
				Parts           []struct{ Data map[string]*string }
			}
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&body) != nil || body.Message.MessageID == "" || body.Message.Role != "ROLE_USER" || len(body.Message.Parts) != 1 {
			w.WriteHeader(400)
			return
		}
		data := body.Message.Parts[0].Data
		if len(data) != 1 || data["text"] == nil {
			w.WriteHeader(400)
			return
		}
		json.NewEncoder(w).Encode(object{"message": object{
			"messageId": messageID(), "role": "ROLE_AGENT", "parts": []object{{"data": object{"result": *data["text"]}}},
		}})
	})
	server := http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
	})}
	fmt.Println(local)
	if scheme == "https" {
		log.Fatal(server.ServeTLS(listener, cert, key))
	}
	log.Fatal(server.Serve(listener))
}
