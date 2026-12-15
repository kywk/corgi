# CR02 註冊審核中心

從 [A 專案工作台](project.html) 以示範身分登入，在「專案管理」選「註冊審核中心」。本頁依 [操作設計](../../requirements/consumer-registration/admin-ux.md) 演示管理流程。資料只存在本頁記憶體，重新載入可重置。本原型沒有送件、驗權或撤銷實際服務的能力。

## 操作路徑

- 預設專案沿用工作台的客服知識助手，使用 ERP 合成申請 184。勾選三項需求後選批次核准。reader 可獨立啟用，reviewer 還缺 tax 試跑與核准，writer 因 explain 被拒而需修改。回到已啟用查看四項狀態與共用 check 的撤銷影響。
- 右上切到案件分流，開啟接入精靈。預設使用既有配給。改為允許提交需求，勾選 requestAgent、registerSkill 與 erp，建立一次性示範憑證並下載空白範本。模擬首次提交，指派 Namespace，依序試跑及核准 read、check，再選 reader 的 Finance A，試跑組合並確認決策。
- 以 superadmin 為 reviewer 建立專案衍生配置。先完成 tax 審查，再執行組合試跑。作者無法自審。切換 workspace admin 初審，再由 workspace manager 覆核。兩人各自開啟相同申請。稽核與商務角色唯讀，AI 管理者無入口。這組示範指派依現有工作台角色設定，正式權限以 Gateway 為準。
- 在試跑結果模擬失敗或證據過期。在審查意見輸入文字並模擬設定衝突。已拒的 explain 可重新開案或提出受管版本，後者須 ERP 明確接受。審查中的設定變更會清除舊證據。示範試跑 0.9 秒、證據 1 小時，僅供驗證互動。
- 已啟用後選 ERP 匯出。Consumer 僅含固定版本與契約，Development 另含授權正文。切 CRM 或模擬收回權限後禁止下載。Project 使用固定合成識別碼與 slug。預設專案與空專案的 slug 分別為 customer-support 與 case-routing。

## 瀏覽器驗證

在儲存庫根目錄執行。需 Python Playwright、Chromium 與 jsonschema。分支尚未整合 CR00 時，以 MANIFEST_SCHEMA 指向該工作樹的 contracts/consumer-manifest.schema.json。已安裝瀏覽器時以 PLAYWRIGHT_BROWSERS_PATH 指向該目錄。

```sh
uv run --no-project --with playwright --with jsonschema python -B docs/design/agent-platform/registration_test.py
```

以下七組 Chromium 測試均通過，三種實際下載檔均經 CR00 Schema 驗證。

| Chromium 案例 | 觀察及預期 |
| --- | --- |
| partial | 篩選、鍵盤取消還原與確認、批次一項成功兩項保留、兩種下載通過 Draft 2020-12、跨 Client 與撤權阻擋、心跳降級、停用與重啟、退役後撤銷、任務回查 |
| review | 過期與失敗阻擋、衝突保留意見並清除勾選、作者自審阻擋、雙人覆核、獨立核准及啟用、重開拒絕、唯讀遮蔽與入口裁切 |
| first | 驗權及網路失敗恢復、消費端入口、跨專案清除正文、空範本 Schema、首次提交、相依試跑、離頁回復、僅啟用 reader |
| layout | 1440、1024、390 CSS px 及 720 × 450、DPR 2（1440 × 900 的 200% 等效視窗）。長中文名稱、長正文與角括號純文字、切換原文保留段落、觸控高度、確認核准與頁寬 |

## CR5 共用元件缺口

對照 [design-system 匯出](../../../ui/packages/design-system/src/index.ts)。保留 ConsoleShell、PageHeader、Button、Field、Notice、EmptyState、StatusBadge 等既有元件。

| 可沿用 | CR50 需補的行為 |
| --- | --- |
| DataTable、Breadcrumbs | 相依清單及共用資源反查、範圍切換清除、手機詳情返回定位與批次逐項結果 |
| ChangeSummary、Status | 版本化純文字對照、不可見字元與段落位置、Group 成員缺口、四維狀態及兩種期限 |
| TaskMonitor、TaskProgress | 試跑證據與政策版本、失效重驗、遮蔽、輪詢保留焦點、撤銷後逐件中止結果 |
| Field、Stepper、Button | 逐項匯出授權、一次性憑證、雙人覆核與意見保留、撤銷名稱確認及不可逆提示 |

CR02 僅驗互動。CR50／51 仍須驗證真實服務端裁切、競態、實際任務中止、多版本並存、跨頁持久化、真機觸控與瀏覽器原生縮放。此處的合成計數與角色切換不能作為 AC01、02、04、13、16 的正式放行證據。
