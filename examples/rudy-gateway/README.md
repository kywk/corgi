# 範例：透過 Rudy 接上第一個 Gateway

以具名平台管理者登入工作台並選取「Rudy」。在有模型清冊與 Chat Completions 的 OpenAI 相容服務準備測試模型及憑證。

1. 填寫 Provider ID `example-gateway`、顯示名稱及 API 基底 URL `https://gateway.example.com/v1`，儲存草稿。從密碼欄位設定測試憑證並儲存。
2. 探索模型清冊，選擇要啟用的模型。核對平台驗證配額、輸入估算與本次硬上限，再執行指定模型實測。
3. 依工作 ID 重開實測紀錄，查看通過狀態與實際輸入、輸出 Token。逾時時先開啟該筆工作，確認用量狀態後再決定是否重試。
4. 若改了端點或憑證，重新探索並只實測要確認的模型。從「模型版本比較」核對前後連線與工作。檢查全平台範圍、Provider／模型、草稿版本、實測工作及確認身分後啟用。
5. 由頂列開啟 Rudy 接續提問。在「客服模型與備援」核對主要模型並設定備援順序。[線上客服範例](../rudy-chat/README.md)

API 客戶端從 [Rudy Gateway v1 契約](../../contracts/rudy-gateway-v1.md)取得各步驟的路徑及欄位。實測時以目前 API 回傳值組成請求，為同一送出意圖保留原 `Idempotency-Key`。

```http
POST /v1/admin/workbench/rudy/gateway/verifications
Content-Type: application/json
Idempotency-Key: example-first-probe

{"model_id":"example-chat","connection_version":2,"hard_limit_tokens":128}
```

此範例用專用資料庫、測試 IdP 與本機上游服務重播。執行方式見 [Rudy 整合驗收](../../integration/README.md#rudy-首次接入)。

從實測明細開啟 Rudy，即可選 Workspace、預覽摘要並轉交該筆證據。 [診斷交接範例](../rudy-history/README.md)
