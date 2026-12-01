# 管理 Harness 與 Skill

平台管理者可在側欄開啟「Harness 與 Skill」。Project 管理者可從所屬 Project 的同名分頁查詢。每筆資源有固定 ID，發布以遞增的版本號識別內容。同一個固定版本可由多個 Agent 或 Workspace 分配重用。[需求與驗收](../requirements/agent-resources/spec.md) · [HTTP 與 MCP 契約](../../contracts/agent-resources-v1.md)

## 發布並套用

1. 在資源庫新增 Harness 或 Skill，輸入純文字、用途及所需工具 ID，建立草稿。受發布治理的範圍由具名作者儲存草稿與預檢，另一位獲授權的管理者覆核。套件依相同具名流程發布。
2. 在「公司 Agent」設定平台 Harness、必要 Skill、專案可選項目及繼承預設。可保留手寫 Harness 和識別碼型 Skill，也能新增手寫操作說明。保存的引用包含資源 ID 與版號。
3. 到 Project 的「Agent 分配」選擇 Workspace。平台管理者可以逐項委派補充 Harness、選用核准的 Skill、加入 Project Skill 或手寫 Skill。Project 管理者依顯示的欄位設定。平台 Skill 支援「繼承平台預設」及明確的零個選用項目。必要項目照常套用。
4. 開啟生效預覽核對順序、來源與版號。引用若有封存、撤銷、範圍或工具政策問題，依阻擋訊息回到來源調整。送件時固定同一組生效內容與摘要。

## 從任務追查 Worker

在「Agent 任務」選取任務後查看「Agent 設定」比對。送件快照可追溯固定來源與摘要，目前設定顯示此刻會套用的版本。若任務排在「等待支援資源的節點」，確認節點已報到、已授權至該 Workspace，且支援 manifest 格式、容量及所需的套件版本。執行節點資訊可查已協商的能力。

派工後，任務顯示 attempt、節點及下發時間。宿主完成內容確認後回報載入狀態。值班人員以載入回執、任務終態和結果參照分別追蹤配置下發與業務處理。[Worker MCP 快速指南](worker-mcp.md) · [任務與節點契約](../../contracts/agent-resources-v1.md#b3-節點協商領件與載入)

## 變更與回復

- 發布新資源版本後，到「使用位置」查看固定引用。批次升級先選舊、新版與目標，核對預覽的變更與阻擋項目。套用會建立各目標的 Agent 草稿，依既有流程審查與發布。部分成功時，取得新預覽後可針對原先的阻擋項目重試。
- 封存停止編輯、發布及新增引用，舊有固定引用仍可執行。緊急撤銷停止使用該版的新任務，並取消已入列與執行中的相依任務。取消中的 attempt 仍依原租約等候回收確認。
- 若要回復，建立新的 Agent 草稿並指向仍可引用的前一版。已送件任務保留原本的快照。保留政策完成清理後，歷史頁仍可查來源、版號、摘要及下發與載入紀錄。

逐批交付與升級驗證由功能分支整合環境執行。對持續使用的環境，先部署 Gateway 與相容 Worker，使用獨立 Workspace 驗證後，再於各分配啟用資源。切回舊 Worker 前，完成需要新版內容的執行中任務並以可協商的節點處理佇列；保留讀取新版快照的 Gateway。

## 套件型 Skill

由具名管理者在 Skill 草稿選擇套件、指定宿主類型與版本，加入附件並選擇入口檔。上傳完成後執行預檢，由另一位具名管理者覆核。版本詳情可取得核准的附件。將原始檔案依 manifest 路徑安裝在部署者管理的目錄，再以同版 manifest 建立 `.corgi-package.json`，其中包含 `text_sha256`、`required_tools` 與 `package`。

外部 Worker 的 `node.json` 以 `package_installations` 綁定 `project_id`、`ref`（`resource_id` 與 `revision`）、`host_type`、`package_sha256` 及絕對路徑 `install_dir`。宿主在 MCP 報到宣告對應的 `package_hosts`。轉接器驗證本機檔案與租約下載的附件摘要，領件時回傳 `package_entrypoints`。宿主透過已核准的安裝方式開啟入口，再回報載入結果。內建 Chat Worker 支援文字 Harness 與 Skill；套件就緒須以支援該宿主類型的節點宣告。模型試跑支援文字配置，套件由已安裝的宿主在隔離 Workspace 驗證。[套件契約](../../contracts/agent-resources-v1.md#b4-套件與附件)

## 保留政策

要清理已封存或撤銷版本的正文，平台管理者可在既有 `POST /v1/admin/retention/purge` 操作加入 `agent_resource_before`，以平台或完整 Project 為範圍。Gateway 檢查生效引用、待處理草稿、保留中的任務及稽核紀錄。附件清理依內容摘要確認沒有其他草稿或版本共用。版本號、摘要、撤銷與下發回執保留供稽核。
