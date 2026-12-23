package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log"
	"os"

	"github.com/whippet/corgi/sdks/go"
)

func required(key string) string {
	value := os.Getenv(key)
	if value == "" {
		log.Fatalf("missing %s", key)
	}
	return value
}

func main() {
	ctx := context.Background()
	client := corgi.NewClient(required("CORGI_URL"), required("CORGI_TOKEN"))
	agent, err := client.GetAgent(ctx, required("CORGI_PROJECT"), required("CORGI_ALIAS"))
	if err != nil {
		log.Fatal(err)
	}
	if mid, lookup := os.LookupEnv("CORGI_RECOVER_MESSAGE_ID"); lookup {
		task, err := client.GetTaskByMessageID(ctx, agent, mid)
		if err != nil {
			log.Fatal(err)
		}
		if id, check := os.LookupEnv("CORGI_STOP_TASK"); check && !corgi.ConfirmedStop(task, id, required("CORGI_STOP_ATTEMPT"), required("CORGI_STOP_AGENT")) {
			log.Fatal("stop unconfirmed")
		}
		if err = json.NewEncoder(os.Stdout).Encode(task); err != nil {
			log.Fatal(err)
		}
		return
	}
	if _, check := os.LookupEnv("CORGI_STOP_TASK"); check {
		log.Fatal("missing CORGI_RECOVER_MESSAGE_ID")
	}
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		log.Fatal(err)
	}
	result, err := client.SendMessage(ctx, agent, corgi.Object{
		"message": corgi.Object{"messageId": hex.EncodeToString(id[:]), "role": "ROLE_USER",
			"parts": []corgi.Object{{"data": corgi.Object{"text": "整理筆記"}}}},
	})
	if err != nil {
		log.Fatal(err)
	}
	if err = json.NewEncoder(os.Stdout).Encode(result); err != nil {
		log.Fatal(err)
	}
}
