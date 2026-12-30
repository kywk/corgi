package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	corgi "github.com/kywk/corgi/sdks/go"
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

type command struct {
	min, max int
	run      func(ctx context.Context, c *corgi.Client, project string, args []string) (any, error)
}

// commands 的參數數量不含 PROJECT。
var commands = map[string]command{
	"discover list": {0, 1, func(ctx context.Context, c *corgi.Client, project string, args []string) (any, error) {
		page, err := c.ListAgents(ctx, project, "", args...)
		return page.Data, err
	}},
	"discover get": {1, 1, func(ctx context.Context, c *corgi.Client, project string, args []string) (any, error) {
		return c.GetAgent(ctx, project, args[0])
	}},
	"subproject list": {0, 1, func(ctx context.Context, c *corgi.Client, project string, args []string) (any, error) {
		filters := url.Values{}
		if len(args) == 1 {
			filters.Set("cursor", args[0])
		}
		return c.ListSubprojects(ctx, project, filters)
	}},
	"subproject create": {3, 3, func(ctx context.Context, c *corgi.Client, project string, args []string) (any, error) {
		return c.CreateSubproject(ctx, project, args[0], args[1], args[2])
	}},
	"subproject archive": {3, 3, archive},
	"a2a send": {2, 2, onAgent(func(ctx context.Context, c *corgi.Client, agent corgi.Agent, file string) (any, error) {
		body, err := object(file)
		if err != nil {
			return nil, err
		}
		return c.SendMessage(ctx, agent, body)
	})},
	"a2a get": {2, 2, onAgent(func(ctx context.Context, c *corgi.Client, agent corgi.Agent, task string) (any, error) {
		return c.GetTask(ctx, agent, task)
	})},
	"a2a cancel": {2, 2, onAgent(func(ctx context.Context, c *corgi.Client, agent corgi.Agent, task string) (any, error) {
		return c.CancelTask(ctx, agent, task)
	})},
}

func archive(ctx context.Context, c *corgi.Client, project string, args []string) (any, error) {
	revision, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil || revision < 1 {
		return nil, errors.New("REVISION 必須為正整數")
	}
	return c.ArchiveSubproject(ctx, project, args[0], args[2], revision)
}

// onAgent 先以別名取得 Agent，再執行 A2A 操作。
func onAgent(call func(context.Context, *corgi.Client, corgi.Agent, string) (any, error)) func(context.Context, *corgi.Client, string, []string) (any, error) {
	return func(ctx context.Context, c *corgi.Client, project string, args []string) (any, error) {
		agent, err := c.GetAgent(ctx, project, args[0])
		if err != nil {
			return nil, err
		}
		return call(ctx, c, agent, args[1])
	}
}

func verifyReceipt(ctx context.Context, c *corgi.Client, task, receiptFile, outputFile string) (any, error) {
	receipt, err := object(receiptFile)
	if err != nil {
		return nil, err
	}
	output, err := os.ReadFile(outputFile)
	if err != nil {
		return nil, err
	}
	keys, err := c.FetchJWKS(ctx)
	if err != nil {
		return nil, err
	}
	if !corgi.VerifyReceipt(receipt, keys, task, output) {
		return nil, errors.New("回條驗證失敗")
	}
	return corgi.Object{"verified": true, "taskId": task}, nil
}

func run(ctx context.Context, args []string) (any, error) {
	blank := func(arg string) bool { return strings.TrimSpace(arg) == "" }
	if len(args) < 3 || slices.ContainsFunc(args, blank) {
		return nil, errors.New(usage)
	}
	base, key := os.Getenv("CORGI_ENDPOINT"), os.Getenv("CORGI_API_KEY")
	if base == "" || key == "" {
		return nil, errors.New("請設定 CORGI_ENDPOINT 與 CORGI_API_KEY")
	}
	c := corgi.NewClient(base, key)
	if args[0] == "verify-receipt" && len(args) == 4 {
		return verifyReceipt(ctx, c, args[1], args[2], args[3])
	}
	cmd, ok := commands[args[0]+" "+args[1]]
	if rest := args[3:]; ok && len(rest) >= cmd.min && len(rest) <= cmd.max {
		return cmd.run(ctx, c, args[2], rest)
	}
	return nil, errors.New(usage)
}
