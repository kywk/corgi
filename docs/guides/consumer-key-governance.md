# 消費端 Key 治理操作

應用端如何用 Key 送件與處理錯誤，見[消費端串接指南](consumer-integration.md)。

以具名管理身分登入，確認權限涵蓋整個 Workspace。以下 `W=/v1/admin/workspaces/reports`。以 `lineageId` 代入 `{lineage}`，`id` 只代表單一憑證版本。新憑證與簽章金鑰顯示時立即存入核准的私密資料存放區，稽核只記識別碼及遮罩。

## 核發與調整授權

1. 具 `key.issue` 者以 `GET W/projects` 核對同一 Workspace 的正式 ID，再以 `GET W/api-keys` 讀取 `items` 和 `revision`。下例用兩個合成 ID 示範 `POST W/api-keys`，送出前替換 ID、負責人、團隊與版本。

```json
{
  "name":"報表後端","description":"摘要整合測試","environment":"non_prod",
  "owner":"reports-owner","owningTeam":"reports","revision":42,
  "grants":[
    {"projectId":"prj_019b4a2e-7c12-7000-8000-123456789abc","enabled":true,"actions":["discover","invoke","read"],"targets":["notes-summary"],"createSubproject":false},
    {"projectId":"prj_019b4a2e-7c12-7000-8000-123456789abd","enabled":true,"actions":["read"],"targets":["notes-summary"],"createSubproject":false}
  ]
}
```

2. 非正式環境未指定 `expiresAt` 時採治理上限，初值 30 天。201 回傳 `key` 與一次性 `token`。非正式前綴為 `corgi_test_`，正式為 `corgi_live_`。清單及明細只顯示 `maskedKey`。
3. 正式環境改送 `POST W/key-requests`，指定 `environment:prod`、用途說明及授權。另一位具 `key.approve` 的管理者讀 `GET W/key-requests?status=pending`，確認後 `POST W/key-requests/{request_id}/approve`。原申請人 `POST W/key-requests/{request_id}/issue` 領取一次。各次 POST 帶最新 `revision`，重複領取回 409。
4. 用 `GET W/api-keys/{lineage}` 讀回完整授權。`PATCH W/api-keys/{lineage}` 省略 `grants` 會保留原值，提供時整份取代。傳 `"grants":[]` 會撤回所有專案授權，`null` 無效。只撤回 A 時保留 B 的列，確認 A 查詢遭拒而 B 仍可執行獲准動作。禁止重複專案或跨 Workspace。正式環境擴權需重新申請。409 `revision_conflict` 時重讀並比對，不自動覆寫。
5. 整把 Key 暫停及恢復用 `POST W/api-keys/{lineage}/suspend` 或同層 `resume`，帶 `revision` 與 `reason`。`POST W/api-keys/{lineage}/revoke` 帶 `revision`，不可逆且涵蓋重疊中的所有版本。單一專案的費用警示則使用 `W/projects/{project_id}/api-keys/{lineage}/cost-alerts/{currency}`，需 `budget.write`。

## 輪替 Key

1. 在「API Keys」選取原 Key，確認環境、負責人與團隊已填妥。同範圍輪替沿用譜系並免審；從非正式環境改為正式環境時，送出含原譜系 `replacesLineageId` 的新申請。
2. 選「輪替」，確認重疊期並核發。預設 14 天，預設上限 90 天，實際值以「治理設定」為準。HTTP 操作用 `POST W/api-keys/{lineage}/rotate`，帶 `revision`，可指定 `overlapDays`。核對新 Key 的 `lineageId` 不變且 `supersedesKeyId` 指向舊版。
3. 在重疊期內分批切換宿主。以新 Key 在原 Project 及發布別名讀取輪替前任務，並以原 `messageId` 重送一筆相同請求，確認取得相同的任務 ID。舊 Key 原有的到期時間也會影響切換期限。
4. 切換後確認宿主均已改用新 Key。重疊期結束時核對 `key.rotation_completed`、撤銷稽核及舊 Key 新請求的 401。不要用譜系撤銷來結束單一舊版，否則新版本也會失效。

輪替回 `invalid_state` 時，先確認狀態為 active 且無待交接事項。 [HTTP v1 輪替與期限](../../contracts/http-v1.md#workspace-api-key-欄位與輪替)

## 離職交接

1. 平台管理者確認離職者的 `{actor_id}`、原因與接手團隊，再以 `POST /v1/admin/actors/{actor_id}/offboard` 送出 `reason`。核對回傳的撤銷會話、撤銷指派與待交接 Key 筆數，以及 `key.handover_pending` 的 `due_at`。同一離職操作重送會取得相同結果。
2. 接手者以自己的身分登入，在「API Keys」篩選「待交接」後選「接手」。API 為 `POST W/api-keys/{lineage}/claim`，帶 `revision`，可指定 `owningTeam`。核對 `owner` 已更新為接手者，並查閱接手稽核。
3. 逾期 Key 預設在 14 天後暫停，再經 30 天寬限後撤銷。若已因逾期暫停，先接手，再由具 `key.suspend` 權限的人填寫原因並執行「恢復」。從原宿主送一筆合成請求確認恢復。已撤銷的 Key 依適用的核發流程替換。

[HTTP v1 交接與恢復](../../contracts/http-v1.md#暫停project-狀態交接與複核)

## 串接 webhook

1. 準備 HTTPS 收端，例如 `https://events.example.invalid/corgi`。在「事件訂閱」建立 `sample-receiver`，選擇涵蓋該 Workspace 的訂閱範圍並選取需要的事件，例如 `key.rotation_completed`、`key.handover_pending`、`key.suspended`。操作需要 `event.subscription.write`。收端從私密資料存放區載入建立訂閱時取得的簽章金鑰。
2. 收到 POST 後，用時間戳原始字串、句點及原始 body 的位元組依序串接，驗證 `X-Gateway-Signature` 的 HMAC-SHA256。檢查時間戳與現在相差至多 300 秒，並比對事件 ID 標頭與信封。驗章後以事件 ID 持久化去重，處理成功或確認已處理才回 2xx。跨 Gateway、重試與手動重送都沿用事件 ID。
3. 用合成 Project 觸發一筆治理事件，在「事件訂閱」核對投遞狀態、嘗試次數與事件 ID。暫停收端後再恢復，確認待投遞事件重試成功。需要重送 `dead` 項目時，從投遞清單重新排入原事件，再核對收端的處理筆數。
4. 選「輪替簽章金鑰」後，讓收端使用新、舊金鑰各自驗證簽章，任一有效即可接受。同名簽章標頭可能出現多筆或以逗號合併。Gateway 的雙簽章期間為 24 小時，確認新金鑰已驗證成功後，按輪替時間移除舊金鑰。

本機隔離重跑使用 `./integration/consumer-events.sh`。收端實作、信封格式及退避規則見[Go 驗章範例](../../examples/event-receiver/README.md)與[消費端事件 v1](../../contracts/consumer-events-v1.md)。
