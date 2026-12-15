# CR01 消費端註冊共用向量

從儲存庫根目錄執行。需要 Python 3 與 PyYAML、Go 1.23+、JDK 17 與 Maven、Node.js 20+。測試只讀本地樣本，不需要憑證、資料庫或 Gateway。

```sh
python3 integration/testdata/consumer-registration/verify.py
(cd sdks/go && env -u GOROOT go test -count=1 -run '^TestConsumerRegistration' .)
mvn -f sdks/java/pom.xml -Dtest=ConsumerRegistrationTest test
node --test sdks/node/test/consumer-registration.test.mjs
```

## 從資料重算

- [first.yaml](first.yaml)、[export.json](export.json) 和 [hash.json](hash.json) 起自[設計樣本](../../../docs/requirements/consumer-registration/manifest.md)。verify.py 用 PyYAML 比對 first.json 的三項需求、五個 Skill，並以檔案正文替換 check 後重驗。skills/check.md 最後沒有換行。
- 三語各自讀取 first.json、Consumer 匯出 export.json 與 Development 匯出 development.json。Consumer 只有配給與參照。程式從 Consumer 加上 erp 命名空間和獲准的 check 檔案正文後，必須與 Development 完全相同。
- hash.json 的五筆正文保留原始 UTF-8、LF／CRLF 及不同 Unicode 組合，sha256 為純 hex。其餘向量一律對 canonical 的 UTF-8 位元組計算 SHA-256，結果加上 `sha256:`。三語分別從 input 或 Manifest 計算，先比對正規化字串，再比對摘要。
- [cases.json](cases.json) 的 manifests 用 manifestVersion、原 project、agents、resources 四鍵。Agent 補 required 預設 true。三份樣本的本地資源都只有正文影響行為，先雜湊只有 content 的物件，再把 kind、完整 name、contentHash 放進索引。accessClient 另作身分核對。
- vectors 的 14 筆輸入已投影至行為、配給、需求或正規化測試欄位，不能整筆送去註冊。工具重排結果相同，換行、工具、相依版本、必要性、成員上限、政策與 Harness 順序影響摘要。utf8 和 numbers 刻意測試非 BMP 字元、HTML、控制字元、負零、指數、小數與安全整數界線。

cr-json-1 依 UTF-8 排物件鍵及集合元素的完整緊湊 JSON。harnesses 和內嵌 Schema 陣列保序。字串使用最短 JSON 跳脫，數字以十進位去尾零，絕對值至多 9007199254740991，小數至多六位，僅 Schema 內允許 null。

## 負例與邊界

- [checks.json](checks.json) 的 sources 用邏輯名稱對應合成配給版本，分別驗 discover、manifest、hybrid。同名不同版回 conflict，無探索權不得取探索清單。scope 以 Development 驗身分、專案與逐項正文匯出權。forbidden、conflict 是離線判定標記，非 HTTP 錯誤碼。
- fields 逐欄驗參照版本條件、revision、摘要格式、數值、空值、未知欄位與本地路徑。file 正例限本組 skills 目錄。limits 是「可接受最大值、首個超限值」。三語核對上限表，verify.py 另實際產生 100 Agent、200 Skill、50 Harness 共 2 MiB 的緊湊 JSON 和多一個位元組的版本，並量測多位元組正文的 32 KiB 邊界。
- [competition.json](competition.json) 固定同一範圍、同名資源，vector 指向 cases.json 的行為。三語按摘要去重，verify.py 另展開 copies 並重排五組提交。120 種順序都應得到三個行為版本，只有 1.0.0 對應多個摘要，須明選 revision。

本批是測試用契約實例。YAML 解析由共用檢查執行。三語正規化器只覆蓋樣本，Node.js 使用可由 JSON.parse 保留的測試數值。正式 SDK 的無損十進位解析、路徑與符號連結防護、Gateway 授權、並行交易及額度拒絕仍須依[驗收矩陣](../../../docs/requirements/consumer-registration/acceptance.md)驗證。
