# 開發任務與檔案所有權

下表按[批次](plan.md)索引程式位置、相依與驗收責任。Go 檔名未註明目錄時以 internal/gateway 為準。共享入口由整合者統籌。

| 任務 | 批次 | 領域與位置 | 相依 | 交付與驗收責任 |
| --- | --- | --- | --- | --- |
| EG01 | B0 | 架構／docs、根規格與導覽 | 無 | 契約清冊、決策追溯、圖、計畫及兩條下游路徑。AT-01、02 |
| EG02 | B1 | 技術整合／go.mod、go.sum、根目錄 gateway.go、cmd/gateway、internal/gateway 組裝 | EG01 | 官方 SDK 最小雙向原型、Go 工具鏈與能力表、嵌入啟停、分批檢查入口。AT-03 |
| EG03 | B1 | 資料工程／db/migrations、db/embed.go、internal/testdb | EG01 | 身分、授權、版本及別名約束與空庫測試。後續各批仍由本角色分配下一版與整合 SQL。AT-04 |
| EG04 | B1 | 身分／internal/identity、現有 auth.go、金鑰生命週期 | EG02、03 | issuer 與 consumer 綁定、服務與委派、輪替撤權及拒絕案例。AT-05 |
| EG05 | B1 | 目錄／internal/registry、remote_sync.go、publication_store.go、workbench_publications.go | EG02、03、04 | 註冊、探測、預檢、覆核、同步差異及核准版本。同步上游指南。AT-06、07 |
| EG06 | B2 | 執行／invocation.go、dispatch_remote.go、tasks.go、workflows.go | EG05 | 交易、對話、任務、嘗試、取消及工作流共用生命週期。AT-08、09、13 |
| EG07 | B2 | 事件／internal/event、既有投遞共用元件 | EG06 事件欄位 | 事件排序、訂閱、重試、死信與中斷復原。AT-10 |
| EG08 | B2 | 成果／internal/artifact、受管結果交付與儲存設定 | EG06 交付介面 | 本機與 S3、驗證、到期、清除及拒絕測試。AT-11、12 |
| EG09 | B3 | Web 整合／internal/protocol/a2a 的 HTTP 綁定、examples/stem-demo | EG06～08 | 一般後端送件、查詢、SSE、授權與補件，手冊附純 HTTP 範例。AT-14、27 |
| EG10 | B3 | A2A／同模組共用處理器與 JSON-RPC、internal/connector/a2a | EG06～08 | 發布名片、遠端委派、推播、取消與對帳。與 EG09 共用處理器。AT-14、15 |
| EG11 | B3 | 工具／internal/protocol/mcp、internal/connector/mcp、runtime/mcp* | EG06～08 | 消費端工具入口、上游工具綁定、Tasks 協商及撤權。AT-16、17 |
| EG12 | B3 | 整合／http.go、protocol_routes.go、protocol_service.go、消費端工作流宿主、既有範例與驗測 | EG09～11 | 統一掛載、移除舊路徑及設定，更新正式契約、所有引用與打包。AT-18、27 |
| EG13 | B4 | 連線／internal/connector/session、connector.go、cmd/connector | EG12 | 受控操作與連線世代，隔離網段名片、派工、工具、取消及推播。AT-19 |
| EG14 | B4 | 治理／internal/governance、計量、cmd/gateway/metrics.go、integration/monitoring | EG12 | 價格快照、預留、待對帳、稽核與選用 OTLP。AT-20、21 |
| EG15 | B5 | 工作台／ui/admin、ui/packages/design-system、ui/scripts | EG13、14 | 登錄與覆核、發布網址、身分設定、工作追查、手機版及瀏覽器驗證。AT-22、23 |
| EG16 | B5 | 宿主／examples/customer-assistant、合成宿主與產品情境測試 | EG13、14 | 客服與 Whippet 類互動、重連、雙重身分拒絕、報告與核准。AT-28 |
| EG17 | B6 | 跨語言 QA／integration/agent-gateway、三語範例 | EG15、16 | 以獨立服務驗證雙向替換、相同程式及輸入，記錄差異。AT-24、25、29 |
| EG18 | B6 | 整合／全域清冊、README、docs/guides、CI 與包裝 | EG17 | 逐項核銷、空庫與全量重跑、指南重現及結果分類。AT-26 |

## 協作約束

- 每批由同一整合者維護共用組裝、公開型別、路由、OpenAPI、共用 fixture、測試入口與驗收總表。領域人員交付該功能的契約差異、樣本與測試，整合者同批落檔。禁止兩人平行分配 Flyway 版號。
- 可平行的組合為 EG02／03、EG07／08、EG09／10／11、EG13／14、EG15／16。工作開始前列出具體檔案，對共用檔先指定唯一寫入人。共用介面尚未定案時只允許獨立測例與合成資料。
- 各組交接包含輸入契約、輸出樣本、不可變條件、失敗模式、實際執行指令及證據。任何共享型別或可觀察行為改變，回到契約擁有者同步受影響的下游。
