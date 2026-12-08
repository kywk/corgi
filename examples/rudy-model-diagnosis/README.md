# 查詢模型阻擋原因

在有已確認 Workspace／Project 對應的 Corgi 環境使用。範例採中性識別碼，請填入環境的 Workspace、Project 與模型配對。`CORGI_ADMIN_TOKEN` 對應全域平台管理者。瀏覽器使用目前的管理 session 及所授的 Workspace 權限。

```sh
curl --silent --show-error --fail-with-body --get \
  --header "Authorization: Bearer ${CORGI_ADMIN_TOKEN}" \
  --data-urlencode 'project_id=pr-notes' \
  --data-urlencode 'provider_id=atlas' \
  --data-urlencode 'model_id=summary-v1' \
  "${CORGI_GATEWAY_URL}/v1/admin/workbench/workspaces/ws-notes/rudy/model-diagnosis"
```

Provider 已就緒但該 Workspace 尚未獲授權時，回應為 `200`、`status: blocked`，`blockers` 包含 `workspace_grant_missing`。可在 `model` 核對 Provider 狀態、版本及 Workspace 使用權，有授權管理權的身分會取得 `workspace_provider_grants` 設定入口。

查詢既有工作時，保留 Workspace 及已知的 `project_id`，改以 `task_id` 查詢。要定位特定派送時可加上該任務的 `attempt_id`。

以具名帳號登入工作台後，可把結果儲存到 Rudy 私人歷程，預覽摘要再把連結交給同事。 [診斷交接範例](../rudy-history/README.md)

[診斷契約](../../contracts/rudy-model-diagnosis-v1.md) · [驗收入口](../../integration/README.md#rudy-01-模型排錯)
