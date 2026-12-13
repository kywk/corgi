# Corgi Web 後端消費端 Go SDK

`github.com/whippet/corgi/sdks/go` 是 Corgi 官方維護的 Web 後端消費端 Go SDK，定位為「標準 A2A 1.0 HTTP+JSON 便利封裝＋必要的 Corgi 執行與治理能力」，**零第三方依賴**（僅使用 Go 1.23 標準庫）。

## 設計重點

- **執行面與管理面嚴格隔離**：
  - 根套件 `package corgi` 提供日常執行期 API（`/v1/agents` 目錄、A2A 1.0 名片探索、送件、輪詢、補件、SSE 串流、取消、訂閱與簽章大檔下載）。
  - 子套件 `github.com/whippet/corgi/sdks/go/admin`（`package admin`）獨立提供管理面操作（Session Cookie／Bearer 登入、消費端登錄、Project Key 與正式環境 Key 申請審核）。
- **保留抽換後路**：除 `client.Agent(alias)` 與 `client.ListAgents(...)` 外，亦可透過 `client.FromCardURL(cardURL)` 或 `client.FromHTTPBaseURL(httpBaseURL)` 直接綁定任意 A2A 1.0 HTTP+JSON 相容服務。
- **預設安全護欄**：
  - 預設停用 HTTP 自動重導向（`CheckRedirect` 回傳 `http.ErrUseLastResponse`）。
  - 預設僅允許 `https://`（本地測試需顯式設定 `AllowInsecureHTTP: true`），並拒絕含 userinfo 的 URL。
  - `DiscoverCard` 與 `DownloadArtifact` 強制驗證同源（scheme + host）。
  - 僅對 `GET` 與固定 `messageId` 的 `SendMessage` 在 `429`（遵守整數秒 `Retry-After`）、`502`/`503`/`504` 或暫時性網路錯誤重試；絕不對 `400`/`401`/`403`/`404`/`409` 或 A2A `-32602` 重試，串流不自動重送。

## 安裝

```bash
go get github.com/whippet/corgi/sdks/go
```

## 快速開始（執行面）

### 1. 建立 Client（Static Token 或 OAuth Client Credentials）

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	corgi "github.com/whippet/corgi/sdks/go"
)

func main() {
	ctx := context.Background()

	// 方式 A：使用 Project Key（靜態憑證）
	tokenProvider := corgi.StaticTokenProvider(os.Getenv("CORGI_ACCESS_TOKEN"))

	// 方式 B：使用 OAuth 2.0 client_credentials（自動快取並在到期前 30 秒續期）
	// tokenProvider, err := corgi.NewOAuthClientCredentialsProvider(corgi.OAuthConfig{
	// 	TokenURL:     "https://idp.example/oauth/token",
	// 	ClientID:     os.Getenv("OAUTH_CLIENT_ID"),
	// 	ClientSecret: os.Getenv("OAUTH_CLIENT_SECRET"),
	// 	Scope:        "discover invoke read resume cancel",
	// 	Audience:     "agent-gateway",
	// })

	client, err := corgi.NewClient(corgi.Config{
		BaseURL:       "https://gateway.example.invalid/corgi",
		TokenProvider: tokenProvider,
	})
	if err != nil {
		log.Fatal(err)
	}

	// 探索已授權的 Agent
	agent := client.Agent("notes-summary")
	card, err := agent.DiscoverCard(ctx)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Discovered:", card.Name, "->", agent.HTTPBaseURL())

	// 送件並退避輪詢至中斷或終態（未指定 MessageID 時自動產生 UUID v4 並於重試中重用）
	task, err := agent.SendAndWait(ctx, corgi.SendMessageRequest{
		Message: corgi.Message{
			Parts: []corgi.Part{corgi.NewDataPart(map[string]any{"text": "週五完成報告"})},
		},
		Configuration: &corgi.SendMessageConfig{ReturnImmediately: true},
	})
	if err != nil {
		log.Fatal(err)
	}

	// 若需補件，沿用原 taskId + contextId 並自動產生新 messageId
	if task.Status.State == corgi.TaskStateInputRequired {
		task, err = agent.ResumeInput(ctx, task.ID, task.ContextID, map[string]any{"text": "補充資訊：限一段"})
		if err != nil {
			log.Fatal(err)
		}
	}
	fmt.Println("Final state:", task.Status.State)
}
```

### 2. 不依賴 `/v1/agents` 目錄（抽換後路）

```go
client, _ := corgi.NewClient(corgi.Config{
	TokenProvider: corgi.StaticTokenProvider(os.Getenv("ACCESS_TOKEN")),
})

// 直接由 Agent Card URL 綁定
agent, err := client.FromCardURL("https://gateway.example.invalid/corgi/agents/notes-summary/.well-known/agent-card.json")

// 或直接由 HTTP+JSON 基底 URL 綁定
agent, err = client.FromHTTPBaseURL("https://gateway.example.invalid/corgi/agents/notes-summary/http")
```

### 3. OAuth 使用者委派權杖（Per-Request Override）

若 Web 後端採 OAuth `authorization_code` 委派模式，可於單次呼叫覆寫權杖：

```go
task, err := agent.SendMessage(ctx, req, corgi.WithToken(userAccessToken))
```

### 4. SSE 串流與訂閱

```go
stream, err := agent.StreamMessage(ctx, corgi.SendMessageRequest{
	Message: corgi.Message{
		Parts: []corgi.Part{corgi.NewDataPart(map[string]any{"text": "週五完成報告"})},
	},
})
if err != nil {
	log.Fatal(err)
}
defer stream.Close()

for stream.Next() {
	ev := stream.Event()
	switch {
	case ev.Task != nil:
		fmt.Println("Initial task:", ev.Task.ID, ev.Task.Status.State)
	case ev.ArtifactUpdate != nil:
		fmt.Println("Artifact:", ev.ArtifactUpdate.Artifact.ArtifactID)
	case ev.StatusUpdate != nil:
		fmt.Println("Status:", ev.StatusUpdate.Status.State)
	}
}
if err := stream.Err(); err != nil {
	log.Fatal(err)
}
```

### 5. 下載受保護大檔

```go
dl, err := agent.DownloadArtifact(ctx, signedDownloadURL)
if err != nil {
	log.Fatal(err)
}
fmt.Println(dl.ContentType, dl.ContentDisposition, len(dl.Data))
```

### 6. 統一錯誤處理

所有非 2xx 回應皆解析為 `*corgi.APIError`，同時支援 Corgi Gateway `{"error":{"code","message"}}` 與 A2A 錯誤格式：

```go
if apiErr, ok := corgi.IsAPIError(err); ok {
	fmt.Printf("HTTP %d code=%s retryable=%v retryAfter=%v msg=%s\n",
		apiErr.StatusCode, apiErr.Code, apiErr.Retryable, apiErr.RetryAfter, apiErr.Message)
}
```

## 管理面子套件（`sdks/go/admin`）

管理面操作請獨立匯入 `github.com/whippet/corgi/sdks/go/admin`，支援 Bearer Token 或 Session Cookie（自動保存與附帶 `gateway_admin_session`）：

```go
import (
	"context"
	"github.com/whippet/corgi/sdks/go/admin"
)

adminClient, err := admin.NewClient(admin.Config{
	BaseURL: "https://gateway.example.invalid/corgi",
	Origin:  "https://admin.example.invalid",
})

// LDAP 或 Bootstrap Token 登入（自動記錄 gateway_admin_session cookie）
_, err = adminClient.LoginWithLDAP(ctx, "operator", password)
defer adminClient.Logout(ctx)

// 登錄 OAuth 消費端
consumer, err := adminClient.PutConsumer(ctx, "notes", "notes-project", "notes-web", admin.PutConsumerRequest{
	Issuer:   "https://idp.example",
	ClientID: "notes-web",
	Enabled:  true,
	Actions:  []string{"discover", "invoke", "read", "resume", "cancel"},
	Targets:  []string{"notes-summary"},
})

// 核發非正式環境 Project Key（一次性 token 須立即安全保管）
issued, err := adminClient.CreateKey(ctx, "notes", "notes-project", admin.CreateKeyRequest{
	Name:         "notes-dev",
	Environment:  "non_prod",
	OwnerActorID: "actor-operator",
	OwningTeam:   "notes-team",
})
```

## 測試與驗證

```bash
cd sdks/go
go vet ./...
go test -race -v ./...
```
