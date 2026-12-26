# RC1 任務表

狀態：⬜ 未開始、🔧 進行中、✅ 完成。完成代表列出的測試已通過，執行紀錄見[驗收](acceptance.md)。

共同規則：程式與測試一起交付。`contracts/openapi-v1.json`、產生的契約檔與 `db/migrations/V1__baseline.sql` 一次只由一個任務修改。測試環境放在執行主機的 `~/workspace/` 下，結案時清理。

| ID | 主責與可寫範圍 | 前置 | 產物與完成條件 | 狀態 |
| --- | --- | --- | --- | --- |
| R01 | 文件：`docs/`、`contracts/*.md`、`GLOSSARY.md` | | 規格、ADR、詞彙，過時文件更新、刪除或移到 `docs/history/` | ✅ |
| R02 | 契約：`contracts/openapi-v1.json`、產生檔 | R01 | C01–C04、C06、C07 的契約，加上掛載、撤銷、使用情形、成員與帳號操作。測試檢查每個操作都有實作 | ✅ |
| R03 | 資料庫：`db/migrations/V1__baseline.sql` | R02 | 掛載、任務資源紀錄、撤銷、角色限制的最終結構。移除無人使用的表與欄位 | ✅ |
| R04 | 後端：`internal/mount`、`internal/catalog` | R03 | 掛載驗證、版本寫入、候選版本比對、使用情形、撤銷與稽核 | ✅ |
| R05 | 後端：`internal/controlplane`、`cmd/corgi-gateway` | R04 | 管理端操作、授權、覆核資訊、錯誤說明 | ✅ |
| R06 | 後端：`internal/scheduler`、`internal/scheduler/outbound` | R04 | Attempt 交易內寫紀錄、請求帧帶內容、排除已撤銷的成員 | ✅ |
| R07 | 後端：`internal/dataplane/a2a`、`internal/connector/a2a` | R04 | Direct 送出內容並寫紀錄，`resources/v1` 與目錄顯示掛載，內容不外流 | ✅ |
| R08 | 後端：`internal/scheduler/dispatch` | R06、R07 | 委派與補件使用承接者的掛載 | ✅ |
| R09 | 橋接：`cmd/corgi-bridge`、`skills/corgi-agent`、`examples/upstream-*` | R06 | 核對摘要、交付內容、回報載入，更新代理 Skill | ✅ |
| R10 | 身分：`internal/identity`、`cmd/corgi-gateway` | R03 | 首位管理者命令、帳號與角色操作、登入限制與稽核 | ✅ |
| R11 | 平台：`cmd/corgi-gateway`、`deploy/` | | 健康檢查與部署設定 | ✅ |
| R17 | 平台：`internal/platform/config`、`cmd/`、`deploy/`、`scripts/` | | E01–E08 的設定層、範本與部署腳本 | ✅ |
| R12 | 事件：`internal/events`、`internal/governance` | R02 | camelCase 信封與 `publication.changed` | ✅ |
| R13 | SDK：`sdks/`、`examples/consumer-*`、串接指南 | R07 | `agentId` 改名、讀取掛載與任務資源、忽略未知欄位的測試 | ✅ |
| R14 | 管理台：`ui/admin` | R05、R10 | 掛載編輯、載入狀態、使用情形、撤銷、成員管理，附瀏覽器驗證 | ✅ |
| R15 | 驗證：`integration/`、CI | R05–R14 | 整合測試、效能比對、契約相容檢查 | ✅ |
| R16 | 定版：`contracts/baseline/`、`AGENTS.md`、版本號 | R15 | 凍結 V1 與契約，改寫開發規則，Java、Node.js 與 Gateway 同版，Go SDK 獨立發版 | ✅ |
