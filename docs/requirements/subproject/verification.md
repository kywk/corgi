# 驗證入口與放行紀錄

SP0、SP1 已通過 [AC01–05](acceptance.md)。開放建立、查詢與管理政策。SP2–SP6 及 AC06–18 待驗。

## 環境

使用含 testing/synctest 的 Go 工具鏈、Maven、專案指定 Node.js 版本與已安裝依賴。依 [整合說明](../../../integration/README.md) 建立隔離 PostgreSQL，使用具 CREATEDB 的測試帳號，設定 GATEWAY_TEST_DATABASE_URL。Flyway 與測試須指向核准的隔離環境。只從空庫 migrate、validate，再複製範本。實際環境先讀本地入口，不在通用紀錄填入連線資訊。

## 從儲存庫根目錄執行

```sh
git diff --check
scripts/flyway.sh migrate
scripts/flyway.sh validate
env -u GOROOT go test -count=1 -v ./contracts ./internal/gateway ./integration
(cd sdks/go && env -u GOROOT go test -count=1 -race ./...)
mvn -f sdks/java/pom.xml test
npm test --prefix sdks/node
npm run build --prefix ui
```

- SP0 起將共用向量放入 integration/testdata/subproject，由三語及 Gateway 消費。新增契約與交易案例需逐一對應 AC 編號。檢查實際測試數與 skip 原因。
- SP1 起驗證併發建立、收到回應前中斷、限流與拒絕副作用。SP2 起參考[真實 Gateway 測試](../../../integration/sdk_availability/README.md)建立子案整合入口，分別記錄三語與 HTTP 直連的狀態、任務、派工、預留及收據數。
- SP3 起參考[瀏覽器驗證方式](../project-availability/verification.md)，在 ui/scripts 增加子案腳本。Chromium、WebKit 各驗寬窄畫面與無權角色。SP4 使用兩個 Gateway 實例交錯執行接受移轉、舊快照送件與原任務讀取。
- SP5 從乾淨環境跑完整鏈路、[範例](../../../examples/)與[指南](../../guides/consumer-integration.md)。SP6 增加跨期、併發、警示與去重對帳。合成向量、真實整合、瀏覽器結果分列。

| 批次 | 必要證據 | 目前狀態 |
| --- | --- | --- |
| SP0 | 契約差異、資料關聯試驗、共用向量 | 2026-12-16 通過 AC01 |
| SP1 | 空庫、拒絕、三語接真實 Gateway、零派工 | 2026-12-16 通過 AC02–05 |
| SP2 | 同工作區執行、心跳、派工與預留 | 可由 SP21 開始 |
| SP3–SP4 | 瀏覽器、跨域、移轉競態、歷史歸屬 | 待開始 |
| SP5 | 完整情境、限制、交接 | 待開始 |
| SP6 | 預算競爭與彙總對帳 | 待開始 |

每次補日期、HEAD、工具版本、案例、命中數、通過、失敗、略過、待環境驗證與證據位置。未命中與略過均不得標示通過。

## SP0 放行與交接（2026-12-16）

**SP01、SP02 完成，SP11 可進場。** 起點 dcb3ba5，需求基準 ec6b2d6，儲存試驗 3227dd3，契約 ef5e81f，整合 3b47a16，驗證程式 HEAD 784beed。僅交付規格、樣本與測試。HTTP v1、OpenAPI 3.1.0（v1、註冊 1.0.0）、握手 1.0 與 Flyway V18 均未變。一般 Project 維持原行為，子案建立、查詢、配給、送件與移轉均未公開。三語呼叫、預設值與錯誤處理未變，消費端指南及既有範例無須調整。

### AC01 證據

| 入口 | 實際命中與判定 |
| --- | --- |
| [契約測試](../../../contracts/subproject_test.go) | 兩份 OpenAPI 與 HTTP v1 discover 範例一致。[50 筆目標向量](../../../integration/testdata/subproject/cases.json)全部命中，含兩種業務切分、孫案拒絕、兩服務需求交集、隱藏範圍、重送與錯誤。合成結果只驗[目標契約](../../../contracts/subproject-sp0.md) |
| [一般專案 HTTP](../../../integration/project_boundary_test.go) | 真實 Gateway 複用三筆一般建立反例，合計七種注入皆 400 invalid_request，同 Slug 隨後可建立。同名握手只回本案、無父、建立權關閉。跨域、同域未授權及不存在皆 404 project_inaccessible |
| [三語共用握手](../../../integration/testdata/subproject/handshake.json) | Go TestAC01ProjectBoundary、Java ac01ProjectBoundary、Node.js AC01 各驗請求、正常回應與偽造建立權。後者各拒絕為 invalid_response、project_inaccessible、invalid_handshake。另跑現行註冊連線三語皆通過 |
| [資料試驗](../../../integration/subproject_storage_test.go) | CreatorRequirements、SourceAndEpoch、TaskAndArtifactFK 全通過。兩服務需求不混用，同名外域身分及舊 epoch 拒絕。改寫投影與任務被 23514 擋下，跨域 Key 與附件被 23503 擋下，舊任務晚完成仍屬來源。[現行 consumer FK](../../../internal/testdb/agent_tasks_test.go) 另驗無當地 Key 的任務 |

### 執行紀錄

使用 Go 1.27.5、Java 21.0.9、Maven 3.9.16、Node.js 22.24.0、PostgreSQL 17.11、Flyway 13.13.0。空庫執行上方 migrate、validate，18 份全通過。設定 GATEWAY_TEST_TEMPLATE_DATABASE 供測試複製。Gateway 套件無程式差異，獨立執行。Go 數量先列頂層，括號另列含子測試的筆數，勿加總。

| 實際指令 | 通過 | 失敗 | 略過 |
| --- | ---: | ---: | ---: |
| `env -u GOROOT go test -count=1 -v ./contracts ./integration` 中的 contracts | 38（261） | 0 | 0 |
| 同指令 integration | 27（39） | 0 | 15（18） |
| `env -u GOROOT go test -count=1 -v ./internal/gateway` | 360（621） | 0 | 13 |
| `env -u GOROOT go test -count=1 -v ./internal/testdb -run '^TestAgentTasksSchema$'` | 1 | 0 | 0 |
| `CORGI_TEST_LIVE_SDK=1 env -u GOROOT go test -count=1 -v ./integration -run '^TestRegistrationLiveSDK$'` | 1（4） | 0 | 0 |
| `(cd sdks/go && env -u GOROOT go test -count=1 -race -v ./...)` | 56（94） | 0 | 0 |
| `mvn -f sdks/java/pom.xml test` | 69 | 0 | 0 |
| `npm test --prefix sdks/node` | 73 | 0 | 0 |
| `npm run build --prefix ui`、`git diff --check` | 兩項 | 0 | 0 |

首跑 HTTP 測試在七項拒絕後誤用未初始化的測試伺服器，改用原連線帶入核發的 Key。Java 測試補宣告 InterruptedException 後重跑。兩項最終均通過。AC01 無失敗或略過。

- Gateway 略過 12 個瀏覽器案例及外部互通。integration 略過 12 個頂層瀏覽器案例、GA12／14／15 的瀏覽器子案例、A2／A4 子程序及 LiveSDK。僅 LiveSDK 已另開旗標補驗。其他入口未設定瀏覽器與管理站、外部互通旗標或子程序，留給整合 QA，未計入通過。實機未驗。
- [盤點](inventory.md)區分實表與查詢內模擬。A1 → B2 → A3 和來源映射尚未持久化。SP11 依[資料約束](data-model.md)建立關係、有效區間及來源與當地外鍵，驗 AC02。SP12–14 依矩陣開放建立查詢並驗 AC03–05。SP21 驗實際送件及單一預留，SP41／42 驗競態、歷史讀權與扣款對帳。SP0 無子案執行或結算證據。

## SP1 建立與待配置（2026-12-16）

基準 main `9c87cd2`，工作樹乾淨。SP11 資料庫 `a5f5036`，SP12–14 分支整合 `918dcd2`、`5ad18f1`，共用路由與驗收整合至 `51454bd`，另補 AC03 SDK 拒絕測試及本次交接。整合者負責路由、契約複核、跨領域驗收及文件。HTTP v1、兩份 OpenAPI 3.1.0（v1、註冊 1.0.0）、握手 1.0。沿用 SP0 工具版本，直接更新 Flyway 初始結構 V18，無回填或升級重播。

- SP11／AC02 在空庫驗證子案、歸屬區間、映射、封存唯一性與投影約束。外部 ID 長度、大小寫、純點號、中文名稱、跨母案、自指與孫案見 internal/testdb 與整合案例。
- SP12／AC03、05 開放母案 Key 建立、查清單、查詳情及具名管理政策。驗預設拒絕、撤權、舊修訂、錯母案、異身分、跨域與欄位注入。Go SDK、握手、直連、Group、串流、工作流、線性流程與註冊遭拒。逐次比較全庫任務、預留、帳本、費用、嘗試、派工及註冊等計數，沒有新增。
- SP12／AC04 雙 Gateway 競爭同 ID、丟棄回應、換鍵、重啟均僅一案，異名 409。受控時鐘驗 10／11 次與 60 秒恢復，99 案競爭第 100 席，封存釋額。移轉及封存情境以資料庫測資建立，未驗正式移轉或封存 API。
- SP13／AC03、05 的 Chromium 實際後臺驗寬 1440、390、鍵盤開權、重載、查詢、關閉建立權及既有存取。另以模擬資料驗唯讀、403、409 與窄畫面。SP14／AC03–05 由[三語範例](../../../examples/subproject/README.md)以同一把母案 Key 和外部 ID 對實際測試 Gateway 建立、重送、找回及讀取詳情，均回同一正式 ID，維持待配置。

### 實際執行與證據

Go 列頂層筆數，括號含子測試。重跑另列，不加總。資料庫連線及範本依上方設定。整合測試另匯出 `CORGI_TEST_LIVE_SDK=1`、`GATEWAY_TEST_BROWSER_PYTHON=$PWD/ui/.venv/bin/python`、`PLAYWRIGHT_BROWSERS_PATH=$PWD/ui/.venv/browsers`。原始紀錄保存在忽略目錄 local/sp1/51454bd 下，檔名如下。

| 實際指令 | 通過 | 失敗 | 略過 | 紀錄 |
| --- | ---: | ---: | ---: | --- |
| `scripts/flyway.sh migrate`、`scripts/flyway.sh validate` | 各 18 | 0 | 0 | final-flyway.log |
| `env -u GOROOT go test -count=1 -v ./internal/testdb` | 4 | 0 | 0 | final-db.log |
| `env -u GOROOT go test -count=1 -v ./internal/gateway` | 372（659） | 0 | 13 | gateway.log |
| `env -u GOROOT go test -count=1 -v ./integration` | 33（78） | 0 | 13（16） | integration.log |
| `env -u GOROOT go test -count=1 -v ./integration -run '^TestSubprojectAC03AC05Control$'` 補 Go SDK 後 | 1（23） | 0 | 0 | sdk-denial.log |
| `env -u GOROOT go test -count=1 -v ./contracts ./examples/embedded` | 38（261）、4（6） | 0 | 0 | final-contracts.log |
| `env -u GOROOT go test -count=1 -v ./contracts` 補外框後 | 38（261） | 0 | 0 | validated-contracts.log |
| `uv run --offline --no-project --with openapi-spec-validator --with pyyaml python -B -m unittest discover -s contracts -p 'test_*.py'` | 18 | 0 | 0 | py.log |
| 同一 uv 環境以 `OpenAPIV31SpecValidator(doc).validate()` 逐份驗證 | 2 | 0 | 0 | validated.log |
| `(cd sdks/go && env -u GOROOT go test -count=1 -race -v ./...)` | 62（131） | 0 | 0 | final-go.log |
| `mvn -f sdks/java/pom.xml test` | 76 | 0 | 0 | final-java.log |
| `npm test --prefix sdks/node` | 81 | 0 | 0 | final-node.log |
| `npm test --prefix ui/admin` | 128 | 0 | 0 | admin.log |
| `npm run build --prefix ui`、`ui/.venv/bin/python -B ui/scripts/subprojects.py` | 各 1 | 0 | 0 | final-ui.log、browser.log |

首輪 `env -u GOROOT go test -count=1 -v ./internal/gateway ./integration -run '(Subproject|SpAdmin|SP12|AC01ProjectBoundary)'` 的 AC03 稽核斷言誤將 Key 譜系當作操作者，改查該案 consumer 身分後通過（focus.log、control.log）。全檔 OpenAPI 首驗發現基準已有 CompanyAgent、WorkspaceAgentAssignment 回應與 TaskStatus 查詢參數缺少外框，補齊後兩份全過。SP1 專屬案例最終無失敗或略過。

Gateway 略過 12 個其他瀏覽器案例及外部互通。integration 略過 11 個頂層管理瀏覽器案例、GA12／14／15 瀏覽器子案例及 A2、A4 子程序。各專用站點、旗標及子程序未配置，交整合 QA。未驗實機部署，WebKit 依 SP3 計畫處理。

**放行至 SP1。** SP21 可依 V18 關係、建立者、單案存取與待配置快照開始 AC06–08，先驗需求來源、配給版本、所有入口重驗與單一預留。SP22、23 待 SP21 串接後驗後臺啟用、三語握手、心跳與送件至 AC09。尚未開放子案執行、批查、更名、封存或跨工作區移轉。SP41／42 仍須驗歷史讀權及費用對帳。
