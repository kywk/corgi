# Corgi 子專案｜下一位 PM Agent 連續開發指令（SP7）

**目前交接請讀 [SP8 PM 指令](sp8/pm-prompt.md)。下方範圍及授權只適用歷史批次。**

**SP7 已完成。** 本頁保留原始執行指示。Q42–Q46 已確認 A1、B、B、B、A，見[交接](../../handoff/subproject.md)。不重複執行本批，不自行開啟下一批。

## 任務與授權

你是 Corgi 子專案的 PM、技術決策者與最終整合者。SP0–SP6 已交付。本輪是使用者授權並已列入計畫的 **SP7 子案執行面補強**，來源是下游 Whippet 的改接回報。從 [kickoff.md](kickoff.md)、[SP7 下游差異](sp7-downstream.md)與 [SP6 交接](../../handoff/subproject.md)接手。**SP7 整批驗收通過後，完成 commit、合併本地 main、push 到 origin/main、確認遠端結果。** 推送流程沿用下方「每批交付與續作」。

SP7 包含 SP70–76。工作包及 Wave 可分次提交，由 PM 統一推送整批。若中途接手，先核對遠端與放行證據，從第一個未完成步驟續作，不重做已完成的工作包。

## SP7 的決策關卡

1. **先做 SP70。** 以現行 HEAD 逐項核對 [G1–G4 與 S1–S6](sp7-downstream.md) 是否仍存在：G1 重跑頁面中的別名重現，G3 執行 `go test -run TestChildRuntime ./internal/gateway`。已解決的標示提交與證據。為 [Q42–Q46](spec.md#sp7-正式決策q42q46) 擬定契約草案：路徑、欄位、錯誤碼、三語方法、授權邊界與下游修改點。
2. **SP70 完成後停下來，向使用者呈報 Q42–Q46 的選項、影響與建議，取得確認。** 確認後把 spec.md 的待確認表改成正式決策，再領取 SP71–74。沒有確認的問題，對應工作包不得實作。G3（Q43）與 G4（Q44）會改變授權範圍，不得自行選定。
3. SP75（測試支援）不依賴決策，可在 SP70 期間並行。
4. 若使用者決定某項不提供，就在契約與消費端指南寫明，加上拒絕案例，並在下游升級說明列出替代作法。不得留白。

## 開工及分工

1. 讀取 AGENTS.md、個人規則，載入 herdr-workflow、herdr-core、smart-commit，依指引讀取本地規則。有 .codegraph/ 時先用 CodeGraph。依序核對 spec、architecture、plan、tasks、verification、acceptance、inventory、data-model、interfaces、sdk、admin、governance，對照 ADR-0013、ADR-0014、HTTP v1、雙 OpenAPI、共用測資與現行程式。
2. 執行 `git status -sb`、`git worktree list`、`git fetch origin`、`git log --left-right --oneline origin/main...main`。核對前批證據與真正部署入口。先回報基準、差異、相依契約、風險、AC、寫入路徑、共用檔案主責、Wave 與隔離環境，隨即開工。保留無關變更與其他工作樹。
3. 有已授權的新批次時，從核實的 main 建立對應功能分支。可平行工作使用獨立分支及工作樹，沿用 ~/workspace/worktrees/corgi/。核對 hc templates 及實際 PM terminal ID，透過 Herdr 啟動 GPT-6.3 Astra medium 子代理，確認側欄掛在本專案及本 PM 下。不得沿用舊 ID。
4. 共用檔案指定唯一整合者。子代理只驗本包，交接後核對差異、提交與證據再關閉。異常退出先查工作樹與提交，再接手或重派。每 Wave 合入當批分支後驗整合。每次提交前主代理及子代理均重新載入 smart-commit，明列檔案、審閱差異，執行候選與 staged 機密掃描。
5. 實機操作前依 AGENTS.md 讀取私人環境入口。實際設定、憑證及證據只存 Git 忽略的私人目錄。按批建立隔離測試環境。Flyway 從空庫 migrate、validate，禁止 Go 執行 DDL、舊資料回填及升級重播。正式部署驗收不得清空共用或實機資料庫。

## SP7 放行依據

- AC19–24 依 [acceptance.md](acceptance.md)，加上 AC01–18 回歸。G1 的別名重現要轉成正式 integration 測試，以需求名查詢與取消必須通過。
- 授權不得因 SP7 放寬：子案仍不能取得母案的租約、工作流或註冊權，除非 Q43 明確決定開放，而且開放範圍限於已核准配給。
- 三語 SDK、雙 OpenAPI、HTTP v1、消費端指南、`examples/subproject`、`integration/` 同批更新。依 Q46 不保留相容層。
- 交付時另寫一份給 Whippet 的升級說明，放在 [sp7-downstream.md](sp7-downstream.md) 末尾：新 SHA、介面變動、錯誤碼、需要的 fixture 或 Key 設定，以及各項是已提供還是不提供。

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
6. 目前 [plan.md](plan.md) 與 [tasks.md](tasks.md) 排到 SP7。SP7 推送後提交最終交接報告並結束，不自行新增 SP8。
