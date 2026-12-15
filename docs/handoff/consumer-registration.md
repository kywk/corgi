# 消費端註冊、配給與心跳交接

**CR0 已放行，下一批 CR1。** [計畫](../requirements/consumer-registration/plan.md) · [任務](../requirements/consumer-registration/tasks.md) · [驗收](../requirements/consumer-registration/acceptance.md)

設計基準 1adc20c，功能分支 feature/consumer-registration。CR00 由 c01ecfa、e38b1a7、2b6ab38 定版，CR01 為 23fbc7d，CR02 為 8a67d67。由最新包含這些提交的整合版本接手。先檢查 git status -sb、git log -1 --oneline 和 git ls-files --others --exclude-standard。保留現有工作樹變更。

## CR0 放行紀錄

- 通過 [Manifest](../requirements/consumer-registration/manifest.md) 5 組、[HTTP 與權限矩陣](../requirements/consumer-registration/interfaces.md) 7 組，19 個操作。目標 OpenAPI 獨立於現行 v1。整合執行 `env -u GOROOT go test ./contracts` 和 `uv run --no-project --with openapi-spec-validator --with pyyaml python -B contracts/test_registration_bundle.py` 通過，後者 3 組涵蓋共用資料、最大清單與 CLI 樣本。
- [共用向量與指令](../../integration/testdata/consumer-registration/README.md) 通過 Go 2、Java 5、Node.js 5、Python 3 組。[心跳時間線](../requirements/consumer-registration/heartbeat.md) 驗證 30 秒在線與 90 秒狀態期限，background 連線期限預設 39 秒。
- [審核中心原型與指令](../design/agent-platform/registration.md) Chromium 7 組通過，含角色、鍵盤、手機等效視窗及三種下載。原型內碼已改成符合 Schema 的合成匯出 ID。
- 未解失敗無。略過本批未修改的正式 SDK 執行流程、Gateway、CLI、部署與資料庫。待環境驗證為真實資料庫、三語連線、正式工作台、真機與原生縮放。AC01–AC18 皆未放行。
- CR1 先 CR10 依[實體對照](../requirements/consumer-registration/data-model.md)調整初始 SQL、測空庫與範本，再 CR11 完成 Client 與 Key 交集、OAuth、Namespace、輪替及跨範圍拒絕。維持任務與譜系隔離，開放申請的空 Project 不可因無執行目標拒絕註冊。

## 優先釐清現況與目標的差異

| 核對位置 | 接手時應保留的決策 |
| --- | --- |
| [身分契約](../../contracts/agent-consumers.md)、[現有授權結構](../../db/migrations/V10__agent_gateway.sql) | Access Client 跨 Key 保有註冊及配給。每把 Key 的操作取權限交集，任務、成本與流量仍依譜系及主體隔離。 |
| [現有握手](../../internal/gateway/consumer_availability.go)、[配給決策](../adr/0011-consumer-agent-assignment.md) | 現行握手驗證 Project。新握手按需求回覆，空專案可申請，少一個配給不影響其他三個。比對只產生建議，管理者審核、測試並啟用後才能使用。 |
| [版本決策](../adr/0012-resource-and-binding-versions.md)、[治理](../requirements/consumer-registration/governance.md) | 固定資源與配給版本。新版待審時，只有明示仍使用有效舊版的程序可繼續。禁止靜默降版，撤銷優先於快照。 |
| [執行入口](../../internal/gateway/invocation.go)、[A2A](../../contracts/a2a.md) | 原生送件明帶配給 ID 和版本。標準協定無對應欄位時只接受管理者指定的唯一有效對應。所有入口逐次驗權。 |
| [心跳](../requirements/consumer-registration/heartbeat.md)、[SDK](../requirements/consumer-registration/sdk.md) | Q46 更新 Q36 的正常間隔為 10 秒。在線證據最長 30 秒，可用性快取最長 90 秒。分開判定啟用、在線、可送件與可立即執行。失聯不等於 Agent 離線。 |
