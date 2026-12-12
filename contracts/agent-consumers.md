# EG04 消費端身分與授權

## 部署與權杖

獨立模式的 `GATEWAY_OAUTH_CONFIG` 接受單一 JSON 物件。內嵌模式使用 `gateway.Config.OAuth` 指向 `gateway.OAuthConfig`，其中 `JWKS` 為 JSON 公鑰集。以下模數是佔位值。

```json
{
  "issuer": "https://idp.example",
  "audience": "agent-gateway",
  "jwks": {"keys": [{"kty":"RSA","kid":"signing-1","alg":"RS256","use":"sig","n":"<base64url-modulus>","e":"AQAB"}]}
}
```

未設定時停用 OAuth，Project Key 仍可使用。啟動時以 `internal/identity.NewVerifier` 驗證單一發行者設定，無效設定會阻止啟動。僅信任部署提供的公鑰。輪替時先並列新舊公鑰並重啟所有執行個體，舊權杖失效後移除舊公鑰並再次重啟。

Bearer 存取權杖須符合 `internal/identity.Verifier` 的 RS256 規格，含 `kid`、`typ=at+jwt` 或 `application/at+jwt`、`iss`、`aud`、`iat`、`exp`、`jti`、`client_id`、`sub`、`grant_type`。動作以空格分隔放在 `scope`，只能縮小管理者授予的動作。缺少 scope 或交集為空即拒絕。

| 來源 | 消費端綁定 | principal |
| --- | --- | --- |
| OAuth `client_credentials` | 已啟用的 `(iss, client_id)`，且 `sub=client_id` | `service` |
| OAuth `authorization_code` | 同上，但 `sub` 必須與 `client_id` 不同 | `delegated`，以已驗證的 `(iss, sub)` 區分使用者 |
| Project Key | 核發時建立的 `consumer_id=lineage_id`，每次重查暫停、撤銷、排定撤銷時間與效期 | `service`，輪替後沿用同一主體與授權 |

## 管理 API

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
- Key 由既有核發流程建立，初始允許全部五項動作與所有別名。更新時以譜系 ID 作路徑參數，省略 issuer 與 client_id。不得用 PUT 新建 Key 或在兩種來源間切換。
- `enabled` 預設 false。`actions` 與 `targets` 必須是陣列，啟用時不可為空。動作限 `discover`、`invoke`、`read`、`resume`、`cancel`。目標為符合 `^[a-z0-9][a-z0-9_-]*$` 的發布別名清單，或單獨的 `["*"]`。星號僅涵蓋該 Project。
- 格式錯誤回 400，無動作權限回 403，範圍外讀取或查無資源回 404，消費端 ID 或 OAuth 綁定衝突回 409。衝突不回傳其他專案資料。讀取不含權杖或委派使用者清單。

## B3 接線

每次操作在同一交易內呼叫 `op.resolveConsumer(token)`，傳入去除 Bearer 前綴的憑證。該方法忽略 `X-Gateway-User-ID` 與請求指定的範圍。服務主體的 issuer 固定為 `service`、subject 固定為消費端 ID。回傳的 `Actor.ID` 是消費端 ID，`UserID` 是穩定的內部 `principalID`。OAuth 不建立 Key，也不填 Key 歸因。

以 `WorkspaceID`、`ProjectID` 限定發布查詢，再用 `principal.allows(action, alias)` 檢查實際別名。清單逐筆過濾，呼叫時重新解析。任務及對話另須核對 `consumerID` 與 `principalID`。專案狀態、發布可用性與流量限制由業務入口檢查。B1 保留既有 `gateConsumer` 流程，這些新授權規則尚未套用至舊業務路由。
