# 範例：透過 Rudy 接上第一個 Gateway

在尚未完成首個 Gateway 接入的隔離環境，以具有 `provider.settings.write` 的具名平台管理者登入工作台並選取「Rudy」。在有模型清冊與 Chat Completions 的 OpenAI 相容服務準備測試模型及憑證。

1. 填寫 Provider ID `example-gateway`、顯示名稱及 API 基底 URL `https://gateway.example.com/v1`，儲存草稿。從密碼欄位設定測試憑證並儲存。可按「用 Rudy 詢問草稿」核對草稿版號與固定引導。 [草稿引用契約](../../contracts/rudy-chat-v1.md#草稿頁面引用)
2. 探索模型清冊，選擇要啟用的模型。核對平台驗證配額、輸入估算與本次硬上限，再執行指定模型實測。
3. 依工作 ID 重開實測紀錄，查看原模型的結果與實際輸入、輸出 Token。逾時時，先開啟原工作確認失敗及用量待確認狀態。客服備援可解說原因，原證據仍須以指定模型的實測紀錄為準。
4. 若改了端點或憑證，重新探索並只實測要確認的模型。從「模型版本比較」核對前後連線與工作。檢查全平台範圍、Provider／模型、草稿版本、實測工作及確認身分後啟用。
5. 由頂列開啟 Rudy 接續提問。在「客服模型與備援」核對主要模型並設定備援順序。[線上客服範例](../rudy-chat/README.md)

API 客戶端從 [Rudy Gateway v1 契約](../../contracts/rudy-gateway-v1.md)取得各步驟的路徑及欄位。實測時以目前 API 回傳值組成請求，為同一送出意圖保留原 `Idempotency-Key`。

```http
POST /v1/admin/workbench/rudy/gateway/verifications
Content-Type: application/json
Idempotency-Key: example-first-probe

{"model_id":"example-chat","connection_version":2,"hard_limit_tokens":128}
```

從回應記下 `id`，以 `GET /v1/admin/workbench/rudy/gateway/verifications/{work_id}` 查原工作。同一送件重送時沿用原本文及冪等鍵。確定要對同一模型另開實測時，使用新鍵並傳 `previous_work_id`。前一筆用量仍待確認時，一併傳 `accept_unknown_usage:true`。

完成環境準備後，從儲存庫根目錄執行 `./integration/rudy.sh RUDY-02`，以測試 IdP 與本機上游重播接入及客服備援。 [Rudy 整合驗收](../../integration/README.md#rudy-首次接入)

從實測明細開啟 Rudy，即可選 Workspace、預覽摘要並轉交該筆證據。 [診斷交接範例](../rudy-history/README.md)
