package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"time"

	corgi "github.com/whippet/corgi/sdks/go"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	id, err := run(ctx)
	cancel()
	if err != nil {
		var problem *corgi.SDKError
		if errors.As(err, &problem) {
			fmt.Fprintln(os.Stderr, "子專案操作失敗", problem.Code)
		} else {
			fmt.Fprintln(os.Stderr, "子專案操作失敗，請檢查連線與回應")
		}
		os.Exit(1)
	}
	fmt.Println(id)
}

func run(ctx context.Context) (string, error) {
	client, err := corgi.NewSubprojectClient(ctx, corgi.Options{
		Endpoint: os.Getenv("CORGI_ENDPOINT"), APIKey: os.Getenv("CORGI_API_KEY"),
		Projects: []string{os.Getenv("CORGI_PARENT")}, AllowInsecureHTTP: true, // SDK 僅允許 loopback HTTP。
	})
	if err != nil {
		return "", err
	}
	var key [16]byte
	if _, err = rand.Read(key[:]); err != nil {
		return "", err
	}
	req := corgi.CreateSubprojectRequest{ExternalProjectID: os.Getenv("CORGI_EXTERNAL_ID"), Name: "結帳流程測試", IdempotencyKey: hex.EncodeToString(key[:])}
	first, err := client.CreateSubproject(ctx, req)
	if err != nil {
		return "", err
	}
	replay, err := client.CreateSubproject(ctx, req)
	if err != nil {
		return "", err
	}
	found, err := client.Subproject(ctx, req.ExternalProjectID)
	if err != nil {
		return "", err
	}
	detail, err := client.GetSubproject(ctx, found.ID)
	if err != nil {
		return "", err
	}
	for _, item := range []*corgi.SubprojectSummary{first, replay, found, &detail.SubprojectSummary} {
		if item.ID != first.ID || item.ParentProjectID != first.ParentProjectID || item.ExternalProjectID != req.ExternalProjectID || item.Status != "PENDING_CONFIGURATION" {
			return "", errors.New("unexpected subproject or status")
		}
	}
	return first.ID, nil
}
