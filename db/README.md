# 資料庫 schema

Schema 只由 Flyway 管理，版本檔放在 `db/migrations/`，設定見 `flyway.toml`。

```sh
export FLYWAY_URL=jdbc:postgresql://<主機>:<埠>/<資料庫> FLYWAY_USER=<帳號> FLYWAY_PASSWORD=<密碼>
scripts/flyway.sh migrate
scripts/flyway.sh validate
```

- 有本機 `flyway` CLI 就用它，否則 `scripts/flyway.sh` 以固定版本的 `flyway/flyway` 容器映像執行（容器內的 `127.0.0.1`／`localhost` 自動改為 `host.docker.internal`）。
- `V1__baseline.sql` 以 `-- section: <領域>` 分區；每個領域另有 `-- section: <領域>/links`（外鍵、觸發器、檢視，放在所有表之後）。分區主責見[分工任務](../docs/requirements/single-track/delegation.md)。
- Gateway 啟動時比對 `flyway_schema_history` 最新成功版本與 `db/migrations` 最大版本號，不一致拒絕啟動。
- 清空重建只限本地或測試資料庫：`FLYWAY_CLEAN_DISABLED=false scripts/flyway.sh clean`，再 `migrate`。
- Go 測試用 `internal/testdb`：以遷移內容雜湊命名範本資料庫，每個測試複製一份獨立資料庫；`GATEWAY_TEST_DATABASE_URL` 需具 `CREATEDB`。
- compose 內由一次性 `flyway` 服務套用，Gateway 等它成功後才啟動。

## Agent Gateway 的 Flyway 版本

[嵌入清單](embed.go)涵蓋全部遷移。V10 接續 V1～V9，空庫由 Flyway 依序套用。開發期間直接更新 Flyway 初始結構，可修改或整併已合併的版本檔。以空庫執行 `migrate` 和 `validate` 驗證，不保留舊資料或撰寫升級腳本。下表按資料責任列出核對重點，執行時以 SQL 約束為準。

| 版本 | 資料與約束 |
| --- | --- |
| [V10](migrations/V10__agent_gateway.sql) | 消費端、OAuth 綁定、Key 與主體。區分受管與遠端 Agent，記錄遠端版本與核准、授權、業務契約、發布別名與完整成員快照。 |
| [V11](migrations/V11__agent_tasks.sql) | 對話與任務綁定主體，訊息記錄用於送件及續行去重。遠端嘗試固定調度快照，與受管 Worker 租約分開。 |
| [V12](migrations/V12__task_events.sql) | 任務事件、訂閱與投遞紀錄。事件只保存識別與狀態等中繼資料，不複製成果本文或網址。 |
| [V13](migrations/V13__task_artifacts.sql) | 成果、分段與物件紀錄。上傳前先登記物件，物件生命週期與任務終態交易分開。 |
| [V14](migrations/V14__push.sql) | 訂閱綁定營運端核准的推播目的地。端點或有效期間變更須另行核准。 |
| [V15](migrations/V15__mcp_tools.sql) | 受管分配與 MCP 工具的核准綁定。工具授權保留呼叫時的核准證據。 |
| [V16](migrations/V16__workflow_identity.sql) | 試點及線性流程以消費端與已解析的主體取代譜系欄位。啟動鍵在 Workspace、Project、消費端與主體內唯一。 |
| [V17](migrations/V17__connector.sql) | Connector 路由固定部署與政策。加密呼叫紀錄供短期交換，已領取的請求不重新排隊。 |
| [V18](migrations/V18__remote_cost.sql) | 遠端固定任務費納入預算。每件工作同時最多一筆未釋放費用，續行沿用預留，終態交易成功結算或失敗、取消、拒絕時釋放。 |

消費端授權見[身分契約](../contracts/agent-consumers.md)，任務與成果交付見[A2A 與 MCP](../contracts/a2a.md)，調度與對帳見[費用契約](../contracts/workbench-dispatch-v1.md)。
