# 單軌 fixture

> 歷史參考，不是現行契約。見[說明](../../README.md)。

單軌（Workspace ⊃ Project）的合成資料，供契約測試與後續 Gateway、前台、整合測試共用。識別碼皆為合成值，不含憑證。[HTTP v1](../../http-v1.md#範圍) · [OpenAPI](../../../../contracts/openapi-v1.json)

| 檔案 | 內容 |
| --- | --- |
| [`scope.json`](scope.json) | 兩個 Workspace（`ws-notes`、`ws-records`）、三個 Project、跨兩個專案的 Workspace API Key、同名 summary 與單一專案授權、分頁目錄、管理與 A2A 步驟。步驟含跨 Workspace、同 Workspace 不同 Project 的 404 與角色 403。 |
| [`dispatch.json`](dispatch.json) | Provider 授權與撤權前後的可用模型、發布清冊（直呼 Agent 與兩種 Group）、直呼、備援、結果未知與撤權後略過成員的調度情境。 |

`scope.json` 的 `steps[].expect.body` 可為內嵌物件，或指向同檔集合的路徑（如 `directory/pr-notes`）。重播時以 `principals` 的別名選擇身分，Key 身分以隔離環境核發的 Bearer 憑證送出。`a2a` 使用名片的 HTTP+JSON 基底，重送應取得同一任務。調度資料中的 `request` 為 Gateway 內部調度輸入。

```sh
go test ./contracts -run '^TestSingleTrack' -count=1 -v
```
