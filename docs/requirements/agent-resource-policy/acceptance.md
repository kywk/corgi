# 驗收矩陣與交付紀錄

產品驗收以平台摘要 Harness H、遮罩 Skill S、Project A／B／C、同名 Project 自有 Skill 及不同能力的節點為情境。下方紀錄 2026-12-01 的分批與整合驗證。 [操作與重播](../../guides/agent-resource-policy.md)

| 案例 | 操作 | 通過條件 |
| --- | --- | --- |
| A1 範圍 | 基準不開放，A 強制、B 可選；建立 C 與新 Project | A 自動取得指定版本，B 未選時不生效，C 與新 Project 無法搜尋、引用或下載；Project 清單不洩漏其他例外 |
| A2 繼承 | B 改為預設啟用，Project 停用，再重設為繼承 | 所有適用分配先停用再恢復；不得以 Workspace 手寫引用重新啟用已停用資源 |
| A3 衝突 | A 新增同名本地 Skill，嘗試降版、清空強制清單、用手寫內容要求禁止的工具 | 本地資源仍可獨立發布；強制版保留，顯式衝突有欄位提示，Gateway 拒絕工具呼叫 |
| A4 快照 | 比較預覽、API／MCP／A2A 送件、評估、工作流程與子任務；一般升版後重試 | 同配置得到同有效內容；子任務無法放寬硬限制，新任務使用新版，舊任務與冪等重送維持舊版 |
| A5 宿主 | 對舊 Worker、僅自行宣告隔離的外部宿主、及核准的受管節點派工 | 能力不足不領件，原因可見；支援載入的外部 MCP 可執行僅要求載入的任務，載入回執無法冒充必要步驟證據 |
| A6 交付 | 必要步驟缺漏、輸出被換掉、重複回報、跨 attempt 重用證據 | 只有有效證據對應的最終輸出可以交付；相同重送不重複產生結果 |
| A7 緊急處置 | 同時封鎖、claim、工具呼叫與 finish；模擬外部節點斷線 | 封鎖生效後拒絕新授權與交付；分別顯示取消要求及宿主確認；強制項缺失不能令任務失去保護 |
| A8 治理 | 雙人同時編輯、作者自批、舊預檢發布、未授權查閱歷史 | 舊版衝突可重載；拒絕越權、自批與過期覆核；可追到操作者、版本與原因 |
| A9 管理台 | 1280／1440 桌面從 H 查看哪些 Project 必用，從 A 看有效規則與鎖定原因 | 無需逐一開啟 Workspace；權限不足時沒有可繞過的寫入操作；從任務可追溯生效版 |
| A10 遷移 | 從有多版引用的舊資料升級，影子比對後切換，再模擬執行端回退 | 差異可列出，未授權範圍未擴大；保留歷史任務，回退後受管任務仍受保護或停止派工 |

## 各批交付紀錄

| 批次 | 合併版本 | 驗證結果 |
| --- | --- | --- |
| P0 | `db8f73d` | `go test ./contracts/...` 通過，涵蓋 HTTP 與 Runtime v2 正反例、既有 manifest v1 和共享政策 fixture。 |
| P1 | `7b8279f` | PostgreSQL 政策測試通過，涵蓋具名雙人覆核、草稿與預檢版號、發布重送、範圍隔離、緊急封鎖與舊 schema 升級。 |
| P2 | `f301009` | PostgreSQL 與共用解析測試通過，涵蓋選擇與繼承、舊引用影子差異、就緒門檻、平台與 Project 管理者分權、快照固定版本及子任務硬限制繼承。 |
| P3 | `e19b72e` | PostgreSQL 派工與交付測試通過，舊版及未核准節點領件被拒。Gateway 在載入回執後檢查工具，驗證遮罩結果與重送。封鎖能停止排隊件、要求既有租約取消並撤回已保存結果。 |
| P4 | `5cb5e0b` | 管理台正式 API 已接通，包含適用 Project、預檢與覆核、生效資源、Agent 預覽與任務診斷。Chrome 桌面結果見下段。 |
| P5 | `b94745b` | `go test ./... -count=1` 連 PostgreSQL 通過，`bash integration/run.sh all` 的 A2、A4、PT 通過，`npm --prefix ui run build` 及管理台的最終建置通過。 |

設計文件先提交為 `be35224`。各批由 Herdr Core 登錄為獨立 Codex worktree 工作單元，使用 `gpt-6.2-sol`、`max`。契約與入口盤點正常結束。其餘單元遇到帳號額度限制，由總整合者接續提交程式、處理交接並合併驗證。

## P5 端對端紀錄

- 隔離實例以 `ui/scripts/agent_resource_policy_acceptance.py` 在真實 Gateway、OIDC、PostgreSQL 上執行，Chrome 1280／1440 桌面各通過一輪。Harness 政策 v1 對 Project A 強制使用資源 v1，Project B 可選資源 v2。Skill 政策 v1 在 Project A 完成整案啟用、停用及繼承。分別確認作者無法覆核自己的草稿、Project 無法停用強制項，以及 Project 管理者看不到其他 Project 的資源。
- 外部 `worker-mcp` 在隔離實例以節點 `runner-acaee723cc` 接收 Runtime v2。舊版 `3fcdc87` 用同一節點報到取得 v1，領件回覆 `empty`。新版接到政策 v1、資源 v1，取得 `loaded` 回執並完成任務 `task-toF1KR1upo7XRqv0jWeZv7bYoHi3adsRIaufmZKcNhY`、attempt `attempt-ST4iOqEyrYxWFcdlJ0eKFEzIlHqZc3-0bdh77NpcSh8`。只交付 Gateway 遮罩後的結果，Project 緊急封鎖後同一結果讀取回覆 409。回退驗證範圍為舊 Worker 連到相容 Gateway，已遷移的 Project 繼續由相容 Gateway 保護。
- 本機 18081 執行 `b94745b` 的 Gateway、管理台與受管節點。沿用原 PostgreSQL，遷移由 023 升到 027，`/healthz` 和政策讀取均回覆 200。確認 Project 生效資源、既有任務快照可見，Manager、兩個受管 Worker 與 `local-ai-codex`、`local-ai-codex-resources` 均在升級後回報心跳。此環境沿用 bootstrap 管理登入與 `local-ai` 的 `legacy` 模式。政策寫入與四條路徑驗收在具名 OIDC 的隔離實例完成。
