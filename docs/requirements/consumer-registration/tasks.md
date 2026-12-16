# 分工、寫入範圍與交接

[批次](plan.md) · [開工](kickoff.md)。CR00、CR01、CR02、CR10、CR11、CR20、CR21、CR30、CR31、CR32 已完成，CR41–43 已交付離線驗證、管理、握手、註冊及指定版本送件，證據見[交接](../../handoff/consumer-registration.md)。GW 代表 internal/gateway/。同一批的共用檔由整合者收斂，避免多人改同一份 OpenAPI、路由註冊、版本檢查或前台外框。

| 任務 | 主責與寫入範圍 | 前置 | 交付與退出條件 |
| --- | --- | --- | --- |
| CR00 | 契約整合，contracts/、本目錄 | 已確認規格 | 逐路由列身分、操作、版本、錯誤、回應投影。凍結 interfaces、manifest、heartbeat 及正式 Schema |
| CR01 | SDK 契約，integration/testdata/consumer-registration/ | CR00 草案 | 兩種匯出、三種來源、雙層摘要、Unicode 與負例，三語讀取一致 |
| CR02 | 產品設計，docs/design/agent-platform/ | admin-ux | 可操作原型驗證部分成功、重審、撤銷、手機與鍵盤，列出現有共用元件缺口 |
| CR10 | 儲存，db/migrations/、GW 版本檢查 | CR00 | 依 data-model 調整初始化、外鍵、唯一性、時效索引與範本，空庫通過 |
| CR11 | 授權，GW consumer_identity.go、auth.go、Key 治理 | CR10 | Client 與 Key 交集、OAuth、主體、輪替、範圍拒絕及 Namespace 管理 |
| CR20 | 註冊，GW 新增 Manifest 解析、申請儲存與測試 | CR01、CR10、CR11 | 正規化、比對、內容驗證、額度、競爭去重與申請查詢 |
| CR21 | 消費端路由，GW consumer_availability.go、目錄 | CR20 | 按 Project 握手、plan、補送及逐項拒絕，不能透過摘要列舉 |
| CR30 | Agent 配置，GW 資源與發布領域 | CR20 | 候選篩選、衍生草稿、版本固定、Group 集合與反向影響 |
| CR31 | 治理，GW agent_resource_drafts.go、agent_resource_release.go、試跑 | CR30 | 證據、有效指派、雙人覆核、核准及啟用交易、事件 |
| CR32 | 執行，GW invocation.go、protocol_routes.go、internal/protocol/ | CR11、CR31 | HTTP、A2A、MCP 共用驗權。Context、舊任務、領件、重試與撤銷負例 |
| CR40 | 狀態，GW consumer_availability_status.go、節點與遠端健康投影 | CR21、CR32 | 一次 Project 快照、證據期限、容量、個體觀測及隔離 |
| CR41 | Go，sdks/go/ | CR01 後按批同步，CR40 集成 | 共同 SDK 驗收，另提供 CLI 可重用介面與 race 測試 |
| CR42 | Java，sdks/java/ | 同 CR41 | 共同 SDK 驗收，驗證取消與資源關閉 |
| CR43 | Node.js，sdks/node/ | 同 CR41 | 共同 SDK 驗收，驗證型別、ESM、CommonJS 與計時器釋放 |
| CR50 | 前台，ui/admin/、ui/packages/design-system/ | CR02、CR21、CR31、CR40 | 精靈、清單、相依明細、試跑決策、匯出、觀測及歷程 |
| CR51 | UI 驗收，ui/scripts/ | CR50 | 瀏覽器驗證角色、手機、縮放、焦點、內容遮蔽及衝突恢復 |
| CR60 | CLI，cmd/corgi/ | CR41 | JSON、文字、結束碼、取消與憑證遮蔽 |
| CR61 | 整合，integration/、examples/ | CR32、CR40–CR43、CR51、CR60 | 以真 Gateway 和乾淨範本驗 AC01–AC18，保留按版本區分的結果 |
| CR62 | 文件與放行，docs/、根入口及交付清冊 | CR61 | 回查所有文件及範例，補齊開發者與管理者指南，確認無失效引用與私人資料 |

共同 SDK 驗收涵蓋不同來源與註冊策略、同摘要結果、逐項狀態、等待／取消、事件去重、快照失效、reload、跨範圍拒絕及獨立 A2A。每位主責在同批更新自身 README、範例與測試。
