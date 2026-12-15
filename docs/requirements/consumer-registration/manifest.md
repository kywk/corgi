# Project Manifest 1.0 草案

[消費端範例](../../guides/consumer-registration.md) · [空專案範例](fixtures/first.yaml) · [匯出範例](fixtures/export.json) · [正文摘要向量](fixtures/hash.json)

同一份語意支援 YAML、JSON、程式化建立。下表是 CR0 產生正式 JSON Schema 的輸入，新增執行欄位前先定義摘要與審核語意。

| 欄位 | 型別與限制 |
| --- | --- |
| manifestVersion | 必填字串 1.0，YAML 必須加引號 |
| project | 必填 ID、Slug 或含 id 與選填 slug 的物件。兩者皆有須解析一致 |
| accessClient | 正式匯出必填，供比對，不作為身分來源 |
| namespace | 宣告本地資源時必填，名稱規則見 Q63 |
| skills、harnesses | 陣列。每項含 name，可帶 version、requiredTools、能力及相依參照。正文 file 或 content 擇一 |
| agents | 需求陣列，name 在本清單唯一。required 預設 true。既有配給用 bindingId 與 bindingRevision，偏好用 preferredAgent。兩者互斥 |
| requiredSkills、optionalSkills、harnesses | Agent 下的完整名稱陣列，或含 name 與版本條件的參照。Skill 必要與選用不可重複。Harness 保留順序 |
| requiredTools、requiredCapabilities、inputSchema、outputSchema | 可選需求，只能縮限候選。不可附憑證、執行腳本或私有端點 |

資源參照以類型與完整名稱解析，先查本次定義，再驗證可引用的已核准版本。純參照無須在資源定義陣列重複宣告。拒絕重複鍵、循環相依、未授權跨範圍引用及非法路徑。合法但尚缺資源的需求保留，列為阻擋。正規化前後都檢查大小，拒絕 YAML 自訂型別及展開炸彈。檔案解析實際路徑後仍須位於允許目錄。

## 摘要分層

1. text_sha256 沿用[資源正文](../../../contracts/agent-resources-v1.md)的 UTF-8 位元組，保留空白、換行及 Unicode。
2. Resource Hash 取行為欄位，file 展開為正文，忽略來源路徑、純顯示及消費端版本標籤。相依資源使用固定參照，未解析時只有宣告摘要，不得視為核准版本。
3. Manifest Hash 對專案需求、名稱、版本條件、必要性及內容摘要取值。環境機密、時間、SDK 版本與執行個體不納入。範圍另由伺服器身分和正式 Project ID 限定。
4. Binding Hash 由 Gateway 對最終配置與實際權限計算，含順序、覆寫、政策及核准成員上限。限制即時縮小時取交集，不得擴大核准集合。

CR0 建議使用 SHA-256 與版本化的確定性 JSON，展開預設、無序集合依 UTF-8 位元組排序、拒絕非有限數值。正式凍結前補齊跨語言數字、跳脫、空值及集合測試，禁止直接雜湊 YAML 原檔。附檔僅驗正文層，不能代替行為或配給摘要。
