# 消費端 Key 治理操作

以下以 `sample-project`、`reports` Workspace 與 `sample-receiver` 訂閱示範。先在工作台選取目標 Project，確認操作者的權限涵蓋該 Key 的所有 Workspace。新憑證與簽章金鑰請在顯示時存入核准的私密資料存放區；驗收與稽核使用 Key ID、譜系 ID 或事件 ID。

## 輪替 Key

1. 在「API Keys」選取原 Key，確認環境、負責人與團隊已填妥。舊 Key 的環境可補登一次。同範圍輪替沿用譜系並免審；擴大 Workspace 範圍或從非正式環境改為正式環境時，送出含原譜系 `replaces_lineage_id` 的新申請。
2. 選「輪替」，確認重疊期並核發。預設 14 天，預設上限 90 天，實際值以「治理設定」為準。HTTP 操作用 `POST /v1/admin/projects/sample-project/keys/{key_id}/rotate`，可在請求指定 `overlap_days`。核對新 Key 的 `lineage_id`、`supersedes_key_id` 與舊 Key 的 `revoke_after`。
3. 在重疊期內分批切換宿主。用原使用者在 `reports` 送件、讀取輪替前任務與結果，並以原冪等鍵重送一筆相同請求，確認取得相同的任務 ID。舊 Key 原有的到期時間也會影響切換期限。
4. 切換後確認宿主均已改用新 Key。重疊期結束時核對 `key.rotation_completed`、撤銷稽核及舊 Key 新請求的 401。需要提前終止舊 Key 時，先確認在途工作，因撤銷會啟動取消流程。

輪替回 `metadata_required` 時，先補登缺少的中繼資料。回 `invalid_state` 時，先在同一譜系查明是否已核發後繼 Key。 [HTTP v1 輪替與期限](../../contracts/http-v1.md#project-key-欄位與輪替)

## 離職交接

1. 平台管理者確認離職者的 `{actor_id}`、原因與接手團隊，再以 `POST /v1/admin/actors/{actor_id}/offboard` 送出 `reason`。核對回傳的撤銷會話、撤銷指派與待交接 Key 筆數，以及 `key.handover_pending` 的 `due_at`。同一離職操作重送會取得相同結果。
2. 接手者以自己的身分登入，在「API Keys」篩選「待交接」後選「接手」。API 為 `POST /v1/admin/projects/sample-project/keys/{key_id}/claim`，可指定 `owning_team`。核對 `owner_actor_id` 已更新為接手者，並查閱接手稽核。
3. 逾期 Key 預設在 14 天後暫停，再經 30 天寬限後撤銷。若已因逾期暫停，先接手，再由具 `key.suspend` 權限的人填寫原因並執行「恢復」。從原宿主送一筆合成請求確認恢復。已撤銷的 Key 依適用的核發流程替換。

實際退回 G2 前，先以唯讀清單盤點暫停 Key。舊 Gateway 可能允許仍有效的暫停 Key，應在切回前由憑證管理者確認哪些 Key 須先撤銷。 [HTTP v1 交接與恢復](../../contracts/http-v1.md#暫停project-狀態交接與複核) · [退回清單指令](../../integration/README.md#退回演練與暫停-key-清單)

## 串接 webhook

1. 準備 HTTPS 收端，例如 `https://events.example.invalid/corgi`。在「事件訂閱」建立 `sample-receiver`，指定 `sample-project` 並選取需要的事件，例如 `key.rotation_completed`、`key.handover_pending`、`key.suspended`。操作需要 `event.subscription.write`。收端從私密資料存放區載入建立訂閱時取得的簽章金鑰。
2. 收到 POST 後，用時間戳原始字串、句點及原始 body 的位元組依序串接，驗證 `X-Gateway-Signature` 的 HMAC-SHA256。檢查時間戳與現在相差至多 300 秒，並比對事件 ID 標頭與信封。驗章後以事件 ID 持久化去重，處理成功或確認已處理才回 2xx。跨 Gateway、重試與手動重送都沿用事件 ID。
3. 用合成 Project 觸發一筆治理事件，在「事件訂閱」核對投遞狀態、嘗試次數與事件 ID。暫停收端後再恢復，確認待投遞事件重試成功。需要重送 `dead` 項目時，從投遞清單重新排入原事件，再核對收端的處理筆數。
4. 選「輪替簽章金鑰」後，讓收端使用新、舊金鑰各自驗證簽章，任一有效即可接受。同名簽章標頭可能出現多筆或以逗號合併。Gateway 的雙簽章期間為 24 小時，確認新金鑰已驗證成功後，按輪替時間移除舊金鑰。

本機隔離重跑使用 `./integration/consumer-events.sh`。收端實作、信封格式及退避規則見[Go 驗章範例](../../examples/event-receiver/README.md)與[消費端事件 v1](../../contracts/consumer-events-v1.md)。
