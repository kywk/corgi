# 專案開關與配給狀態

`cases.json` 使用合成資料，不含憑證。各交換可獨立驗證。

- `helloA`、`helloB` 以 Slug 和正式 ID 探索尚未配給的專案。`helloC` 未授權，`helloD` 位於另一個 Workspace，兩者均回覆相同的逐項錯誤。
- `A1`、`B1` 示範同一 Access Client 在不同專案核准同名需求後的快照。各專案使用自己的配給 ID 與版本。`query` 精查 A 的固定版本，示範 Project 暫停時配給仍啟用，但禁止送件。
- 管理台以 `projects` 和 `group` 建立發布清單。六筆 PUT 涵蓋 Agent、Project 和 Group 的獨立開關。管理端的發布別名不屬於消費端快照。

在儲存庫根目錄執行契約與整合測試。第二行的工作台案例需要 [整合測試資料庫](../../README.md)。

```sh
env -u GOROOT go test -count=1 ./contracts -run '^TestProjectAvailabilityWire$'
env -u GOROOT go test -count=1 ./integration -run '^(TestAvailabilityFixture|TestAvailabilitySnapshotFixture|TestWorkbenchAvailability)$'
```

`TestWorkbenchAvailability` 透過 Gateway 送出需求、審核、試跑、啟用及設定標準協定預設配給，再驗證開關、跨範圍拒絕與實際領件。管理台瀏覽器測試依 [UI 說明](../../../ui/README.md) 建置後執行 `ui/scripts/availability.py`。
