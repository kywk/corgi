# Project Manifest 1.0

CR00 目標契約，尚未上線。[正式 JSON Schema](../../../contracts/consumer-manifest.schema.json) · [首次宣告](fixtures/first.yaml) · [正式匯出](fixtures/export.json) · [正文向量](fixtures/hash.json) · [HTTP](interfaces.md)

## 驗證順序

1. YAML 1.2 單文件（JSON 型別）、JSON 與程式化物件使用相同資料模型。只收有效 UTF-8、Unicode 純量和字串鍵。建物件前拒絕重複鍵、合併鍵、錨點、別名、自訂標籤與非有限數。保留十進位精度。禁止機密、程式、套件、腳本、私有端點或自訂可執行工具。受管資源只能以已授權參照使用。
2. 依 Draft 2020-12 驗結構。除內嵌 Schema 外只收明列欄位。manifestVersion 必為字串 `"1.0"`。project 為正式 ID、3–63 字元的 Slug 或含 id 與選填 slug 的物件，兩者須解析一致。accessClient 僅比對，身分由憑證決定。Consumer 匯出須有 accessClient、正式 project.id、有設定時的 slug、每個 Agent 的配給組、實際契約與授權參照，禁止正文。Development 另驗逐項正文匯出權，僅附獲准的 content，不附 file。
3. 定義本地資源必填 namespace。每段小寫英數以單一連字號分隔，句點只分隔 Namespace 層級與最後一段名稱。保留 corgi、system、platform 與子範圍，允許有權引用。Agent 名在清單內唯一，Skill 與 Harness 分類計名。先比對本次定義，再查正式範圍內核准資源。依類型及完整名拒絕重複參照（含跨 requiredSkills 與 optionalSkills）、循環與越權。合法缺件列阻擋，選用 Skill 缺件不阻擋。Namespace 申請不授予所有權。
4. file 與 content 恰一。從 Manifest 目錄解析相對路徑，禁止網址、絕對路徑及上層跳脫。解析符號連結後仍須在指定資源根目錄內，開檔時防止路徑替換。讀原始 UTF-8，保留 CRLF，送出前以 content 取代 file。parameters、inputSchema、outputSchema 另以 Draft 2020-12 驗證，僅允許文件內片段參照，不存取網路。
5. 預設上限為 100 Agent、200 Skill、50 Harness、單篇正文 32768 bytes。原檔、展開 file 後完整物件的緊湊 JSON 與正規化後完整 JSON 各不得超過 2097152 UTF-8 bytes。不得只量索引。Schema 的 maxLength 按字元計，實作另驗位元組數、名稱唯一性、參照及授權。後端重驗，去重後每資源至多 5 個待審版，每 Client × Project 至多 500 項待審。

## 版本與解析

- 資源定義的 version 為選填精確標籤 x.y.z，各段為無前導零的非負十進位整數。同標籤異內容建立待審版並警示，僅改標籤沿用審核。並行以正式範圍、種類、完整名及行為摘要去重，禁止用到達順序覆蓋。
- 參照可用完整名稱字串或含 name 的物件。物件可擇一加 version（精確或 ^x.y.z）或 revision（正式正整數）。^ 下界含指定版，上界不含最左非零位加一並清零右側的版本，^0.0.0 上界 0.0.1。例 ^0.2.3 小於 0.3.0。無條件物件正規化成字串。標籤多義須明選 revision，禁止自動換版。
- Agent 的 bindingId 與 bindingRevision 同時出現，與 preferredAgent 互斥。未指定配給可宣告偏好或僅列需求。每個成員須獨自滿足全部必要條件。最終由管理者固定版本，撤銷優先於快照。

## cr-json-1

摘要為 `sha256:` 接 64 個小寫十六進位字元。Manifest 1.0 固定使用 cr-json-1，摘要紀錄另存 normalization，前綴與版本不加入待雜湊位元組。

- 物件鍵依原始 UTF-8 位元組升冪。無 BOM、額外空白或尾端換行。字串保留 Unicode，不正規化、不跳脫斜線、HTML、U+2028 或 U+2029。雙引號與反斜線加反斜線，控制字元先用最短的 \b、\t、\n、\f、\r，其餘 U+0000–001F 用小寫 \u00xx。
- 數字絕對值 ≤ 9007199254740991，展開指數、去小數尾零後至多六位小數。不得四捨五入。輸出十進位、不用指數、負零為 0。僅內嵌 Schema 內允許 null。Schema 內陣列全部保序，物件鍵及數值仍遵循本規則。
- agents、resources、requiredSkills、optionalSkills、requiredTools、requiredCapabilities、配給的 skills 與 members 為集合。先正規化元素，再按每個元素的完整緊湊 JSON UTF-8 位元組排序，禁止只按 name 排序。harnesses 掛載順序與其他序列保留。Agent 展開 required 預設 true。除下列固定投影外，缺省欄位省略，明列空陣列保留。

| 摘要 | SHA-256 輸入 |
| --- | --- |
| text_sha256 | 原始正文 UTF-8，沿用既有純 hex，見正文向量 |
| contentHash | 資源物件展開 file 後去掉 name、version，保留 content、工具、能力、參數與相依條件。未解析時只代表宣告，核准組合另以固定 revision 取代相依條件再計算 |
| requirementHash | 單一展開預設的 Agent 物件，含條件和指定配給。與 manifestHash 一起查詢才能識別同名相依正文異動 |
| manifestHash | 僅 manifestVersion、原 project 值、agents、resources 四鍵。後兩者缺省為 []。將本地 skills、harnesses 定義合成 resources 集合，每項僅 kind（skill 或 harness）、完整 name、contentHash。排除 accessClient、獨立 namespace 欄、標籤、路徑與連線觀測 |
| bindingHash | Gateway 以 requirementRevision、target（固定發布識別）、skills、harnesses（各含 name 與 revision）、members、requiredTools、overrides、policy 計算。policy 含生效模型與執行權限。核准集合只能即時縮小，擴大或換版須重審 |

CR01 的 cases.json 中，first.json 的 resources 順序為 explain、total、read、check、tax。export.json 的 resources 為 []。development.json 在同一匯出上只增加 erp.check 正文，三者的 manifestHash 依序為

```text
sha256:f7ea2b636c3507efc6e252bb0596673c3d885fe7f0a2d69905a03716dbcc7fae
sha256:cc1eb3be1689377648487183de2485126c377c4c2db4f12aff91873255935e60
sha256:0b91f05d59e37679886b10827ea89b32a763f65096e04297eaeecadeb6fe9376
```

從專案根執行 `uv run --with jsonschema --with pyyaml python contracts/test_consumer_manifest.py` 驗證結構與範例。跨語言摘要驗證歸 CR01，實際讀檔、授權及競爭驗收見 [AC05、07、11、15](acceptance.md)。
