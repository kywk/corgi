# 開工介面與資料設計

本頁記錄儲存與執行設計。使用端依[Agent 資源契約](../../../contracts/agent-resources-v1.md)與[正式 OpenAPI](../../../contracts/openapi-v1.json)接線。

## 資料邊界

資源主檔保存 kind、scope、project_id、穩定 ID 與封存狀態。版本以 (resource_id, revision) 唯一，保存格式、內容摘要、正文或資產索引與發布紀錄。草稿另有 base_revision 與 draft_version。引用保存 target（公司 Agent 或 Project／Workspace 分配）、來源版本、必要性與排序，反向索引供影響分析。任務快照保存最終順序、解析器版本及不可變來源，attempt 的下發及載入事件單獨記錄。以外鍵與服務端授權雙重檢查 scope；生命週期與歷史引用禁止連鎖刪除。

## 操作與併發

平台集合使用 /v1/admin/agent-resources，Project 集合採 /v1/admin/workspaces/{workspace_id}/projects/{project_id}/agent-resources。集合提供列表與新增，單項提供版本、草稿、發布、封存、撤銷與使用位置。清單分頁並允許依種類與狀態篩選。草稿寫入比對預期 revision；發布以草稿版本與操作鍵去重，同鍵不同內容拒絕。使用位置先依呼叫者授權過濾再計數。跨範圍資源沿用不可見資源的回應；版本衝突回 409 並提示重載。詳細錯誤及欄位位置見正式契約。

Agent 與分配寫入擴充結構化引用，沿用原發布與 preflight 流程。預覽接收候選設定與 scope，回傳有序區塊、有效 Skill、來源 revision、衝突與相容性需求。舊客戶端更新傳統欄位時保留它無法表達的引用；若操作會覆蓋新設定，回報衝突。批次升級以目標 revision 防止覆蓋他人變更。

## 與 Worker 的交接範例

例如 local-ai/qa 啟用平台 summary v1 與 Project qa-format v2。解析後保存兩筆來源及其內容摘要。領件除既有欄位外，依協商提供版本化 manifest，含 content_format、source_revision、digest、size 及正文或 attempt 範圍資產參照。載入回報綁定 node、attempt、lease 與 digest，重送同一事件只計一次。舊 MCP 只看見舊契約可表達的任務。評估試跑讀同一解析結果並保留現有路由限制。

單一正文上限為 32 KiB，合成正文最多 128 KiB。單檔上限為 8 MiB，每套件最多 16 個附件、總量 32 MiB。單次合成最多 64 個附件、總量 64 MiB。正文、資產與 manifest 使用 SHA-256。資產依內容定址，以有效租約的附件 ID 取用。清理前檢查生效引用、保留中的任務及稽核保存期限。
