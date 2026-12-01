# 分工任務與交接

工作依[批次表](implementation.md)進場。前後端與 runtime 使用同一份契約及 fixture 並行開發。實際派工與整合結果記於[驗收紀錄](acceptance.md)。

| 負責角色 | 寫入範圍與任務 | 交接條件 |
| --- | --- | --- |
| 契約／整合 | contracts、OpenAPI、版本化 fixture；依[介面設計](interfaces.md)定義舊／新 assignment、錯誤與容量界線 | 提供平台與 Project 同名、委派關閉、撤銷、套件缺漏四類範例，API、UI、MCP 共用。 |
| Gateway／儲存 | internal/gateway 及 migrations；版本不可變、範圍查詢、發布、解析器、送件及工作流、資產取用與回收 | 交易測試含併發發布／撤銷與送件、舊資料升級、非法跨 Project 參照。 |
| Runtime／外部整合 | runtime、cmd/worker-mcp、共用 Worker Skill 及範例；能力協商、內容驗證、載入回報、取消後停止存取 | 交付內建與外部 Worker 的同快照證據、未支援格式及舊節點回歸。 |
| 管理台 | ui/admin；平台與 Project 資源庫、分配表單、使用位置、任務詳情與版本差異 | 以四種身分操作，驗證授權、鍵盤、手機及草稿衝突重載；畫面採用服務端預覽結果。 |
| QA／部署 | integration、ui/scripts、部署指南及驗收紀錄 | 建立乾淨環境後重跑 A1–A6；核對 18081 原服務心跳，附回退演練及仍未驗證的宿主清單。 |

每項交接記錄批次、提交、輸入 fixture、預期結果與重跑方式。若契約變更，先由整合者更新 fixture 與相容性判斷，再協調受影響的角色。
