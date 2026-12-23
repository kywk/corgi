# 角色 × 動作 × 範圍合成案例

> 歷史參考，不是現行契約。見[說明](../../../README.md)。

[`workbench.json`](workbench.json) 收錄六個角色（`superadmin`、`ai manager`、`workspace admin`、`workspace manager`、`business manager`、`audit`）的動作矩陣與合成指派。`cases` 使用初始指派，`revoke.retries` 移除指定指派後重跑原案例的 actor、動作和範圍。`assignment_ids` 為本次允許的來源。識別碼、事件與目錄群組均為合成資料。[HTTP v1](../../../http-v1.md#角色與動作)

## 離線驗證

在儲存庫根目錄執行。測試以合成指派重播允許、拒絕和撤權重試，並核對矩陣涵蓋 OpenAPI 的每個 `x-corgi-action`。`allow` 代表權限判定通過，實際成功狀態碼依各端點契約。

```sh
go test ./contracts -run '^TestRBAC' -count=1 -v
```

Gateway 端重播（實作後）：舊單體（已移除）。企業 IdP 的目錄同步時效須在部署環境驗證。
