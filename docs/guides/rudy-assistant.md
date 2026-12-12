# Rudy 工作台操作指南

登入正式管理台，從頂列「Rudy」開啟助理。模型、任務與試跑結果也有頁內入口，可帶入該筆工作。先確認來源頁、Workspace 和 Project，再展開引用核對 Gateway 查到的狀態。從新的 Workspace 求助時，先切換範圍。 [Rudy 規格](../requirements/rudy-assistant/spec.md) · [三旅程重跑入口](../../integration/README.md#rudy-正式三旅程)

桌面版可保留右側對話欄並操作主畫面。窄版點選導頁連結時會先收合，從頂列重開即可繼續。同一授權範圍內，換頁會保留最近 40 筆問答和未送出的文字。切換 Workspace 或 Project 會改用該範圍的對話。重新載入後，具名帳號可從「私人歷程」查閱已儲存的對話。

- 在「對話」輸入問題，按 Enter 送出，Shift + Enter 換行。依問題關鍵字顯示有權限的頁面，也可展開「搜尋工作台頁面」。
- 具備平台建立權限時，可在 Rudy 選「在這裡新增 Workspace」。按「預檢 Workspace」核對範圍與配額後，勾選確認再建立。
- 在選定的工作區使用「建立專案」，輸入名稱並按「預覽變更」。確認套用後，從「前往新專案繼續設定」選擇範本。專案預算和客服模型排序也依權限開放。預覽失效須重新讀取現況，結果不明先查回收據，避免重複送出。詳見[側欄操作契約](../../contracts/rudy-apply-v1.md)。
- 需要查詢模型阻擋時，先選擇 Workspace，再切換到「模型排錯」。平台頁可展開「切換對話範圍」選擇 Workspace 與 Project。

具名且有草稿管理權的操作者，可在已儲存的 Gateway 或 Harness／Skill 草稿選「用 Rudy 詢問草稿」，在「Gateway 引用與客服選路」核對引用的草稿識別與版號。Project 草稿須有確認的 Workspace 與 Project 對應。若草稿版號已更新，先重新整理原頁再開啟 Rudy。 [客服引用契約](../../contracts/rudy-chat-v1.md#草稿頁面引用)

## RUDY-01 查明模型使用權

1. 準備已就緒的 Provider、啟用的模型及允許該模型別名的測試 Project。讓測試 Workspace 尚未取得該 Provider 使用權。以能查閱該 Workspace 的具名唯讀帳號登入，從模型清冊或有模型相關錯誤的任務開啟 Rudy。也可從頂列填入 Provider 與模型 ID。
2. 確認阻擋為 `workspace_grant_missing`。有任務時展開引用，核對原任務、Attempt 與模型版本。唯讀帳號可查已授權的診斷，只有具備該 Workspace 授權管理權限的人會看到「開啟 Workspace 使用權設定」。
3. 在測試環境授權該 Provider，重新查詢應顯示可用，再撤回 grant 應顯示 `workspace_grant_revoked`。另以唯讀帳號核對寫入遭拒，再切換 Workspace 或撤銷帳號原範圍的角色，重開原連結時確認資料無法讀取。正式授權異動由管理者依平台覆核流程執行。 [查詢與拒絕範例](../../examples/rudy-model-diagnosis/README.md)

## RUDY-02 透過固定引導接入首個 Gateway

1. 使用尚未完成首個 Gateway 接入的隔離環境及具名平台管理帳號。在左側「Rudy 接入設定」展開「接入新的 OpenAI 相容 Gateway」，填寫 Provider ID、顯示名稱與 OpenAI 相容 API 基底 URL。儲存草稿及測試憑證，確認密碼欄位清空，再選「探索模型清冊」。
2. 選擇模型 A，核對平台驗證配額、預估用量與硬上限後，按「實測指定模型」。若逾時，記下工作 ID，重新整理並查看同筆工作的失敗及用量待確認狀態。
3. 在查過原工作並確認可能的重複費用後，才另開一次 A 的實測。取得 A 的通過證據後，核對目前連線版本及全平台作用範圍，具名確認啟用。從頂列開啟 Rudy 接續提問。 [首個 Gateway 範例](../../examples/rudy-gateway/README.md)
4. 另用已配置客服備援 B 的環境重播指定模型 A 逾時。從失敗的實測明細請 Rudy 解說，在引用中分別核對 A 的失敗與 B 的實際客服回覆。「客服模型與備援」可調整客服順序及資料政策。 [客服模型範例](../../examples/rudy-chat/README.md)

## RUDY-03 驗證第一版 Skill

1. 準備測試 Project、啟用的 Workspace、已定價的 Gateway 模型與 Project `hard` 成本預算。部署專用 Worker A 與 B，核准兩者的 Project、Workspace 和外連隔離。以具名資源管理者建立純文字 Skill，保留第一版草稿供驗證。 [部署與案例資料](../../examples/rudy-sandbox/README.md)
2. 在 Project 的「Harness 與 Skill」開啟草稿，進入「隔離試跑」。選測試 Workspace，在「試跑 Worker」指定 A 並選已定價的測試模型，填入合成輸入、工具替身與斷言。讓 A 離線、保留合格的 Worker B，再預檢。確認 A 是指定目標，結果顯示尚未驗證且沒有實際領件者。
3. 恢復 A 就緒後建立新預檢，核對草稿版號、付款 Project、預估用量及本次費用上限，再按「確認費用並開始試跑」。保存試跑網址並重新整理，核對同筆工作的實際 Worker、模型、草稿摘要、各項斷言、用量與回收狀態。
4. 重播自動選路時，將「試跑 Worker」或「測試模型」設為「自動選擇」。預檢會標示自動欄位並固定當次的目標組合。核對費率幣別與費用後再確認，從原紀錄查驗實際領件者。預檢目標失效時，可另開預檢重新選擇。 [自動選路操作](../../examples/rudy-sandbox/README.md#由-gateway-選擇試跑目標)
5. 需要真實外部結果時，使用核准測試站並逐案確認寫入。工具替身的外部結果顯示 `not_verified`。要證明建單，須從原工作取得測試站的工單 ID。逾時時先用「查詢原工單」對帳，再按站點授權及紀錄清理。 [測試站操作](../../examples/rudy-sandbox/README.md#在核准測試站建立工單)

在「客服模型與備援」選擇供應服務和模型，核對實測結果。拖曳或用移動按鈕調整順序，第一個模型為主用，其餘依序備援。儲存前可按「還原變更」放棄草稿。核對順序及適用範圍後，勾選確認並按「儲存客服選路」。

已接入的 OpenAI 相容及 MCP Manager Provider 可供客服實測與問答使用。Sandbox 透過 Project 模型別名使用獲授權的 Provider，依費率與預算預檢。Manager 可採 inbound MCP 或 outbound Provider session 供應推論，Worker 依試跑的隔離與節點條件領件。 [受管上游驗收](../../integration/README.md#rudy-受管上游推論)

## 套用及交接

- 由具名且具有全平台 `workspace.write` 的管理者在「Rudy」預檢並建立空 Workspace，再由獲指派的 Workspace 管理者接手範圍內的配置。工作台新建的純文字 Project 資源須通過必要案例，既有資源可儲存必要案例方案啟用相同門檻。在「隔離試跑」重驗需要更新證據的候選案例，完成後回到「版本與管理」執行預檢、覆核及發布。 [依證據套用範例](../../examples/rudy-apply/README.md)
- 從模型、任務、實測或試跑的診斷儲存證據。在 Workspace 的「開啟私人歷程」預覽摘要，確認後複製交接連結。接手者以自己的帳號開啟連結，依目前工作讀權取得證據。刪除個人對話後，具授權的稽核角色仍可查閱正式確認。 [私人歷程與交接範例](../../examples/rudy-history/README.md)
