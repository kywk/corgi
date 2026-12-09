# 消費端治理｜PM 交接

給接手派工的 PM agent。本文件只記錄目前狀態與下一步；需求、介面與驗收的內容以 `docs/requirements/consumer-governance/` 為準，不在此重複。

## 一句話現況

01–17 全部完成並合併回 `develop`；GA1～GA19 驗收結果見[驗收紀錄](../requirements/consumer-governance/acceptance.md#ticket-17-整合驗收)。剩下的是部署前置與實機驗證（見「部署前待辦」）。

## 為什麼做

最近的開發集中在上游模型、Manager 與 Worker；下游消費端仍是最小的「Project 加 Key」模型。盤點後的主要缺口：

- 同 Project 的不同應用可以互相讀到任務（只以 Project 加使用者 ID 過濾）。
- Key 沒有負責人、團隊、環境；沒有審核、離職交接、定期複核或閒置處理。
- 輪替後舊 Key 不會自動失效；遷移 `009` 前的 Key 沒有期限。
- 成本只到 Project；預算警示不主動推送；沒有 Key 層級流量限制或 429。
- 管理台看不到 Key 的期限與最後使用時間。

## 已定案（不要重新討論）

使用者於 2026-12-08 確認 D1–D10，完整內容見[規格的決策表](../requirements/consumer-governance/spec.md#決策)。最容易誤解的兩項：

- **D10：** 可見範圍是「Project ∧ 使用者 ∧ 譜系」。譜系是**附加**條件，不取代使用者條件。
- **D9：** 治理自動化（交接、複核、閒置）一律先暫停；只有外洩直接撤銷。

流程決策（見[驗收紀錄](../requirements/consumer-governance/acceptance.md#決策紀錄)）：
- 派工單位是垂直切片 ticket，`delegation.md` 的 CG01–CG08 只作為工作範圍參照。
- 遷移號碼由 PM 依合併順序分配，從 045 起算。
- 事件出口（ticket 08）提前，只依賴契約凍結。

## 文件地圖

| 要做的事 | 讀 |
| --- | --- |
| 了解需求與決策 | [規格](../requirements/consumer-governance/spec.md) |
| 選下一張 ticket | [ticket 索引與派工前沿](../requirements/consumer-governance/tickets/README.md) |
| 派工 | [開工說明](../requirements/consumer-governance/kickoff.md)（先讀對照、指令範本） |
| 確認寫入範圍與檔案衝突 | [分工任務](../requirements/consumer-governance/delegation.md) |
| 部署、退回、驗收環境 | [實作計畫](../requirements/consumer-governance/implementation.md) |
| 回填結果、分配遷移號碼 | [驗收紀錄](../requirements/consumer-governance/acceptance.md) |

[介面設計](../requirements/consumer-governance/interfaces.md)由 ticket 01 凍結；其他 ticket 只讀自己需要的章節。

## 部署前待辦

1. 在 `local/<環境>/` 以 `go run ./cmd/consumer-key-report` 產出「同 Project 多支有效 Key」報表，與宿主確認是否開啟過渡旗標（02）。
2. 以 `go run ./cmd/consumer-key-expiry-report` 產出將被補期限的 Key 清單，交給 credential custodian（04）。
3. 依實際 Gateway 實例數設定 `GATEWAY_INSTANCE_COUNT`（16）。
4. 閒置／到期排程預設關閉；先以 `go run ./cmd/consumer-key-idle-report` dry-run 簽認，再設定 `GATEWAY_KEY_LIFECYCLE_SWEEP=true`（13）。
5. 啟用事件訂閱前，所有 Gateway 升到能寫 outbox 的版本；正式收端使用 HTTPS（08）。
6. 退回 G2 前，以 `integration/consumer-governance-suspended-keys.sql` 列出暫停中的 Key，必要時改為撤銷。
7. 實機驗證：PT／PW10 跨版重播、企業會話、正式 webhook／TLS、實際流量下的 429 與監控查詢。

## 進度

| Ticket | 狀態 | 分支／提交 | 備註 |
| --- | --- | --- | --- |
| 01 | done | 27c45c1 | 契約凍結；無遷移、無相容性變更 |
| 02 | done | cfbacc1、8e85659 | 遷移 045；退回 1 次（補過渡旗標正式路由）。唯讀報表 `cmd/consumer-key-report`，部署前由使用者在 local/ 執行並決定過渡旗標 |
| 03 | done | bc2aa09 | 遷移 047；重疊期預設 14、上限 90 天，自動撤銷發 key.revoked 與 key.rotation_completed |
| 04 | done | af53d42 | 遷移 048；唯讀清單 `cmd/consumer-key-expiry-report`，部署前由使用者在 local/ 產出並交付 custodian |
| 10 | done | d0be6d7 | 遷移 050；v2 檢查碼格式；audit 角色指派可個別帶 key.leak.report，superadmin 預設擁有 |
| 14 | done | 81c31b1 | 遷移 049；成本依譜系篩選與分組 |
| 05 | done | a728c7e | 遷移 051；舊 Key 可 PATCH 一次補登環境（使用者核准）；直接核發 prod 回 403，待 09 申請單流程 |
| 06 | done | 4ac295f | 遷移 053；credential_suspended，共用暫停函式供 11–13 |
| 07 | done | 4acc49b、b1d0d4e | 遷移 054；project_suspended、封存撤銷全部 Key |
| 11 | done | 528bf25、a174493 | 遷移 057；POST /v1/admin/actors/{actor_id}/offboard，handover_overdue → handover_abandoned |
| 12 | done | a64a4d9、bee6ac3 | 遷移 058；review.due／review.overdue，稽核匯出 action=key_review |
| 13 | done | fb99060 | 遷移 059（獨立去重表）；排程預設關閉，先跑 `cmd/consumer-key-idle-report` dry-run，再以 `GATEWAY_KEY_LIFECYCLE_SWEEP=true` 啟用 |
| 16 | done | aabc7cb | 遷移 056；429 rate_limited、key_concurrency_exhausted；部署須設定 `GATEWAY_INSTANCE_COUNT`；指標 {project}／{project,reason}（使用者核准） |
| 09 | done | 8dcd7ff、53c9511 | 遷移 055；送件的 Project 管理憑證可自行領取（使用者 2026-12-09 核准） |
| 15 | done | 92c3d91 | 遷移 052；key.cost_warning、budget.warning、budget.exhausted |
| 08 | done | bb4887d | 遷移 046；op.emit、key.revoked、訂閱與投遞頁、收端範例 |
| 17 | done | 106ad89 | GA1～GA19、PT／PW10 舊版基線、G1／G2 退回演練、操作指南 `docs/guides/consumer-key-governance.md` |

## 風險與注意事項

| 風險 | 處理 |
| --- | --- |
| 02 上線後，同 Project 多支 Key 的宿主會看不到彼此的新任務。 | 派 02 前先產出「同 Project 有多支有效消費端 Key」的報表，與宿主確認是否需要過渡旗標。報表與宿主資料放在 `local/`，不入 git。 |
| 04 會讓原本永久有效的舊 Key 在 90 天後失效。 | 部署前把受影響 Key 清單交給 credential custodian。 |
| 02→03→05→06 會改相同的檔案。 | 已用 Blocked by 串成鏈，不要拆開並行。 |
| 退回 G2 時，舊版不認得暫停狀態，暫停中的 Key 會恢復可用。 | 退回前列出暫停中的 Key，必要時改為撤銷。 |
| 輪替歷史無法可靠回推譜系。 | 02 確認稽核只有新 Key ID，既有 Key 各自視為獨立譜系。 |
| EA5 成本帳本、ManagedMCPTool 在高負載（多個全套並行）下偶發逾時／stale_lease；低負載與 develop 基準連跑皆通過。 | 視為既有時序敏感測試；17 整合驗收以單一全套、低並行執行。 |
| GA13 雙實例案例曾偶發「outbox 多一筆事件」。 | 17 查明為 12 的 `review.overdue` 合法事件（測試 Key 超過複核寬限），非重複發送；已縮小測試計數範圍。 |
| PW09 演練測試在全套執行時偶發失敗。 | 既有時序競態；17 以較長的測試掃描間隔隔離快照，`-p 1` 全套通過。 |
| 介面文件中的程式入口與現行行為只做過抽查。 | 01 凍結契約時逐項核對，差異記入驗收紀錄。 |

## 交付紀律

- 每張 ticket 都要包含管理台、examples 與 integration 的對應變更（AGENTS.md 的範例維護規則）。
- 回報時分開列出通過、略過與尚待環境驗證的項目。
- 不得把 token、`Authorization` 標頭、webhook secret 或實際環境資料寫進 git、回報或驗收紀錄。
