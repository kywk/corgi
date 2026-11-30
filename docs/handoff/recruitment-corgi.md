# 給 recruitment 接手 Agent

在宿主 repo 盤點既有 Corgi 送件與結果讀取入口。由平台管理者配置 Project、Workspace 與所需公司 Agent，再以 Workspace 的授權查詢可用 agent_id，送出業務輸入與冪等鍵。保留原使用者授權、結果回呼與領域工具契約。需要調整 Harness 或 Skill 時只使用該分配獲准的欄位。模型、計價與節點由 Corgi 維護。以獲配與未獲配身分各驗一次，並驗證更換模型後宿主請求保持相同。依公司 Agent 規格的正式版本切換。

分別檢查 assistant/dispatch/corgi.mjs 與 Spring 的 recruitment/gateway 套件。Flashlight 與 Elite 使用各自的 Workspace、Project key 與獲配 Agent；可信使用者身分由 BFF／派工端導出。保留敏感資料遮罩、依 attempt 冪等的結果回呼及原擁有者讀取。調整 scripts/deploy/register-corgi-assistant.py 的職責，將平台配置交由 Corgi 管理者，宿主部署只需要服務網址、專案授權、Agent 與領域端設定。以 corgi-assistant-smoke.mjs 及受影響的 gw4-applicant-smoke.py 驗收。
