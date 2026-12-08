# 消費端治理分批實作計畫

依[規格](spec.md)與[介面設計](interfaces.md)分四批交付；實際派工以 [ticket](tickets/README.md) 為單位，批次對應如下：G0＝01；G1＝02–04；G2＝05–13；G3＝14–16；整合驗收＝17。每批都可單獨部署與退回，且不破壞既有宿主的呼叫方式。分工與寫入範圍見[分工任務](delegation.md)，派工見[開工說明](kickoff.md)，結果記於[驗收紀錄](acceptance.md)。

## 批次

| 批次 | 任務 | 前置 | 可交付成果 | 放行條件 |
| --- | --- | --- | --- | --- |
| G0 契約凍結 | CG01 | 無 | 更新 `contracts/http-v1.md` 的身分、作用域、Key、成本章節；新增 `contracts/consumer-events-v1.md`；OpenAPI 與 fixture（Key 新欄位、申請單各狀態、暫停、429、事件信封與簽章範例、新 token 格式）。建立遷移分配表。 | 契約與 OpenAPI 測試通過；各任務負責人確認寫入範圍。 |
| G1 資安與既有缺陷 | CG02、CG07（Key 頁基本欄位）、CG08 | G0 | 遷移 045、047、048；譜系與可見範圍、過渡旗標；輪替重疊期與自動撤銷；舊 Key 補期限；過期／撤銷語意的契約測試；管理台顯示與設定期限、最後使用、譜系。 | GA1–GA5 通過；PT 與 PW10 舊版基線重播通過。 |
| G2 治理基礎 | CG03、CG04、CG05、CG07、CG08 | G1；CG05 另需 CG03、CG04 | 遷移依分配表；中繼資料、Key 暫停、Project 狀態、申請單與雙人審核、外洩通報、新 token 格式；事件出口（outbox、訂閱、簽章、投遞）；離職交接、定期複核、閒置排程；治理設定；管理台申請單、複核、交接與訂閱頁。 | GA6–GA13 通過；webhook 收端演練通過。 |
| G3 財務與流量 | CG06、CG07、CG08 | G2（事件出口） | 遷移 049；成本依譜系篩選與彙總；Key 軟性成本警示；Project 預算事件；Key 每秒請求數與並行上限、429；指標。 | GA14–GA18 通過；負載測試下 429 與排隊行為符合預期。 |

說明：原定的第三批包含事件出口，但 G2 的交接、複核與閒置都要發通知，因此事件出口提前到 G2，第三批只留成本與流量。

```
G0 ──▶ G1 ──▶ G2 ─┬─ CG03 ─┐
                  ├─ CG04 ─┼─▶ CG05 ──▶ G3（CG06）
                  └─ CG07、CG08 持續
```

CG07（管理台）與 CG08（QA／整合）在 G0 後即可以 fixture 先行。

## 部署順序

1. **每批先擴充、再啟用。** 先部署能讀寫新欄位的 Gateway 到所有實例，確認舊實例已排空，再開啟會寫入新狀態的功能。
2. **G1 補期限。** 在首次啟動含遷移 `048` 的 Gateway 前，把部署環境的唯讀連線從私人設定載入 `REPORT_DATABASE_URL`。補期限天數由報表與 Gateway 資料庫連線字串的同名參數 `gateway.legacy_expiry_backfill_days` 設定，須為正整數，省略時為 90 天。兩條連線請使用相同天數，例如都加入查詢參數 `gateway.legacy_expiry_backfill_days=90`。

   從儲存庫根目錄執行下列指令，以實際環境的私人目錄與預定部署時間取代佔位值。清單只含 `project_id`、`key_id`、`created_at` 與 `planned_expires_at`，涵蓋未撤銷且沒有期限的消費端與 Project 管理者 Key。將各 Project 的清單交給對應的 credential custodian，將清單留在 Git 忽略的 `local/`。

   ```sh
   report_dir='local/example-environment'
   (umask 077 && mkdir -p "$report_dir" &&
     GATEWAY_DATABASE_URL="$REPORT_DATABASE_URL" go run ./cmd/consumer-key-expiry-report \
       -deployment-at '2027-01-01T00:00:00Z' > "$report_dir/key-expiry-backfill.json")
   ```

   省略 `-deployment-at` 時，預估從資料庫當下時間起算。實際期限由遷移 `048` 的交易時間起算。遷移每補一支 Key 便寫一筆原因碼為 `expiry_backfilled` 的稽核。G2 的到期提醒排程會在到期前 30、7、1 天發出 `key.expiring`。
3. **G1 可見範圍**。上線前將 `REPORT_DATABASE_URL` 設為部署環境的唯讀資料庫連線，再從儲存庫根目錄執行下列指令。報表列出有多支有效消費端 Key 的 Project，每筆包含 `project_id`、`active_key_count` 與 `key_ids`。依清單與宿主確認是否需要設定過渡旗標。

   ```sh
   GATEWAY_DATABASE_URL="$REPORT_DATABASE_URL" go run ./cmd/consumer-key-report
   ```

4. **G2：** 先部署事件出口並設定訂閱，再開啟排程（交接、複核、閒置）。排程第一次執行前以 dry-run 輸出將被通知或暫停的 Key 清單，經平台負責人確認後啟用。
5. **G2 強制欄位：** `metadata_required_from` 設在部署後至少 30 天，期間以 `Deprecation` 標頭與管理台提示催補。
6. **G3：** 流量限制預設不限，個別 Key 再設定。

## 退回

| 批次 | 退回方式 | 注意 |
| --- | --- | --- |
| G1 | 退回 Gateway 版本；新欄位保留。 | 舊版忽略譜系，可見範圍回到 Project ∧ 使用者；已補上的期限仍有效（舊版也檢查 `expires_at`）。 |
| G2 | 關閉排程與審核旗標，或退回版本。 | 舊版不認得暫停狀態，暫停中的 Key 會恢復可用。退回前列出暫停中的 Key，必要時改為撤銷。 |
| G3 | 把 Key 流量設定清為 0，或退回版本。 | 成本欄位保留，不影響既有報表。 |

## 驗收環境

- 單元與 PostgreSQL 測試：隔離資料庫，設定 `GATEWAY_TEST_DATABASE_URL`，時鐘可注入。
- 整合：`integration/` 的隔離 Compose，兩個 Gateway 實例共用資料庫，加一個本機 webhook 收端。
- 相容：以 `./integration/run.sh PT` 與 PW10 升級案例重播舊版基線。
- 實機：依 `local/AGENTS.md` 選定的環境入口執行；環境資料不寫入本目錄。
