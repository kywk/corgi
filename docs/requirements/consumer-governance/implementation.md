# 消費端治理分批實作計畫

依[規格](spec.md)與[介面設計](interfaces.md)分四批交付；實際派工以 [ticket](tickets/README.md) 為單位，批次對應如下：G0＝01；G1＝02–04；G2＝05–13；G3＝14–16；整合驗收＝17。分工與寫入範圍見[分工任務](delegation.md)，派工見[開工說明](kickoff.md)，結果記於[驗收紀錄](acceptance.md)。範圍一律為 Workspace ⊃ Project，schema 只由 Flyway 管理（見 `AGENTS.md`）。

## 批次

| 批次 | 任務 | 前置 | 可交付成果 | 放行條件 |
| --- | --- | --- | --- | --- |
| G0 契約凍結 | CG01 | 無 | 更新 `contracts/http-v1.md` 的身分、作用域、Key、成本章節；新增 `contracts/consumer-events-v1.md`；OpenAPI 與 fixture（Key 欄位、申請單各狀態、暫停、429、事件信封與簽章範例、token 格式）。 | 契約與 OpenAPI 測試通過；各任務負責人確認寫入範圍。 |
| G1 資安與既有缺陷 | CG02、CG07（Key 頁基本欄位）、CG08 | G0 | 譜系與可見範圍；輪替重疊期與自動撤銷；Key 期限；過期／撤銷語意的契約測試；管理台顯示與設定期限、最後使用、譜系。 | GA1–GA5 通過。 |
| G2 治理基礎 | CG03、CG04、CG05、CG07、CG08 | G1；CG05 另需 CG03、CG04 | 中繼資料、Key 暫停、Project 狀態、申請單與雙人審核、外洩通報、token 格式；事件出口（outbox、訂閱、簽章、投遞）；離職交接、定期複核、閒置排程；治理設定；管理台申請單、複核、交接與訂閱頁。 | GA6–GA13 通過；webhook 收端演練通過。 |
| G3 財務與流量 | CG06、CG07、CG08 | G2（事件出口） | 成本依譜系篩選與彙總；Key 軟性成本警示；Project 預算事件；Key 每秒請求數與並行上限、429；指標。 | GA14–GA18 通過；負載測試下 429 與排隊行為符合預期。 |

說明：G2 的交接、複核與閒置都要發通知，因此事件出口提前到 G2，第三批只留成本與流量。

```
G0 ──▶ G1 ──▶ G2 ─┬─ CG03 ─┐
                  ├─ CG04 ─┼─▶ CG05 ──▶ G3（CG06）
                  └─ CG07、CG08 持續
```

CG07（管理台）與 CG08（QA／整合）在 G0 後即可以 fixture 先行。

## 部署設定

1. **事件出口與排程。** 先設定事件訂閱，再開啟排程（交接、複核、閒置）：排程預設關閉，第一次執行前以 `go run ./cmd/consumer-key-idle-report` dry-run 輸出將被通知或暫停的 Key 清單，經平台負責人確認後，在要執行排程的 Gateway 設定 `GATEWAY_KEY_LIFECYCLE_SWEEP=true`。清單與環境資料留在 Git 忽略的 `local/`。
2. **到期提醒。** 到期前 30、7、1 天發出 `key.expiring`。
3. **流量限制。** 預設不限，個別 Key 再設定；依實際 Gateway 實例數設定 `GATEWAY_INSTANCE_COUNT`。
4. **Webhook 收端。** 正式收端使用 HTTPS；secret 輪替期間同時以新舊 secret 雙簽章。

## 驗收環境

- 單元與 PostgreSQL 測試：隔離資料庫，由 Flyway 建立範本，設定 `GATEWAY_TEST_DATABASE_URL`，時鐘可注入。
- 整合：`integration/` 的隔離 Compose，兩個 Gateway 實例共用資料庫，加一個本機 webhook 收端。
- 實機：依 `local/AGENTS.md` 選定的環境入口執行；環境資料不寫入本目錄。
