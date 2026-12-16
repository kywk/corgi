# Rudy 私人歷程與診斷交接範例

在工作台登入後，切到有任務紀錄的 Project，從任務明細開啟 Rudy。送出問題後可在私人歷程開啟原會話，或在查詢診斷後選「儲存到私人歷程」。在私人對話選「預覽交接摘要」，確認目標、已查項目、結果、待確認事項及工作識別後，產生並複製交接連結。

請有該 Project 存取權的同事用自己的帳號開啟連結。具有任務讀權的同事可以重讀工作及開啟原始紀錄。用缺少任務讀權的具名帳號開啟，應顯示無法讀取證據。回到送出者的私人歷程刪除對話，再用同事的帳號重開連結，確認工作仍可讀。具稽核權限的帳號可依交接識別查詢 `rudy.handoff.share`。

從隔離試跑明細開啟 Rudy 也可進入同一流程。逾時後可核對 Gateway 回收與 Worker 回收狀態。若是 Gateway 實測，先從實測明細開啟 Rudy，再選擇存放私人會話的 Workspace。

## HTTP 範例

以下使用示意 ID。請用登入工作台後取得的各自 session，在採用同一 Gateway 的隔離環境操作。

```sh
project=prj_00000000-0000-4000-8000-000000000001
root="$GATEWAY_URL/v1/admin/workspaces/team-alpha/rudy"
conversation=$(curl -fsS -b "$OWNER_COOKIE_JAR" -H 'Content-Type: application/json' \
  --data '{"evidence":{"kind":"task","work_id":"sample-task"}}' \
  "$root/conversations?project_id=$project" | jq -r '.conversation_id')
preview=$(curl -fsS -b "$OWNER_COOKIE_JAR" -X POST "$root/conversations/$conversation/handoff-preview?project_id=$project")
printf '%s\n' "$preview" | jq '.summary'
```

核對摘要後執行確認及接手者查詢。

```sh
handoff=$(printf '%s\n' "$preview" | jq '{preview_token}' | \
  curl -fsS -b "$OWNER_COOKIE_JAR" -H 'Content-Type: application/json' --data-binary @- \
    "$root/conversations/$conversation/handoffs?project_id=$project" | jq -r '.handoff_id')
curl -fsS -b "$RECIPIENT_COOKIE_JAR" "$root/handoffs/$handoff?project_id=$project" | jq '.summary'
curl -fsS -b "$OWNER_COOKIE_JAR" -X DELETE "$root/conversations/$conversation?project_id=$project"
```

在允許測試 fixture 複製 Flyway 資料庫的隔離環境，執行 `go test -count=1 ./internal/gateway -run '^TestPostgresRudyHistory(Handoff|GatewayAudit|Sandbox)$'`。 [API 契約](../../contracts/rudy-history-v1.md) · [RUDY-06 驗收](../../integration/README.md#rudy-06-私人歷程與交接)
