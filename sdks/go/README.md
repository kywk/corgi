# Corgi Go SDK

[消費端註冊目標契約](../../docs/requirements/consumer-registration/sdk.md)與[心跳時間線](../../docs/requirements/consumer-registration/heartbeat.md)供開發驗證。已支援離線 Manifest 驗證。現行 `Connect` 尚未使用 Manifest、固定配給版本與 10 秒心跳。

Go 1.23 以上，YAML、離線 JSON Schema 與安全開檔套件版本見 [go.mod](go.mod)。完整驗收使用 Go 1.25 以上的 `testing/synctest` 虛擬時鐘。安裝指令為 `env -u GOROOT go get github.com/whippet/corgi/sdks/go`。

## 離線驗證 Manifest 1.0

`Validate` 不需要端點或憑證。從 `sdks/go` 執行 `env -u GOROOT go test -run 'Manifest|ConsumerRegistration|ExampleValidate' .` 可驗證 [CR01 共用向量](../../integration/testdata/consumer-registration/README.md)及[程式化範例](manifest_test.go)。

```go
m, err := corgi.Validate(corgi.ManifestInput{Path: "corgi.yaml"})
if err != nil { return err }
fmt.Println(m.Normalization, m.ManifestHash)
for _, agent := range m.Agents {
    fmt.Println(agent.Name, agent.Required, agent.RequirementHash)
}
```

`Path` 與 `Document` 擇一。JSON 與單文件 YAML 採 UTF-8。檔案中的 `file` 相對於清單所在目錄，可另用 `ResourceRoot` 縮小允許範圍。程式化宣告若使用 `file`，必須明訂根目錄。以下範例從該目錄讀取正文。

```go
m, err := corgi.Validate(corgi.ManifestInput{
    ResourceRoot: "skills",
    Document: &corgi.ManifestDocument{
        ManifestVersion: "1.0", Project: "accounting", Namespace: "erp",
        Skills: []corgi.ManifestResource{{Name: "check", File: "check.md"}},
        Agents: []corgi.ManifestAgent{{
            Name: "invoice-reviewer",
            RequiredSkills: []any{"erp.check", corgi.ManifestReference{
                Name: "shared.read", Version: "^0.2.3",
            }},
        }},
    },
})
if err != nil { return err }
for _, resource := range m.Resources {
    fmt.Println(resource.Kind, resource.Name, resource.ContentHash)
}
```

- `Project` 接受 Slug、正式 ID 或 `ManifestProject`。Agent 的 `Required` 省略時為 true。nil 清單省略，明列空清單會保留。內嵌 Schema 的精確小數請用 `json.Number`，避免呼叫前先被浮點數四捨五入。只允許文件內片段參照。
- [Manifest 規格](../../docs/requirements/consumer-registration/manifest.md)限制 100 個 Agent、200 個 Skill、50 個 Harness、每篇正文 32 KiB。原檔、展開後緊湊 JSON 和正規化完整 JSON 各限 2 MiB。正文保留換行與空白。用 `m.TextSHA256(resource)` 取得原文純十六進位摘要。
- `m.Canonical()` 回傳計算 manifestHash 的四鍵 JSON。`m.HandshakeProject("manifest")` 或 `"hybrid"` 產生握手的單一 ProjectRequest。`m.Registration(missing)` 只替握手列出的 `[]corgi.ResourceIndex` 附上正文與行為，保留完整索引。兩者只產生 JSON，不送出請求。避免記錄含正文的資料。
- 驗證失敗用 `var e *corgi.SDKError` 和 `errors.As(err, &e)` 讀取 `ConfigurationError` 與 `Code`。修正設定後再試。離線驗證檢查本地循環、欄位和版本語法，正式 ID 與 Slug 的一致性、外部缺件、版本解析與授權由 Gateway 判定。

## 連線與送件

`Connect` 使用 Workspace API Key 與至少一個 Project ID 或 Slug。只驗證本機設定就回傳，每個專案在背景各送一次 `POST /v1/handshake`，每次 `projects` 只有一項。握手回應的 `projects[].accessClient` 表示該專案的消費端身分。`requestAgent`、`registerSkill` 和 `registerHarness` 均不授予 `discover`。授權通過後，立即以正式 ID 讀取 `GET /v1/projects/{id}/availability`。握手 HTTP 200 也可能包含個別拒絕。某個專案慢或失敗時，其他專案仍能服務。

```go
package main

import (
    "context"
    "errors"
    "fmt"
    "log"
    "os"
    "time"

    corgi "github.com/whippet/corgi/sdks/go"
)

func main() {
    ctx := context.Background() // 生命週期與宿主服務一致
    client, err := corgi.Connect(ctx, corgi.Options{
        Endpoint: "https://gateway.example.invalid/corgi",
        APIKey: os.Getenv("CORGI_API_KEY"),
        Projects: []string{"hr-service", "finance"},
    })
    if err != nil { log.Print(err); return }
    defer client.Close()
    off := client.Subscribe(func(e corgi.StatusEvent) {
        log.Print(e.Type, " ", e.ProjectID, " ", e.Alias, " ", e.After.State, " ", e.Reason)
    })
    defer off()

    hr := client.Project("hr-service")
    hiring := hr.Agent("recruitment")
    wait, cancel := context.WithTimeout(ctx, 8*time.Second)
    defer cancel()
    if err := hiring.WaitUntilReady(wait); err != nil {
        log.Print(hiring.Status().State, " ", err)
        return
    }
    call, stop := context.WithTimeout(ctx, 30*time.Second)
    defer stop()
    task, err := hiring.SendAndWait(call, corgi.SendMessageRequest{
        Message: corgi.Message{Parts: []corgi.Part{{Text: "整理職缺"}}},
        Configuration: &corgi.SendMessageConfig{ReturnImmediately: true},
    })
    var projectErr *corgi.ProjectUnavailableError
    var agentErr *corgi.AgentUnavailableError
    switch {
    case errors.As(err, &projectErr):
        log.Print(projectErr.Status.Reason)
    case errors.As(err, &agentErr):
        log.Print(agentErr.Status.Reason)
    case err != nil:
        log.Print("呼叫失敗")
    default:
        fmt.Println(task.ID, task.Status.State)
    }
}
```

- `Project(ref)` 只查本機。未設定回傳 nil，`Project("")` 僅在唯一專案時有效。ID 與 Slug 解析至同一專案後共用狀態。所有重試固定正式 ID，不會改送同名目標。
- `p, err := client.Projects().Open(ctx, "support")` 啟動獨立握手或重驗被拒絕的專案。傳入的 ctx 僅控制加入動作。用 `p.WaitUntilReady(ctx)` 等待專案，或對 `p.Agent(alias)` 等待特定 Agent 或 Group。等待逾時僅取消這次等待。
- `client.Projects().List(ctx, cursor)` 列出可見專案，不會自動加入。`p.Info(ctx)` 查摘要，`p.ListAgents(ctx, cursor)` 分頁查目錄。第一頁傳空字串，下一頁傳 `NextCursor`。僅具 invoke 時，取得 Agent 物件後由背景以 `?alias=` 精查，其他目標的有效期維持原值。
- `Status()` 與 `IsAvailable()` 都不發 HTTP。專案可用不保證目標可用。事件依專案、別名順序通知，類型為 `project.statusChanged` 與 `agent.statusChanged`。回呼應及早返回。取消訂閱或關閉後捨棄待送通知，已開始的回呼自行完成。
- `Options` 的時間欄位設為零採預設值，負數會被拒絕。正常每 30 秒更新（RefreshInterval），每次最多 5 秒（CheckTimeout）。失敗從 5 秒倍增至 60 秒（InitialBackoff、MaxBackoff），遵守較長的 Retry-After。快照有效 90 秒（SnapshotTTL），過期立即擋新工作。狀態檢查不重送業務。
- 專案暫停、目標停用或授權拒絕時，本機阻擋新送件、串流送件和補件。既有任務在暫停時仍可查詢、訂閱及取消，由 Gateway 驗權。若送件時才收到明確拒絕，可用 `corgi.IsAPIError(err)` 取得原始 HTTP 錯誤。共用 Key 到期或收到 401 時，關閉舊連線並用有效 Key 重新 Connect。
- 安全 GET 與固定 messageId 的 SendMessage 遇 429、502–504 或暫時性網路錯誤，最多重試 3 次。省略 messageId 時 SDK 為該次呼叫產生 UUID 並固定重用。串流、取消、預算拒絕及管理寫入不自動重試。
- Corgi 連線拒絕單次覆寫憑證、HTTP 重新導向、跨專案名片及跨來源下載。預設要求 HTTPS，僅本機測試可開啟 `AllowInsecureHTTP`。使用完畢呼叫 `Close()` 或取消 Connect 的 ctx，會停止輪詢並釋放等待者。

## 獨立標準 A2A

使用 `NewClient` 加上完整名片或 HTTP+JSON 網址，不經 Corgi 握手。可用 `StaticTokenProvider` 或 `NewOAuthClientCredentialsProvider`，也可用 `WithToken` 傳入單次委派權杖。此模式不追蹤 Gateway 的可用性。

```go
direct, err := corgi.NewClient(corgi.Config{
    TokenProvider: corgi.StaticTokenProvider(os.Getenv("ACCESS_TOKEN")),
})
if err != nil { return err }
agent, err := direct.FromCardURL("https://agent.example.invalid/.well-known/agent-card.json")
// 已知介面時可改用 direct.FromHTTPBaseURL("https://agent.example.invalid/http")
if err != nil { return err }
task, err := agent.SendMessage(ctx, req, corgi.WithToken(userAccessToken))
```

## 串流、成果與錯誤處理

### SSE 串流與訂閱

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

### 下載受保護大檔

```go
dl, err := agent.DownloadArtifact(ctx, signedDownloadURL)
if err != nil {
	log.Fatal(err)
}
fmt.Println(dl.ContentType, dl.ContentDisposition, len(dl.Data))
```

### 統一錯誤處理

所有非 2xx 回應皆解析為 `*corgi.APIError`，同時支援 Corgi Gateway `{"error":{"code","message"}}` 與 A2A 錯誤格式：

```go
if apiErr, ok := corgi.IsAPIError(err); ok {
	fmt.Printf("HTTP %d code=%s retryable=%v retryAfter=%v\n",
		apiErr.StatusCode, apiErr.Code, apiErr.Retryable, apiErr.RetryAfter)
}
```

## 管理面子套件（`sdks/go/admin`）

僅有 `settings.read` 時，Key 清單回傳[遮罩摘要](../../contracts/http-v1.md#管理清單的唯讀欄位)。若 `key.LineageID == ""`，僅顯示名稱、狀態與可見專案。不可將列 ID 當成譜系或用空的動作與目標覆寫授權。

用 `ListAccessClients(ctx, workspaceID)` 讀取 Workspace 身分與整體 revision。更新時沿用 Key 的 Grant 結構，明列完整授權，衝突時重新讀取並核對變更。以下以既有身分為例。

```go
page, err := adminClient.ListAccessClients(ctx, workspaceID)
if err != nil { return err }
for _, item := range page.Items {
    if item.AccessClient == selectedID {
        _, err = adminClient.PutAccessClient(ctx, workspaceID, selectedID, admin.PutAccessClientRequest{
            Name: item.Name, Enabled: true, Grants: item.Grants, Revision: page.Revision,
        })
        return err
    }
}
```

新建 Key、申請及 OAuth 消費端時，省略 `AccessClient` 會建立獨立身分。只有明確指定相同 ID 才共用身分，例如在下方核發前設定 `req.AccessClient = selectedID`。從 `issued.Key.AccessClient`、Key 詳情、申請或 Consumer 回應核對歸屬。授權取身分與憑證的交集，新增動作為 `requestAgent`、`registerSkill` 和 `registerHarness`。

管理面操作請獨立匯入 `github.com/whippet/corgi/sdks/go/admin`，支援 Bearer Token 或 Session Cookie（自動保存與附帶 `gateway_admin_session`）：

```go
import (
	"context"
	"github.com/whippet/corgi/sdks/go/admin"
)

func issue(ctx context.Context, workspaceID, projectID, ownerID, password string, save func(string) error) error {
	adminClient, err := admin.NewClient(admin.Config{
		BaseURL: "https://gateway.example.invalid/corgi",
		Origin:  "https://admin.example.invalid",
	})

	if err != nil {
		return err
	}
	// LDAP 登入（自動記錄 gateway_admin_session cookie）
	_, err = adminClient.LoginWithLDAP(ctx, "operator", password)
	if err != nil {
		return err
	}
	defer adminClient.Logout(ctx)

	// 登錄 OAuth 消費端
	_, err = adminClient.PutConsumer(ctx, workspaceID, projectID, "notes-web", admin.PutConsumerRequest{
		Issuer:   "https://idp.example",
		ClientID: "notes-web",
		Enabled:  true,
		Actions:  []string{"discover", "invoke", "read", "resume", "cancel"},
		Targets:  []string{"notes-summary"},
	})

	if err != nil {
		return err
	}

	// 非正式環境直接核發。projectID 必須是正式 ID。
	page, err := adminClient.ListKeys(ctx, workspaceID, "")
	if err != nil {
		return err
	}
	req := admin.CreateKeyRequest{
		Name: "notes-dev", Environment: "non_prod",
		Owner: ownerID, OwningTeam: "notes-team", Revision: page.Revision,
		Grants: []admin.Grant{{
			ProjectID: projectID, Enabled: true,
			Actions: []string{"discover", "invoke", "read"},
			Targets: []string{"notes-summary"},
		}},
	}
	issued, err := adminClient.CreateKey(ctx, workspaceID, req)
	if err != nil {
		return err
	}
	// 將 issued.Token 直接交給機密儲存服務，不記錄到日誌。
	return save(issued.Token)
}
```

- Workspace 前綴為 `/v1/admin/workspaces/{workspace}`。透過 `GetKey` 取得最新 revision，使用 `UpdateKey` 更新 `/api-keys/{lineage}`。省略 Grants 保留授權，傳入 `&grants` 會整份取代。若要撤回全部專案授權，使用 `grants := []admin.Grant{}` 並傳 `&grants`。勿傳指向 nil 切片的指標，這會序列化成 Gateway 拒絕的 `null`。核發時至少啟用一個 active 專案。OAuth 登錄另用 `PutConsumer`。
- 正式環境用 `CreateKeyRequest(ctx, workspaceID, req)` 申請，環境改為 `prod`。`ListKeyRequests(ctx, workspaceID, admin.ListKeyRequestsQuery{Status:"pending"})` 查同一 Workspace 的 `/key-requests`。由另一位管理員以 `ApproveKeyRequest` 或 `RejectKeyRequest` 覆核。
- 正式領取由具 `key.issue` 的原申請人使用核准單 ID 呼叫 `POST /key-requests/{request_id}/issue`，帶最新 Workspace `revision`。例如 `issued, err := requester.IssueKeyRequest(ctx, workspaceID, approved.ID, revision)`，確認 `err == nil` 後將 `issued.Token` 直接存入機密儲存服務，勿記錄明文。成功回 201，非申請人回 404，重複領取回 409。回應遺失時先查申請狀態，勿自動重送。
- 待交接的 Key 由具 `key.issue` 的接手人以自己的身分呼叫 `POST /api-keys/{lineage}/claim`，帶最新 Workspace `revision`。例如 `key, err := successor.ClaimKey(ctx, workspaceID, lineageID, admin.ClaimKeyRequest{Revision: revision, OwningTeam: "ops"})`，成功後核對 `key.Owner`。省略 `OwningTeam`會保留原團隊。成功回 200，僅回傳更新後的 Key，不含 token。
- `RotateKey`、`SuspendKey`、`ResumeKey`、`RevokeKey` 都以譜系操作，影響該 Key 的所有專案。撤銷不可逆。
- `GetProjectAvailability` 與 `GetPublicationAvailability` 讀取開關和 revision。寫入用 `SetProjectAvailability(ctx, workspaceID, projectID, enabled, revision)` 或 `SetPublicationAvailability(ctx, workspaceID, projectID, alias, enabled, revision)`。遇 409 重讀差異，不自動覆寫。

## 驗證

在儲存庫的 `sdks/go` 執行下列指令。Go 1.25 以上才能執行讀取 B0 共用樣本的 AT-31、32、33、35。舊工具鏈只執行其餘測試。

```bash
env -u GOROOT go vet ./...
env -u GOROOT go test -count=1 -race -v ./...
```

Corgi 模式只接受同源、同部署前綴的 `/artifacts/download`，且查詢字串必須含唯一的 `project`，值為目前專案正式 ID。將 Gateway 提供的簽章網址原樣傳入，勿自行組合或替換參數。
