# 消費端身分與授權

> 歷史參考，不是現行契約。見[說明](README.md)。

## Access Client 與憑證

Access Client 在 Workspace 內持久存在。具名管理者以 key.issue 操作 `GET /v1/admin/workspaces/{workspace_id}/access-clients` 取得清單與 Workspace revision。以 `PUT /v1/admin/workspaces/{workspace_id}/access-clients/{accessClient}` 建立或取代身分和 Project 授權上限。ID 使用 ac_ 加 1–125 個 ASCII 英數、底線或連字號。範例的 name、enabled、grants、revision 均須提供。省略原有 Project 會清空該 Project 的權限，保留歷史參照。停用整個 Client 會阻擋所屬憑證。操作前須涵蓋原有與新清單的全部範圍。

API Key 核發、正式環境申請與 OAuth consumer 建立可明選 `accessClient`。省略時分配新的獨立身分，初始上限依該次授權設定。不同服務不可因同名而共用。綁定後不可重新指定。權限為 Workspace、Project、Client 與憑證的交集，OAuth 再限 token scopes。啟用純申請權限 requestAgent、registerSkill、registerHarness 時允許 targets 為空陣列，不授予探索、執行或管理權限。申請端點按註冊工作包另行交付。

## Workspace API Key

Corgi SDK 使用 Gateway 位址、Workspace API Key 和至少一個 Project ID 或 Slug。HTTP 使用 `Authorization: Bearer <API Key>`。Key 只決定 Workspace，`POST /v1/handshake` 與 `GET /v1/projects` 以外的 Corgi 操作還要指定專案。握手成功不授予額外權限。[HTTP v1](http-v1.md#消費端) 說明狀態、目錄及下載特例。

管理者以具名會話在 `/v1/admin/workspaces/{workspace_id}/api-keys` 核發非正式 Key，正式環境走同層 `key-requests`。以 `PATCH /v1/admin/workspaces/{workspace_id}/api-keys/{lineage}` 送目前 `revision` 與完整 `grants`。每列使用同一 Workspace 的正式 ID，`enabled` 表示此 Key 能否存取該專案。沒有預設的全域權限。

```json
{"revision":42,"grants":[{"projectId":"prj_019b4a2e-7c12-7000-8000-123456789abc","enabled":true,"actions":["discover","invoke","read"],"targets":["summary"],"createSubproject":false}]}
```

`discover` 用於探索，`invoke` 送件，`read` 查任務與成果，`resume` 續行，`cancel` 取消。`targets` 是專案內發布別名，單獨的 `["*"]` 只涵蓋此列專案。新工作還要通過專案、Agent 或 Group 開關及合格成員檢查。撤回一列後，存取該專案回 404 `project_inaccessible`，其他列不受影響。Key 失效則所有專案拒絕新請求。

獨立 A2A 可直連受信任的完整名片或 HTTP 介面，以 OAuth 服務或委派權杖呼叫，不經 Corgi 握手。連到 Corgi 時仍使用含專案的網址。OAuth 限 A2A、MCP 及授權成果下載，無法用於 Corgi 專案清單、目錄、握手或狀態查詢。管理會話、OAuth 與 Workspace API Key 各自驗權。

## 部署與權杖

獨立模式的 `GATEWAY_OAUTH_CONFIG` 接受單一 JSON 物件。內嵌模式使用 `gateway.Config.OAuth` 指向 `gateway.OAuthConfig`，其中 `JWKS` 為 JSON 公鑰集。以下模數是佔位值。

```json
{
  "issuer": "https://idp.example",
  "audience": "agent-gateway",
  "jwks": {"keys": [{"kty":"RSA","kid":"signing-1","alg":"RS256","use":"sig","n":"<base64url-modulus>","e":"AQAB"}]}
}
```

未設定時停用 OAuth，Workspace API Key 仍可使用。啟動時以 `internal/identity.NewVerifier` 驗證單一發行者設定，無效設定會阻止啟動。僅信任部署提供的公鑰。輪替時先並列新舊公鑰並重啟所有執行個體，舊權杖失效後移除舊公鑰並再次重啟。

Bearer 存取權杖須符合 `internal/identity.Verifier` 的 RS256 規格，含 `kid`、`typ=at+jwt` 或 `application/at+jwt`、`iss`、`aud`、`iat`、`exp`、`jti`、`client_id`、`sub`、`grant_type`。動作以空格分隔放在 `scope`，只能縮小管理者授予的動作。缺少 scope 或交集為空即拒絕。

| 來源 | 消費端綁定 | principal |
| --- | --- | --- |
| OAuth `client_credentials` | 已啟用的 `(iss, client_id)`，且 `sub=client_id` | `service` |
| OAuth `authorization_code` | 同上，但 `sub` 必須與 `client_id` 不同 | `delegated`，以已驗證的 `(iss, sub)` 區分使用者 |
| Workspace API Key | 依 Workspace、譜系與 Project 找到各自的消費端，每次重查暫停、撤銷、排定撤銷時間與效期 | `service`，輪替後沿用同一主體與授權 |

## OAuth 綁定管理 API

`P=/v1/admin/workspaces/{workspace_id}/projects/{project_id}`。沿用 [HTTP v1 管理認證](http-v1.md)，逐次檢查涵蓋該 Project 的 `key.issue`。封存專案拒絕寫入。

| 方法與路徑 | 成功回應 |
| --- | --- |
| `PUT P/consumers/{consumer_id}` | 200，建立 OAuth 綁定或整份替換授權，回傳設定及 `consumer_id`，稽核動作為 `consumer.update` |
| `GET P/consumers/{consumer_id}` | 200，回傳同一格式的設定 |
| `GET P/consumers` | 200，回傳 `{"consumers":[...]}`，依 `consumer_id` 排序且限於路徑指定的專案 |

OAuth PUT 範例

```json
{
  "issuer": "https://idp.example",
  "client_id": "summary-backend",
  "enabled": true,
  "actions": ["discover", "invoke", "read"],
  "targets": ["summary"]
}
```

- OAuth 新增時須指定設定中的 issuer 與 client_id。每筆消費端固定一個來源。每次更新帶回相同的兩個欄位。停用保留綁定。
- `P/consumers` 只讀寫獨立 OAuth 綁定，不接受以譜系 ID 更新 Key 授權。
- `enabled` 預設 false。`actions` 與 `targets` 必須是陣列，啟用時不可為空。動作限 `discover`、`invoke`、`read`、`resume`、`cancel`。目標為符合 `^[a-z0-9][a-z0-9_-]*$` 的發布別名清單，或單獨的 `["*"]`。星號僅涵蓋該 Project。
- 格式錯誤回 400，無動作權限回 403，範圍外讀取或查無資源回 404，消費端 ID 或 OAuth 綁定衝突回 409。衝突不回傳其他專案資料。讀取不含權杖或委派使用者清單。

## 執行時隔離

每次操作在同一交易內呼叫 `op.resolveConsumer(token)`，傳入去除 Bearer 前綴的憑證。在憑證限定的 Workspace 內解析路徑專案，重查授權與主體。OAuth 還須符合原綁定專案。服務主體的 issuer 固定為 `service`、subject 固定為消費端 ID。回傳的 `Actor.ID` 是消費端 ID，`UserID` 是穩定的內部 `principalID`。OAuth 不建立 Key，也不填 Key 歸因。

以 `WorkspaceID`、`ProjectID` 限定發布查詢，再用 `principal.allows(action, alias)` 檢查實際別名。清單逐筆過濾，呼叫時重新解析。任務及對話另須核對 `consumerID` 與 `principalID`。專案狀態、發布可用性與流量限制由業務入口檢查。[目錄](http-v1.md#消費端)與 [A2A、MCP](../../contracts/a2a.md) 使用相同的消費端授權。

[一般專案原生任務](http-v1.md#一般專案原生任務)依原需求名查詢與取消。獨立 A2A 仍使用發布別名。

子案依需求名查詢、取消、回填工具、查核回條及讀取技能載入證據時，依[子案原生任務](http-v1.md#子案原生任務sp7)逐次驗權。這五條路由在查任務前將專案不存在與不可見統一為 403 `project_inaccessible`。原主體與接受時需求快照仍須匹配。
