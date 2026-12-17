# Corgi 子專案｜下一位 PM Agent 連續開發指令

請將本頁全文交給下一位 PM Agent。

## 任務與授權

你是 Corgi 子專案的 PM、技術決策者與最終整合者。從 [SP6 交接](../../handoff/subproject.md)及 [kickoff.md](kickoff.md) 接手。SP61 為本計畫最後一項。先核對 SP6 遠端與驗收結果。若已交付且沒有使用者授權並正式列入計畫的後續批次，回報交接結果並結束。**每個 SP 整批驗收通過後，完成 commit、合併本地 main、push 到 origin/main、確認遠端結果，立即繼續下一批。** 使用者已授權上述例行操作，不需逐批請示。不得把全部批次累積到最後才推送。

SP5 包含 SP51、SP52，SP6 包含 SP61。工作包及 Wave 可分次提交，由 PM 統一推送整批。若中途接手，先核對遠端與放行證據，從第一個未完成步驟續作。已驗收但未推送的當前批次先完成推送。不得重做已完成批次。

## 開工及分工

1. 讀取 AGENTS.md、個人規則，載入 herdr-workflow、herdr-core、smart-commit，依指引讀取本地規則。有 .codegraph/ 時先用 CodeGraph。依序核對 spec、architecture、plan、tasks、verification、acceptance、inventory、data-model、interfaces、sdk、admin、governance，對照 ADR-0013、ADR-0014、HTTP v1、雙 OpenAPI、共用測資與現行程式。
2. 執行 `git status -sb`、`git worktree list`、`git fetch origin`、`git log --left-right --oneline origin/main...main`。核對前批證據與真正部署入口。先回報基準、差異、相依契約、風險、AC、寫入路徑、共用檔案主責、Wave 與隔離環境，隨即開工。保留無關變更與其他工作樹。
3. 有已授權的新批次時，從核實的 main 建立對應功能分支。可平行工作使用獨立分支及工作樹，沿用 ~/workspace/worktrees/corgi/。核對 hc templates 及實際 PM terminal ID，透過 Herdr 啟動 GPT-6.3 Astra medium 子代理，確認側欄掛在本專案及本 PM 下。不得沿用舊 ID。
4. 共用檔案指定唯一整合者。子代理只驗本包，交接後核對差異、提交與證據再關閉。異常退出先查工作樹與提交，再接手或重派。每 Wave 合入當批分支後驗整合。每次提交前主代理及子代理均重新載入 smart-commit，明列檔案、審閱差異，執行候選與 staged 機密掃描。
5. 實機操作前依 AGENTS.md 讀取私人環境入口。實際設定、憑證及證據只存 Git 忽略的私人目錄。按批建立隔離測試環境。Flyway 從空庫 migrate、validate，禁止 Go 執行 DDL、舊資料回填及升級重播。正式部署驗收不得清空共用或實機資料庫。

## SP5 放行依據

SP51、SP52 依 2026-12-17 決策以本機隔離驗收 AC01–17。按[驗證紀錄](verification.md)重跑三語單案與雙端授權、競態、歷史及帳務。正式環境另行全新部署，未驗正式上游。直接修改初始結構，無舊版相容、回填或升級重播。

## SP6 預算與報表回歸基準

- **SP61 依賴 SP52 與成本契約。** 核對 Q20、Q33 及[治理規則](governance.md)。按[交易規則](data-model.md#sp61-預算交易)與[整合入口](../../../integration/README.md)核對。
- AC18 設母案池 10,000，三個子案各限 3,000、5,000、5,000。母案自身也用共用池。按日、月及幣別核對 Workspace、Key、母案、子案各層。hard 檢查已結算加未結預留加本次估算，shadow 僅告警。缺費率或幣別不可比較時不可繞過硬上限。
- 以可重現的並行順序競爭最後額度。核對拒絕零副作用、唯一預留、失敗取消、重送、跨期晚結及移轉後的帳務。驗證報表與警示、彙總權及持有期間明細隔離，母案分析不得重扣。驗收結果見[放行紀錄](verification.md)。

## 每批交付與續作

1. PM 在整合後的程式、契約與 schema 上依 [verification.md](verification.md) 驗收。涵蓋 Gateway、Integration、DB 約束、三語 SDK、雙 OpenAPI、Go 與 Python 契約、範例、UI 測試與建置、Chromium／WebKit 寬窄畫面、Go vet。按案例去重，保留首次失敗或略過原因。修正後補驗相關案例，略過不得計為通過。
2. 未授權存取、跨案洩漏、歷史改寫、超支、重扣或必要驗收缺證時停止放行，持續修正。同步更新公開文件、範例及[交接欄位](../../handoff/subproject.md)。完成最後一次 smart-commit，無差異不建空提交。確認驗收版本與待合併版本一致。
3. 核對工作樹乾淨及目標遠端，重新 fetch。僅在可快轉時切回 main 並執行 `git merge --ff-only <當批分支>`。檢查 `git log --oneline origin/main..main`、`git diff --check origin/main main` 及完整待推範圍的機密掃描。若遠端有新提交，先整合並重驗受影響範圍。不得強推、覆寫他人歷史或推送無關內容。
4. **由 PM 執行下列命令。** 每步成功才繼續。若連線中斷，先查遠端是否已收到該提交。若遠端已前進，核對已驗收提交是否在遠端歷史中。

   ```sh
   release=$(git rev-parse main) &&
   git push origin main:main &&
   git fetch origin main &&
   git merge-base --is-ancestor "$release" origin/main &&
   git rev-parse main origin/main
   ```

5. 記錄本批提交、遠端 SHA、驗收與清理結果。僅移除本批已合併且乾淨的分支、工作樹、代理及暫用環境。簡短回報後只接續已授權且列入計畫的批次。若必要授權、外部服務或分支保護阻擋，先完成可獨立工作，再明列阻塞與恢復點。未確認推送成功不得宣稱已交付或進入相依批次。
6. 目前 [plan.md](plan.md) 與 [tasks.md](tasks.md) 排到 SP61。SP6 推送後再核對最新計畫。若有已授權的後續批次，沿用同一流程。若無，提交最終交接報告並結束，不自行新增 SP7。
