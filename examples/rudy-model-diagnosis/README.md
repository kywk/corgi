# 查詢模型阻擋原因

在隔離環境準備已就緒的 Provider、清冊中已啟用的模型，以及測試 Workspace 與其下的 Project。先維持該 Workspace 尚未獲 Provider 授權。將下方識別碼換成實際值。`CORGI_ADMIN_COOKIE_JAR` 指向已登入工作台的具名管理 session Cookie 檔。

```sh
curl --silent --show-error --fail-with-body --get \
  --cookie "${CORGI_ADMIN_COOKIE_JAR}" \
  --data-urlencode 'project_id=prj_00000000-0000-4000-8000-000000000001' \
  --data-urlencode 'provider_id=atlas' \
  --data-urlencode 'model_id=summary-v1' \
  "${CORGI_GATEWAY_URL}/v1/admin/workspaces/ws-notes/rudy/model-diagnosis"
```

Provider 已就緒但該 Workspace 尚未獲授權時，回應為 `200`、`status: blocked`，`blockers` 包含 `workspace_grant_missing`。可在 `model` 核對 Provider 狀態、版本及 Workspace 使用權，有授權管理權的身分會取得 `workspace_provider_grants` 設定入口。授權後用同一查詢核對 `eligible`，再撤回 grant 核對 `workspace_grant_revoked`。用唯讀身分寫 grant 應回 `403`，直接查詢無權存取的 Workspace 應回 `404`。

查詢既有工作時，保留 Workspace 及已知的 `project_id`，改以 `task_id` 查詢。要定位特定派送時可加上該任務的 `attempt_id`。

以具名帳號登入工作台後，可把結果儲存到 Rudy 私人歷程，預覽摘要再把連結交給同事。 [診斷交接範例](../rudy-history/README.md)

完成環境準備後，從儲存庫根目錄執行 `./integration/rudy.sh RUDY-01` 可重跑合成情境。 [診斷契約](../../contracts/rudy-model-diagnosis-v1.md) · [驗收入口](../../integration/README.md#rudy-01-模型排錯)
