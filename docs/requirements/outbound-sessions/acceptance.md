# 對外常駐連線驗收紀錄

本文件記錄決策與各批驗收結果。案例對應[規格](spec.md)的需求編號；執行環境見[實作計畫](implementation.md#驗收環境)。不得把 token、Authorization 標頭、推論正文或使用者任務輸入寫入紀錄。

## 決策紀錄

D1–D9 已於 2026-12-07 由使用者決議，內容見[規格的決策表](spec.md#決策)。之後若變更任何決策，在此記錄日期、變更內容與受影響的任務。

| 日期 | 決策 | 變更 | 受影響任務 |
| --- | --- | --- | --- |
| 2026-12-07 | 契約補充（非 D1–D9 變更） | 凍結時補定義關閉碼 `4400`／`4011`／`1013`／`1001`、`/claim` 群組錯誤對應、憑證端點、`X-Gateway-Model-Wait` 只接受 `1`；1.0.1 補「管理端節點投影」欄位（`connection_state`、`transport`、`last_seen_at`、`session_epoch`、`worker_pools.busy`）。 | OS03、OS07、OS11 |
| 2026-12-07 | 契約 1.0.2（非 D 變更） | Provider `available_until` 內新推論回 `not_sent`，到期後下架、`/model` 回 `403 policy_denied`；outbound `result` 本文上限 2 MiB。政策檢查先於收據回放（與 inbound 相同），維持不變。 | OS09、OS10 |
| 2026-12-07 | 契約 1.0.3（非 D 變更） | 持有租約時重連退避上限由 30 秒改為 2 秒。依據：OS12 `outage_45s` 實測重連 26.4 秒，超過租約餘量 5–15 秒而回收；修正後重連 1.1 秒、提交 200。 | OS04、OS05／OS08、OS10、OS12 |
| 2026-12-07 | 分支命名（流程） | git 不允許 `feature/outbound-sessions` 與 `feature/outbound-sessions/osXX` 並存，任務分支改為 `feature/outbound-sessions-osXX`。 | 全部 |

## 驗收案例

| 案例 | 規格 | 正例 | 反例 |
| --- | --- | --- | --- |
| SA1 對外連線 | OS-01 | Gateway 主機封鎖對外連線後，`cmd/node`、Worker 模式、Manager 模式、`outbound` 推論供應服務都能完成工作。 | `inbound` 推論供應服務在同樣條件下清冊同步失敗並標示原因，不影響 `outbound` Provider。 |
| SA2 即時調度 | OS-02、OS-10 | 單實例：新任務到領件 p95 ≤ 1 秒；跨實例 ≤ 2 秒；取消送達 p95 ≤ 1 秒；閒置時每分鐘 ≤ 3 個請求。 | 關閉 LISTEN 連線：功能正確，延遲 ≤ 25 秒，`gateway_notify_listener_up` 為 0。 |
| SA3 傳輸備援 | OS-03 | Proxy 拒絕升級連線，客戶端 30 秒內改用長輪詢，延遲仍符合 SA2。 | 阻擋解除後，下一次重試回到 WebSocket；切換期間租約版本不變、沒有重複領件。 |
| SA4 斷線容忍 | OS-04 | 中斷 45 秒後恢復，原 attempt 成功提交，租約版本不變。 | 中斷 70 秒，租約被回收；Worker 回報 `stale_lease`，舊工作沒有提交成功，也沒有重複執行。 |
| SA5 單一 session | OS-05 | 同一身分先後啟動兩個程序，新程序正常領件。 | 舊程序收到 `session_superseded` 後停止；其他節點的 token 開 session 回 `404`。 |
| SA6 常駐服務 | OS-06、OS-12 | Worker 模式連續處理三件任務，節點一直在線；子程序只拿到白名單內的環境變數。 | 處理中強制結束宿主：attempt 依證據提交 `failed`，下一件正常領取。其他使用者無法連上 attach socket。 |
| SA7 取消與重啟 | OS-06、OS-04 | 取消後在 `stop_grace_seconds` 內結束程序群組，以 `reclaimed: true` 回覆。 | 常駐服務在任務處理中重啟：舊子程序被終止，舊工作不重跑，先對帳再領件。 |
| SA8 Manager 模式 | OS-07 | 宣告 `claude` 3 個、`codex` 2 個：同時 6 件不限模型的任務，5 件執行、1 件排隊；任一件完成後排隊的被領走。只接受 codex 模型的任務只派到 `codex`。 | 群組容量加總超過節點容量回 `400`；以已占用的 `worker_slot` 領件被拒；外部 `worker` 設定容量 2 被拒。 |
| SA9 推論供應 | OS-08 | `outbound` 服務開 session 後清冊可用，完成一次推論；收據與用量正確。有、無 `websockets` 套件各跑一次。 | revision 衝突回 `409 manager_revision_conflict`；服務停止 60 秒後模型不可用。 |
| SA10 推論名額與故障 | OS-08 | `max_workers` 為 N 時，N 個推論同時完成；第 N+1 個得到 `not_sent` 並走備援路由。 | 服務接受呼叫後被終止：收據為 `unknown`，不重送上游；結果重送不同內容回 `409 idempotency_conflict`；提供後 5 秒未接受，呼叫回到佇列。 |
| SA11 推論期限 | OS-09 | `GATEWAY_MODEL_CALL_TIMEOUT=300`，4 分鐘的推論經過 60 秒逾時的 Proxy 成功，上游只被呼叫一次。 | 未帶 `X-Gateway-Model-Wait` 的舊客戶端維持原行為，實際期限 60 秒；超過截止時間的推論記為 `unknown`。 |
| SA12 相容與退回 | OS-11 | 新舊客戶端混合部署，既有 A2–A5 與 Provider 回歸通過。 | 退回舊 Gateway 後，新客戶端偵測到 `404`，自動改用舊協定繼續工作。 |
| SA13 安全與觀測 | OS-12、OS-13 | 指標與管理台的連線狀態、傳輸與群組使用率正確；憑證只在核發時顯示一次。 | 資料庫、日誌、回應中找不到 token 與推論正文；撤銷推論供應服務憑證後，連線以 `4001` 或 `401` 結束；`credential_type: "mtls"` 回 `400`。 |

## 批次紀錄

| 批次 | 提交 | 環境 | 通過案例 | 待驗項目 | 狀態 |
| --- | --- | --- | --- | --- | --- |
| S0 契約凍結 | `14c1c5d`、`4676df0`（合併 `14c6117`） | macOS arm64／Go 1.23.12 | `go test -race -count=1 ./contracts/...` 通過；fixture 7 組均可解析；OpenAPI 新端點以 `x-corgi-planned-paths` 列管 | OpenAPI schema 未經獨立驗證工具；`coder/websocket` v1.8.13（ISC）未經法務審查 | 完成 |
| S1 Session 基礎 | OS02 `cb3b223`、OS03、OS04 `00ca6f4`、OS12 修正（合併 `2aad595`） | macOS arm64／Go 1.23.12／PostgreSQL 17（隔離容器）；`multi-instance.sh`、`netfault.sh`（Go proxy）、`refclient.sh` | SA2：單實例 WS p95 0.0066 秒、跨實例 WS 0.012 秒、跨實例長輪詢 0.0075 秒、關閉 LISTEN 8.84 秒（max）。SA3：`reject_upgrade` 改長輪詢後回到 WS，租約不變、領件 1 次。SA4：中斷 45 秒重連 1.1 秒提交 200；中斷 70 秒 `409 stale_lease`、無重複執行。SA5：`cmd/node` 舊程序 0.20 秒內收到 `session_superseded` 結束；他人 token 回 `404`。`/heartbeat` 回歸、滾動重啟（2.3／10.3 秒恢復）通過。`go test -race -count=1 ./...` 於 `f397014` 通過。 | external 路由（worker-mcp）的 SA5 以 OS05 套件測試涵蓋，未用參考腳本；Proxy 實機（nginx）待試行 | 完成 |
| S2 Worker 模式常駐 | OS05、OS06 `217a67f`、`fa68ee2`（合併 `e32859b`）；SA6／SA7 反例於 OS08 實測 | 同 S1；本機 Claude Code 2.1.337（`--model sonnet`）為宿主 | SA6：真實宿主連續三件 succeeded，lease_version 皆 1，節點 WebSocket epoch 1 全程在線（16 次取樣無 disconnected）；宿主被 SIGKILL → 該件 failed、下一件正常；attach 目錄 0700、socket 0600。SA7：取消後頑固程序群組於 `stop_grace=2s` 內結束（約 3.2 秒 cancelled）；serve 被 kill -9 後重啟，舊程序群組終止、舊 attempt 只啟動一次、新任務成功。A4 Worker MCP 回歸通過。 | launchd／systemd 範本未在實機載入；領域工具與套件資源在常駐模式只有單元測試 | 完成 |
| S3 Manager 模式 | OS07 `3a2eb73`（合併 `f397014`）、OS08（合併 `5158622`） | 同上 | SA8：宣告 claude 3、codex 2，6 件不限模型 → 5 執行 1 排隊，完成一件後排隊的被領走；codex-only 任務只派 codex 群組；容量加總超限 `400`、已占用 `worker_slot` 被拒、外部 worker 容量 2 被拒（Gateway PostgreSQL 測試）。真實 Claude Code 宿主 2+1 名額跨群組三件成功（群組與編號取自管理台任務明細）。Worker 模式與既有外部 Worker 回歸通過。 | SA8 的 5+1 情境以測試用假宿主驗排程，真實宿主只跑 2+1 | 完成 |
| S4 推論供應連出與推論期限 | OS09 `2158201`、`021df6b`；OS10 `55c61f8`（合併 `535dc05`） | 同上；`provider.sh`、loopback 假上游；Python 3 系統（無 websockets）與 venv（有 websockets） | SA9：長輪詢與 WebSocket 各完成推論，收據與用量正確，revision 衝突 `409`，停止 60 秒後下架。SA10：N 個同時完成、第 N+1 個 `not_sent`；接受後終止 → `unknown`、上游 1 次；5 秒未接受回佇列。SA11：以 90 秒期限、70 秒推論經 60 秒逾時 proxy 成功，上游 1 次；舊客戶端 60 秒上限；逾期記 `unknown`。SA1（推論部分）：Gateway 未對 Provider 發出連線。`python3 -m unittest` 兩種環境通過。 | SA11 的 300 秒完整期限未實跑；SA1 未做作業系統層封鎖（需 root pf）；wss／自簽 CA 未測 | 完成（含待驗） |
| S5 管理台、整合與試行 | OS11（合併 `5158622`）、OS01 文件（`64c15cd`）、OS12 退回與 SA13（`4a223f1`）、OS02 負載修正（`3dcde14`）、SA12 修正 `dac0867` | 本機隔離環境（同 S1）；最終整合驗證於 `3dcde14` 依序執行 | 完整重跑全數退出碼 0：`go test -race -count=1 ./...`；Python 有／無 websockets；multi-instance（SA2，p95 0.005 秒、LISTEN 關閉 8.8 秒）；netfault 五情境（SA3、SA4、滾動重啟）；refclient（SA5、`/heartbeat` 回歸）；rollback 12 項（SA12：執行中節點 31 秒退回、切回 0.4 秒恢復）；provider（SA1 推論部分、SA9–SA11）；負載 2,000 WS＋2,000 長輪詢 30 分鐘（p95 0.47／0.10 秒、送件 3,597 件無錯誤、RSS 373 MB、DB 連線 41）。SA13：`mtls` 回 400，HTTP 回應、91 表 554 欄、日誌中 token 命中 0，在途推論正文加密、終結即清除（OS09 PostgreSQL 測試）。管理台對真實 Gateway 36／36（1280、390px、鍵盤、憑證只顯示一次）。SA6–SA8 見 S2、S3。 | 測試環境 試行與 72 小時穩定運行（使用者決定稍後進行）；SA1 作業系統層封鎖對外連線；SA11 300 秒完整期限；wss／自簽 CA；nginx 實機；launchd／systemd 實機載入 | 待環境驗證 |
