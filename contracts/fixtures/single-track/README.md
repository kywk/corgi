# 單軌 fixture

單軌（Workspace ⊃ Project）的合成資料，供契約測試與後續 Gateway、前台、整合測試共用。識別碼皆為合成值，不含憑證。[HTTP v1](../../http-v1.md#範圍) · [OpenAPI](../../openapi-v1.json)

| 檔案 | 內容 |
| --- | --- |
| [`scope.json`](scope.json) | 兩個 Workspace（`ws-notes`、`ws-records`）、三個 Project、各 Project 一把 Key、發布目標、任務，以及管理與消費端步驟。步驟含跨 Workspace、同 Workspace 不同 Project 的 404 與角色 403。 |
| [`dispatch.json`](dispatch.json) | Provider 授權與撤權前後的可用模型、發布清冊（直呼 Agent 與兩種 Group）、直呼、備援、結果未知與撤權後略過成員的調度情境。 |

`scope.json` 的 `steps[].expect.body` 可為內嵌物件，或指向同檔集合的路徑（如 `tasks/0`）。重播時以 `principals` 的別名選擇身分，Key 身分以隔離環境核發的 bearer 與 `X-Gateway-User-ID` 送出。

```sh
go test ./contracts -run '^TestSingleTrack' -count=1 -v
```
