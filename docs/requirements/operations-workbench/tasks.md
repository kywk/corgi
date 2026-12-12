# 分工任務與依賴

[開工](kickoff.md) · [計畫](plan.md) · [驗收](acceptance.md)。以下每列為一張可派工單。狀態初始為 T00、T01 可開工，其餘待依賴。實際放行以[驗收表](acceptance.md)為準。T01 可先製作資料，與 T00 合併驗收。所有項目尚未以本計畫結案。`src/` 代表 `ui/admin/src/`，`GW` 代表 `internal/gateway/`，新檔名稱為建議。

| ID／批次 | 主責及寫入範圍 | 依賴 | 交付與退出 |
| --- | --- | --- | --- |
| T00 B0 | 整合者，本文、interfaces、契約清單 | 無 | 對照 UX-00，列出 route、動作、範圍、handler、儲存、測試、缺口與負責人。標記現有增量及版本 |
| T01 B0 | QA，`ui/scripts`、測試 fixture、acceptance | 無 | 建立兩團隊三專案、六角色、雙來源及異常測資。合 T00 跑 AC00 |
| T02 B1 | 外框，`src/workbench-{shell,access,console,auth}`、`routes.ts`、`admin-login.tsx`、DESIGN、共用樣式 | T00、T01 | 六組導覽、合法返回、搜尋收藏、有效範圍、離頁防護及登出清除，AC01a |
| T03 B1 | 設計系統，`ui/packages/design-system`、`src/components.tsx` | T00、T01 | 共用步驟、差異、狀態、排序與鍵盤替代，驗證尺寸及焦點 |
| T04 B1 | 治理前端，`src/governance-settings.tsx` | T02、T03 | 第一個共用表單範例，含上限、取消、衝突、讀回，AC01b |
| T05 B2 | 營運資料，GW 統計及 inbox 查詢、資料測試 | T00、T01 | I1 授權、穩定分頁、來源失效與去重，無跨作用域計數洩漏 |
| T06 B2 | 總覽前端，`src/enterprise/overview*` 及專屬 client | T02、T03、T05 | 服務、待辦、趨勢、偏好與異常導覽，AC02 |
| T07 B3 | 供應整合，GW Provider、清冊及模型異動 | T00、T01 | I2 兩種 MCP 方向、同步語意、依賴預檢、並發及部分結果契約 |
| T08 B3 | 供應前端，`src/providers*`、`rudy-gateway.tsx` | T02、T03、T07 | 四步接入、續查、實測、批次停用及結果，AC03a、AC03b |
| T09 B4 | 專案領域，GW scopes、setup 及儲存測試 | T00、T07 清冊凍結 | I3 進度、修訂、衝突與可見性，建立後可續作 |
| T10 B4 | 專案前端，`src/projects.tsx`、`project-setup*`、範本 | T02、T03、T08、T09 | 五範本、缺項交接、額度、測試與發布分離，AC04 |
| T11 B5 | Rudy 對話，`src/rudy-{context,chat,actions,model-diagnosis}*`，不含設定及共用 client | T02、T06 | 標註證據、跨頁及範圍隔離、離線指引，AC05a |
| T12 B5 | 交易與授權，GW Rudy action、預算及領域寫入服務 | T07、T09、I4 凍結 | 三種新增預覽及查回、原有 Workspace 入口、版本與原子冪等、稽核及拒絕測試 |
| T13 B5 | Rudy 操作，`src/rudy-action-preview*`、`rudy-chat-settings.tsx`、`rudy-chat-api.ts` | T10、T11、T12 | 預算、排序、建立及受限導覽。與 T11 交接掛載點，AC05b |
| T14 B6 | 配置編輯，`src/project-agents.tsx`、`workbench-publication-editor.tsx`、`agent-builder*` | T03、T10 | Agent 單一模型、Group、資源版本、拖放及替代操作，AC06 |
| T15 B7a | 流程追查，`src/enterprise` 下的工作流頁面與試點測試 | T02、T03 | 固定兩步追查、指定核准人及原宿主互通，AC07 |
| T16 B7b | 流程領域，GW 定義與排程、宿主範例及整合 | T14、T15 | 先交 I5 細部契約與測試，再交定義、版本、執行、對帳與取消，AC07b 後端 |
| T17 B7b | 流程設計，`src/workflow-designer*` | T16 | 單線圖形及清單編輯、試跑與發布回查，AC07b |
| T18 每批 | QA 與整合者，acceptance、`integration/` 驗收入口、操作指南 | 該批各列 | 每批獨立記錄 T18-Bn，依下表執行。需前置批次放行，對應案例、量測、拒絕測試及證據齊備 |

## 共用檔案所有權

- 整合者從 T00 起負責 `contracts/openapi-v1.json`、`contracts/http-v1.md`、共用路由註冊、`src/workbench-api.ts`、遷移編號表與需求索引。領域負責人先交精確 request／response、驗權、錯誤及測試，整合者合入共用檔後交回版本。實際遷移檔由取得號碼的領域負責人撰寫。
- T02 持有外框與前端路由，其他頁面交付單一入口與守衛需求。T03 持有共用元件。T11 合入 T13 的側欄掛載點。所有權交接後先更新本表，不多人覆寫同檔。
- T01 持有共用隔離資料，後續 QA 由 T18 接手。領域測試與範例由各票主責維護，跨領域入口由 T18 合併。契約變更同步更新對應範例及 integration，不能只改文件或 UI。
- 每票狀態依序為待依賴、可開工、進行中、待驗、完成。受阻記錄原因、受影響能力、可獨立推進項與解除條件。每批沿用同號需求 UX-0n，驗收案例見[驗收表](acceptance.md)。

## 每批驗收票

| 票號 | 本批必交任務 | 依賴的驗收票 | 驗收案例 |
| --- | --- | --- | --- |
| T18-B0 | T00、T01 | 無 | AC00 |
| T18-B1 | T02、T03、T04 | T18-B0 | AC01a、AC01b |
| T18-B2 | T05、T06 | T18-B1 | AC02 |
| T18-B3 | T07、T08 | T18-B1 | AC03a、AC03b |
| T18-B4 | T09、T10 | T18-B3 | AC04 |
| T18-B5 | T11、T12、T13 | T18-B2、T18-B4 | AC05a、AC05b |
| T18-B6 | T14 | T18-B4 | AC06 |
| T18-B7a | T15 | T18-B1 | AC07 |
| T18-B7b | T16、T17 | T18-B6、T18-B7a | AC07b |
