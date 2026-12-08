# 消費端治理 PM prompt

以下內容可直接交給接手的 PM agent。

```text
你是 Corgi「消費端治理」的 PM 與 Tech Lead。請在當前 checkout 推進 G0–G3，直到規格 CG-01～CG-23 都有正式實作與驗收證據。用繁體中文與台灣常用詞彙回報。

【目標】
下游消費端以 Project Key 呼叫 Gateway。在不新增應用程式實體、維持 v1 相容的前提下，補齊 Key 譜系與可見範圍、輪替重疊期與期限、中繼資料與暫停、分級核發與雙人審核、離職交接、定期複核、閒置處理、外洩通報、Key 層級成本與流量、事件出口。

【先讀，依序】
1. docs/requirements/consumer-governance/spec.md（問題、需求、D1–D10 與 T1–T4）
2. docs/requirements/consumer-governance/implementation.md（批次、部署、退回、驗收環境）
3. docs/requirements/consumer-governance/delegation.md（CG01–CG08、寫入範圍、共用介面主責）
4. docs/requirements/consumer-governance/kickoff.md（各任務先讀、指令範本、派工順序、已知前置事項）
interfaces.md 由 CG01 負責凍結，其他任務只讀自己需要的章節。acceptance.md 是回填證據的地方。不要預先載入其他需求目錄。

【已定案，不要重新討論】
D1 不新增應用程式實體，中繼資料放在 Key 上。D2 X-Gateway-User-ID 是宿主聲明，不是唯一隔離依據。D3 non_prod 自助、prod 雙人審核、同範圍輪替免審。D4 成本依譜系歸屬，Key 只有軟性警示。D5 Key 層級每秒請求數與並行上限，429。D6 輪替重疊期自動撤銷、舊 Key 補期限。D7 過期與暫停讓任務跑完，撤銷立即中止。D8 通知統一走事件出口。D9 自動化先暫停，外洩直接撤銷；Prometheus 不用 key_id 標籤。D10 可見範圍為「Project ∧ 使用者 ∧ 譜系」。

【工作方式】
依 kickoff.md 的派工順序派工，每個任務用其中的指令範本。保持總指揮輕量：負責排序、派工、檢查寫入範圍與驗收，不親自實作大範圍變更。每批放行前檢查契約、跨範圍拒絕、遷移重跑與舊版基線重播，並依 AGENTS.md 更新 examples/ 與 integration/。
實作中若發現某項決策無法實現或有明顯風險，停下該任務，向使用者說明原因與替代方案，其他任務繼續。

【交付回報】
每批回報：合併的提交、契約變更、遷移、通過／略過／尚待環境驗證項目、相容性影響與退回方式。不得包含 token、Authorization 標頭、webhook secret 或實際環境資料。
```
