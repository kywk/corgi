package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	corgi "github.com/whippet/corgi/sdks/go"
)

const usage = `用法（環境變數 CORGI_ENDPOINT、CORGI_API_KEY）
  corgi discover list PROJECT [CURSOR]
  corgi discover get PROJECT ALIAS
  corgi subproject list PROJECT [CURSOR]
  corgi subproject create PROJECT EXTERNAL_ID NAME IDEMPOTENCY_KEY
  corgi subproject archive PROJECT CHILD_ID REVISION REASON
  corgi a2a send PROJECT ALIAS REQUEST.json
  corgi a2a get PROJECT ALIAS TASK_ID
  corgi a2a cancel PROJECT ALIAS TASK_ID
  corgi verify-receipt TASK_ID RECEIPT.json OUTPUT_FILE`

func main() {
	args := os.Args[1:]
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Println(usage)
		return
	}
	result, err := run(context.Background(), args)
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(result)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func object(path string) (corgi.Object, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var obj corgi.Object
	if err = json.Unmarshal(b, &obj); err != nil || obj == nil {
		return nil, fmt.Errorf("%s 必須是 JSON 物件", path)
	}
	return obj, nil
}

func run(ctx context.Context, args []string) (any, error) {
	invalid := errors.New(usage)
	if len(args) < 3 {
		return nil, invalid
	}
	for _, arg := range args {
		if strings.TrimSpace(arg) == "" {
			return nil, invalid
		}
	}
	base, key := os.Getenv("CORGI_ENDPOINT"), os.Getenv("CORGI_API_KEY")
	if base == "" || key == "" {
		return nil, errors.New("請設定 CORGI_ENDPOINT 與 CORGI_API_KEY")
	}
	c := corgi.NewClient(base, key)
	if args[0] == "verify-receipt" && len(args) == 4 {
		receipt, err := object(args[2])
		if err != nil {
			return nil, err
		}
		output, err := os.ReadFile(args[3])
		if err != nil {
			return nil, err
		}
		keys, err := c.FetchJWKS(ctx)
		if err != nil {
			return nil, err
		}
		if !corgi.VerifyReceipt(receipt, keys, args[1], output) {
			return nil, errors.New("回條驗證失敗")
		}
		return corgi.Object{"verified": true, "taskId": args[1]}, nil
	}
	project, rest := args[2], args[3:]
	switch args[0] + " " + args[1] {
	case "discover list":
		if len(rest) > 1 {
			return nil, invalid
		}
		page, err := c.ListAgents(ctx, project, "", rest...)
		return page.Data, err
	case "discover get":
		if len(rest) != 1 {
			return nil, invalid
		}
		return c.GetAgent(ctx, project, rest[0])
	case "subproject list":
		if len(rest) > 1 {
			return nil, invalid
		}
		filters := url.Values{}
		if len(rest) == 1 {
			filters.Set("cursor", rest[0])
		}
		return c.ListSubprojects(ctx, project, filters)
	case "subproject create":
		if len(rest) != 3 {
			return nil, invalid
		}
		return c.CreateSubproject(ctx, project, rest[0], rest[1], rest[2])
	case "subproject archive":
		if len(rest) != 3 {
			return nil, invalid
		}
		revision, err := strconv.ParseInt(rest[1], 10, 64)
		if err != nil || revision < 1 {
			return nil, errors.New("REVISION 必須為正整數")
		}
		return c.ArchiveSubproject(ctx, project, rest[0], rest[2], revision)
	case "a2a send", "a2a get", "a2a cancel":
		if len(rest) != 2 {
			return nil, invalid
		}
		agent, err := c.GetAgent(ctx, project, rest[0])
		if err != nil {
			return nil, err
		}
		switch args[1] {
		case "send":
			body, err := object(rest[1])
			if err != nil {
				return nil, err
			}
			return c.SendMessage(ctx, agent, body)
		case "get":
			return c.GetTask(ctx, agent, rest[1])
		case "cancel":
			return c.CancelTask(ctx, agent, rest[1])
		}
	}
	return nil, invalid
}
