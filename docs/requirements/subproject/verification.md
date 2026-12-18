# 驗證入口與放行紀錄

[SP8 驗證與復原](sp8/verification.md) 列出切換與復原順序。實測結果見 [SP8 驗收矩陣](sp8/acceptance.md)。以下為歷史批次紀錄。

SP0–SP7 已通過本機隔離驗收 [AC01–24](acceptance.md)。已開放跨工作區移轉、目標重配、原 Key 恢復執行與任務成功費共用預算。

## 環境

使用含 testing/synctest 的 Go 工具鏈、Maven、專案指定 Node.js 版本與已安裝依賴。依 [整合說明](../../../integration/README.md) 建立隔離 PostgreSQL，使用具 CREATEDB 的測試帳號，設定 GATEWAY_TEST_DATABASE_URL。Flyway 與測試須指向核准的隔離環境。只從空庫 migrate、validate，再複製範本。實際環境先讀本地入口，不在通用紀錄填入連線資訊。

## 從儲存庫根目錄執行

以下完整回歸另需 rg、uv、能以 SSL_CERT_FILE 信任測試 CA 的 Python 3 和 UI 的 Playwright 環境。確認目前 Python 使用的瀏覽器目錄同時含 Chromium、WebKit。若設定 PLAYWRIGHT_BROWSERS_PATH，兩個引擎都要安裝在該目錄。A2、A4 由腳本先建置子程序，主套件排除這兩案，另行核對腳本各命中一案。三語範例和 SDK 測試依序執行，避免同時重建 dist。

```sh
set -e
unset GOROOT
git diff --check
scripts/flyway.sh migrate
scripts/flyway.sh validate
npm run build --prefix ui
npm test --prefix ui/admin
export CORGI_TEST_LIVE_SDK=1 CORGI_TEST_INTEROP=1
export GATEWAY_TEST_BROWSER_PYTHON="$PWD/ui/.venv/bin/python"
export GATEWAY_RUDY_HISTORY_PLAYWRIGHT="$GATEWAY_TEST_BROWSER_PYTHON"
export GATEWAY_RUDY_SANDBOX_PLAYWRIGHT="$GATEWAY_TEST_BROWSER_PYTHON"
export RUDY_BROWSER_PYTHON="$GATEWAY_TEST_BROWSER_PYTHON"
for key in $(rg --no-filename -o 'GATEWAY_TEST_[A-Z0-9_]+_ADMIN_DIR' internal/gateway integration -g '*_test.go' | sort -u); do
  export "$key=$PWD/ui/admin/dist"
done
go test -count=1 -v ./contracts ./examples/embedded ./internal/testdb
go test -count=1 -timeout=35m -v ./internal/gateway
bash integration/run.sh A2
bash integration/run.sh A4
bin=$(mktemp -d)
go build -o "$bin/worker-mcp" ./cmd/worker-mcp
export CORGI_INTEGRATION_WORKER_MCP="$bin/worker-mcp"
go test -count=1 -timeout=35m -v ./integration -skip '^(TestA2$|TestA4$|TestSubprojectBrowser)'
for browser in chromium webkit; do
  CORGI_SUBPROJECT_BROWSER="$browser" go test -count=1 -timeout=15m -v ./integration -run '^TestSubprojectBrowser'
done
(cd sdks/go && go test -count=1 -race ./...)
mvn -f sdks/java/pom.xml test
npm test --prefix sdks/node
uv run --no-project --with openapi-spec-validator --with pyyaml python -B -m unittest discover -v -s contracts -p 'test_*.py'
uv run --no-project --with openapi-spec-validator python -B -c 'import json, openapi_spec_validator as v
for name in ("openapi-v1", "openapi-consumer-registration"):
    v.OpenAPIV31SpecValidator(json.load(open("contracts/"+name+".json"))).validate()'
go vet ./...
```

- SP0 起將共用向量放入 integration/testdata/subproject，由三語及 Gateway 消費。新增契約與交易案例需逐一對應 AC 編號。檢查實際測試數與 skip 原因。
- SP1 起驗證併發建立、收到回應前中斷、限流與拒絕副作用。SP2 起使用[子案整合入口](../../../integration/README.md)，分別記錄三語與 HTTP 直連的狀態、任務、派工、預留及收據數。
- SP3 起參考[瀏覽器驗證方式](../project-availability/verification.md)，以 integration 的 TestSubprojectBrowser 系列驗證。Chromium、WebKit 各驗寬窄畫面與無權角色。SP4 使用兩個 Gateway 實例交錯執行接受移轉、舊快照送件與原任務讀取。
- SP5 從乾淨環境跑完整鏈路、[範例](../../../examples/)與[指南](../../guides/consumer-integration.md)。SP6 增加跨期、併發、警示與去重對帳。合成向量、真實整合、瀏覽器結果分列。

| 批次 | 必要證據 | 目前狀態 |
| --- | --- | --- |
| SP0 | 契約差異、資料關聯試驗、共用向量 | 2026-12-16 通過 AC01 |
| SP1 | 空庫、拒絕、三語接真實 Gateway、零派工 | 2026-12-16 通過 AC02–05 |
| SP2 | 同工作區執行、心跳、派工與預留 | AC06–09 通過 |
| SP3 | 治理、雙瀏覽器、逐案交易與歷史結算 | AC10–13 通過 |
| SP4 | 跨域、移轉競態、歷史歸屬 | AC14–16 通過 |
| SP5 | 完整情境、限制、交接 | AC17 以本機隔離驗收放行 |
| SP6 | 預算競爭與彙總對帳 | AC18 與 AC01–17 回歸通過 |
| SP7 | 任務操作、工具與回條、技能載入 | AC19–24 與 AC01–18 回歸通過 |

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

## SP2 同工作區執行（2026-12-16）

基準 `5875375`，Wave A `04d6665`，Wave B `3f812de`，整合修正 `2eca32c`，回歸測試 `dd49e31`。HTTP v1、OpenAPI 3.1.0、握手 1.0、Flyway V18。原始紀錄與逐案結果僅在 Git 忽略的 `local/sp2/`。頂層案例按測試名稱去重，失敗與略過須另見同一案例通過才列入最終通過數。

### 命中與證據

| 任務 | 實測結果 | 紀錄 |
| --- | --- | --- |
| SP21 AC06 | 同母案兩案使用不同供應商與費率。相同訊息 ID 不串案，SSE 重送不新增派工或收據。拒絕其他來源、錯案、未核准版本、Group 配給及撤銷當地使用權。直接改寫已完成任務的授權版本與費率皆回 SQLSTATE 23514 | integration.log、retry-ac06.log |
| SP21 AC07 | 使用隔離資料建立母案需求版本與審核狀態。移除再加不復活舊配給，遲到核准、過期預覽與缺 Skill 被拒。既有任務完成且只收費一次，未受影響項可送件 | integration.log |
| SP21 AC08 | 六態、母子暫停、恢復、目標停用、離線不可排隊、明拒競態及撤權。驗證原生送件、串流、A2A、MCP、Group 與工作流拒絕。封存狀態以測資建立 | integration.log、gateway.log |
| SP22 AC06–07 | Chromium、WebKit 各驗 1440 與 390 像素，核對發布版本、供應商及模型，先儲存停用再確認啟用，檢查部分可用及唯讀角色直接預覽 403 | browser.log、retry-ac06.log |
| SP23 AC08–09 | Go、Java、Node.js 各以同一把母案 Key 建兩案。真實 Gateway 各案拒絕 reviewer，writer 合計 6 件、6 次派工、6 張收據。每案領件預留 1、完成歸零，母案計數為零。兩案各收到新心跳，釋放後觀察 12 秒無新增。100 案只開 3、合併更新與遲到回應另由 SDK 測試驗證 | integration.log、wave-b.log、go-sdk.log、java-sdk.log、node-final.log |

### 指令與回歸

依本頁環境設定隔離測試庫與範本。Go 取消 GOROOT，三語整合設定 `CORGI_TEST_LIVE_SDK=1`。瀏覽器使用建置後的管理站、Playwright 與兩套引擎。另以 `CORGI_SUBPROJECT_BROWSER=webkit` 重跑 TestSubprojectBrowserBindings。

- `scripts/flyway.sh migrate`、`scripts/flyway.sh validate` 在空庫完成 18 版，`go test -count=1 -v ./internal/testdb` 通過，見 wave-a.log。沒有回填或升級重播。
- `go test -count=1 -v ./contracts ./examples/embedded` 與補跑 TestEmbeddedGateway 合計 42 項。`python -B -m unittest discover -s contracts -p 'test_*.py'` 19 項，另以 OpenAPIV31SpecValidator 驗兩份文件。首輪註冊契約缺 providerId、modelId，兩份已同步。見 contracts.log、py.log、py-final.log、retry-ac06.log、extras.log。
- `(cd sdks/go && go test -count=1 -race -v ./...)` 67 項，`mvn -o -f sdks/java/pom.xml test` 86 項，變更管理型別後另跑 Go admin 與 Java SubprojectExecutionTest。`npm test --prefix sdks/node` 87 項，`npm test --prefix ui/admin` 133 項，`npm run build --prefix ui` 通過。見 go-admin.log、java-admin.log、ui-tests-final.log、ui-final.log。
- `go test -timeout=35m -count=1 -v ./integration` 首輪 38 通過、1 失敗、13 略過，另有 3 個瀏覽器子案例略過。前後臺測資版本不同步，重新建置後雙引擎通過。AC06 另跑曾收到 400，更新測試節點登錄後通過。以 `bash integration/run.sh A2`、`bash integration/run.sh A4`、管理站路徑及各 GA 瀏覽器旗標補驗。見 supplement.log、governance.log、extras.log。
- GA15 補驗時曾遇測試租約過期，另跑成本警示及瀏覽器子案例通過。integration 最終 52 項通過，沒有未補驗的失敗或略過。
- `go test -timeout=35m -count=1 -v ./internal/gateway` 首輪 377 通過、5 失敗、11 略過，補驗後 393 項通過，無未解失敗或略過。專案邊界案例先前在短租約下失敗，調整測試租約後全套命中通過。瀏覽器重跑改用含 WebKit 的快取，遠端健康測資明示 active，費用測試等供應商收件後才取消，跨實例並行測試維持租約，節點直連備援另跑通過。補設管理站、Playwright 與 `CORGI_TEST_INTEROP=1`，外部互通首次因系統 Python 不信任測試憑證中斷，使用專案 Python 3.13 保留 TLS 驗證後通過。見 gateway.log、browser.log、gateway-retry.log、gateway-extra.log、extras.log。
- 其他 Go 套件以 `go list ./cmd/... ./runtime/... ./internal/... ./examples/... ./integration/...` 排除已獨立執行的四個套件，再跑 `go test -count=1 -p 2 -timeout=20m`，22 個有測試的套件成功。見 other-go.log。未將無測試套件計為案例。

### 放行與下一批

SP21–23、AC06–09 通過。SP31 可從建立者衍生授權、當地身分映射、單案修訂與明拒開始，先定義獨立授權、批查、更名、封存、批次 API 與逐案稽核，再交 SP32 串接後臺和三語。SP3 治理操作、SP4 移轉及 SP6 共用預算尚未開放。此次使用隔離 Gateway、測試節點及可控供應商，未執行實機部署，SP51 負責實機證據，SP41／42 負責實際跨工作區切換與歷史對帳。

## SP3 放行與交接（2026-12-16）

SP31、SP32 通過。程式範圍 `3ae348a..2b4687f`，沿用 HTTP v1、兩份 OpenAPI 3.1.0、握手 1.0 與 Flyway V18。使用隔離的 PostgreSQL 17 空庫、實際 Gateway、測試節點與可控供應商。[整合測試入口](../../../integration/README.md)及[三語範例](../../../examples/subproject/README.md)可重現。

| 驗收 | 操作及結果 |
| --- | --- |
| AC10 | 批查保序、重複值、不可見同形且不增加心跳。驗受限 Key、輪替、關閉建立、撤母後獨立送件、私有需求隔離、明拒與直接路由。Go、Java、Node.js 均跑實際 Gateway |
| AC11 | 更名舊建立重播不覆蓋。兩實例同版更名各得 200、409。並行封存均成功且僅一筆成功稽核。驗母案限制、額度、外部 ID 保留、拒絕新件、已接受任務結算及歷史讀權收回 |
| AC12 | Chromium、WebKit 各跑建立、配給、治理三案。治理覆蓋 1440 與 390 像素、搜尋、選取、進度、部分失敗與重試、鍵盤、重新整理、深連結、唯讀、操作中撤權及回應與 DOM 遮蔽 |
| AC13 | 20 案預覽後撤一案操作權、另一案改版。原確認 18 成功，1 件 project_inaccessible、1 件 revision_conflict。逐案核對版本、配給、啟用及稽核，拒絕列無部分寫入。舊確認不能重用，修復後只重預覽並套用兩案，原 18 案無重複異動 |

### 回歸結果

按測試名稱合併重跑，Go 採頂層案例數，兩個瀏覽器不重複計數。以下最終失敗及略過均為 0。

| 範圍 | 通過 |
| --- | ---: |
| Gateway | 399 |
| Integration | 60 |
| DB 約束 | 4 |
| Go SDK race | 71 |
| Java SDK | 95 |
| Node.js SDK | 94 |
| UI | 137 |
| Go 契約與嵌入範例 | 42 |
| Python 契約 | 21 |

另有 23 個 Go 套件測試通過。Flyway 空庫 migrate、validate 共 18 版，兩份 OpenAPI 完整驗證、UI 正式建置、Gateway 與 integration 的 go vet 均通過。

### 執行與重跑

依專案環境載入測試範本、節點與瀏覽器設定。主套件與雙瀏覽器分開執行，逐案結果以私人紀錄為準。

```sh
go test -count=1 -v ./internal/testdb
go test -count=1 -timeout=35m -v ./internal/gateway
go test -count=1 -v -timeout=35m ./integration -skip '^TestSubprojectBrowser'
(cd sdks/go && go test -race -count=1 -v ./...)
mvn -o -f sdks/java/pom.xml test
npm test --prefix sdks/node
npm test --prefix ui/admin
npm run build --prefix ui
for engine in chromium webkit; do
  CORGI_SUBPROJECT_BROWSER=$engine go test -count=1 -v ./integration -run '^TestSubprojectBrowser(Governance|Bindings)?$'
done
go test -count=1 -v ./contracts ./examples/embedded
uv run --offline --no-project --with openapi-spec-validator --with pyyaml python -B -m unittest discover -v -s contracts -p 'test_*.py'
go vet ./integration ./internal/gateway
```

- SP31 分支整合初期缺共用符號、測試型別不符及路由比對失敗，整合後以明確路由重驗。直接呼叫拒絕改核對 HTTP 404。封存後既有任務曾因租約和發布檢查失敗，修正接受快照的派工與結算，空庫重建後再驗。
- Java 實際呼叫使用正式 ID，初次測試只計 Slug。合併兩種識別後仍嚴格檢查呼叫數與零額外心跳。治理瀏覽器首輪發現撤權回 403，改為同形 404。修正角色測資範圍、鍵盤焦點與換頁時的回應讀取，避免並跑耗盡 DB 連線，逐引擎重驗。
- Gateway 首輪 393 通過，EA7 等待導覽逾時，5 項 Rudy 未設測試旗標而略過。完成 UI 建置、補齊旗標後重跑六項全過。最後再驗 AC10、AC11、AC13、授權、配給及契約，包含新增的並行控制。

**放行至 SP3。** 當時 SP41 可進場。實際跨工作區移轉、歷史對帳與連線切換由 SP41–43 驗證，部署環境驗收由 SP51 負責。未開放跨區移轉或 SP6 共用預算與彙總報表。

## SP4 放行紀錄（2026-12-16）

SP41–43 程式與測試範圍為 45eeca0..4aba893。沿用 HTTP v1、兩份 OpenAPI 3.1.0、握手 1.0 及 Flyway V18。調整 V12、V18 初始結構，以 PostgreSQL 17 空庫 migrate、validate 通過 18 版。未使用升級重播或回填。

| 驗證範圍 | 通過 |
| --- | ---: |
| Gateway | 418 |
| Integration | 69 |
| DB 約束 | 5 |
| Go SDK race | 74 |
| Java SDK | 101 |
| Node.js SDK | 99 |
| UI | 142 |
| Go 契約及嵌入 | 42 |
| Python 契約 | 22 |
| 合計 | 972 |

最終失敗 0、略過 0。Go 按頂層案例去重，分開執行的瀏覽器及修正後重驗只計一次。另有 23 個 Go 套件通過，15 個套件無測試檔，不計入總數。兩份 OpenAPI 完整驗證、Go vet、UI 正式建置通過。Vite 提醒部分分包較大。

### 正式驗收與邊界

- AC14 以 PostgreSQL 實際驗證雙方具名授權、兼任、拒絕、取消、失權、過期重提、決定與封存競態、重送及 Slug 衝突回滾。A1 → B2 → A3 每次僅一個有效區間，正式 ID、外部 ID 及母子關係保留。新持有端必須重配。
- AC15 驗原 Key、受限 Key、獨立來源、同名不同來源、明拒、撤權、輪替，核對舊預覽與批次確認失效。三語各自保留一條原連線，將 A1 實際心跳 HTTP 200 延至 B2 才交付。待配置時拒送，B2 及 A3 重配後各自恢復。304 與亂序回應另由 SDK 可控測試驗證。
- Chromium、WebKit 各驗 1440px、390px，涵蓋來源、目標、兼任、唯讀與無權角色，含鍵盤、重載、深連結、返回、撤權後回應及 DOM、拒絕、取消、接受、重配與移回。離線圖另驗五個階段。
- AC16 以兩個 Gateway 及同一 PostgreSQL 的阻塞關係控制提交順序。送件先時，A1 排隊任務在 B2 新件後完成。移轉先時，舊快照 409 且無副作用。兩種順序各有 4 件、4 次派工、4 次執行嘗試。成功 2 件，失敗與取消各 1 件。A1 扣 1,000、B2 扣 500，兩張收據合計 1,500，母案無額外扣款。重送領件、完成及重試未重扣。移回後歷史外鍵與費用仍正確。
- 費率及歸屬在接受時固定，模型額度沿用領件預留。另以執行中串流驗移轉前後同一筆預留，完成歸零。原主體讀取歷史結果仍需現行讀權，目標不可藉持有權讀舊資料。驗證包含事件、簽名下載、舊對話拒接與撤權後拒讀。

### 重現與首輪差異

依[整合環境](../../../integration/README.md)啟用 CORGI_TEST_LIVE_SDK=1 與瀏覽器。大型套件分開跑，瀏覽器另分引擎執行。保留首次結果，再按名稱合併修正後的案例。

```sh
scripts/flyway.sh migrate
scripts/flyway.sh validate
go test -count=1 -v ./internal/testdb
go test -count=1 -timeout=35m -v ./internal/gateway
go test -count=1 -timeout=35m -v ./integration -skip '^TestSubprojectBrowser'
for browser in chromium webkit; do
  CORGI_SUBPROJECT_BROWSER="$browser" go test -count=1 -timeout=15m -v ./integration -run '^TestSubprojectBrowser' || exit 1
done
(cd sdks/go && go test -race -count=1 -v ./...)
mvn -o -f sdks/java/pom.xml test
npm test --prefix sdks/node
npm test --prefix ui/admin
npm run build --prefix ui
go test -count=1 -v ./contracts ./examples/embedded
python -B -m unittest discover -v -s contracts -p 'test_*.py'
go vet ./...
```

首輪發現共用觸發器引用不存在的欄位、路由佔位與契約不一致、移出後派工、附件與結案重送被拒。修正表別檢查、顯式路由與已接受任務的歷史區間驗證，再以新範本驗收。測試環境另修正節點核准、計量標頭、獨立來源需求、具名目錄與頁面重載。WebKit 首輪驗收期間供應商心跳到期，改由測試供應商續報。兩個 Node.js 流程同時重建 dist 發生檔案衝突，改依序執行三語移轉與治理流程，全部通過。

**放行至 SP4。** 測試使用隔離 Gateway、測試節點與可控供應商。[SP51](kickoff.md) 原訂驗正式部署與實際上游完整情境。未開放 SP6 共用預算與彙總報表。

## SP51 隔離回歸與正式驗收缺口（2026-12-16）

基準 `f92debd`，測試修正 `7f9b1ef`，三語範例整合 `a97ebee`。AC01–16 按頂層名稱去重，Gateway 418、Integration 69、DB 5、Go SDK race 74、Java 101、Node.js 99、UI 142、Go 契約與嵌入範例 42、Python 契約 22，共 972 項通過。另有 23 個 Go 套件、空庫 18 版 migrate 與 validate、雙 OpenAPI、UI 建置、Go vet 通過。Chromium 與 WebKit 各驗 1440、390 像素。

- 首輪缺 A2、A4 子程序、互通與部分 Rudy 旗標，補齊後重跑。WebKit 改用含兩引擎的快取，互通改用能載入測試 CA 的 Python。摘要預覽焦點首輪失敗，獨立重跑兩次通過。
- 歷史附件案例首次結案回 409。對照租約時間，確認發布測資用的 Gateway 缺少 Worker 核准，背景檢查使執行中任務進入 policy_revoked。停止該測資的背景工作，主動在兩個移轉 Gateway 驗證政策，連跑 12 次通過。產品授權與租約設定未變。
- [單案回歸](../../../integration/sp5_sdk_test.go)另列一項。三語各自使用原母案 Key，確認 A1 與 B2 各一件、各一次執行，預留歸零，費用合計 1,500。確認封存後歷史可讀、明拒後拒讀。初次追加的握手斷言誤將原參照等同於固定握手次數，已依 [Node.js 契約](../../../sdks/node/README.md)區分修訂變更時重新握手及歷史查詢。

**當時 SP5 尚未放行，後續決策見下節。** 以上使用隔離庫與測試節點。正式驗收前須核對映像 revision、Flyway 校驗碼與空庫範本，不能只比最高版本。由 SP51 主責在核准的正式入口逐語收集雙端具名身分與撤權、節點心跳、真實供應商、附件、收據、移轉競態與跨範圍拒絕證據。按子案正式 ID、epoch、修訂、任務及稽核 ID 對照派工、執行次數、預留與扣款。實機紀錄僅存私人目錄。待 AC17 通過後再進 SP52。

## SP51、SP52 核心整合（2026-12-17）

依本次重構決策，AC17 以本機隔離環境放行。正式環境將完整重新部署，不沿用舊資料或提供相容層。本次使用測試身分、測試節點及可控供應商，未驗正式目錄、部署映像或實際上游。

- 基準 `7bcb412`。[單案驗收](../../../integration/README.md)以各自空庫執行 Go、Java、Node.js。每語由同一原母案 Key 與參照經歷待配置、只啟用 writer、移轉、待重配、恢復、封存與明拒。兩端管理操作在消費端程序外進行。
- TestSubprojectLiveLifecycle 逐語核對申請及接受稽核、正式子案 ID、配給、epoch、任務與嘗試。A1、B2 各派工及執行一次，各扣 1,000、500，重送結案未重扣，預留歸零。封存後兩筆歷史各回 200，明拒後各回 404。修訂變更時可在原參照重新握手。
- TestSP4RaceAC16、TestSP4HistoryDownload、TestSP4HistoryAC15Access 與 TestSP4HistoryAC16Stream 補驗提交順序、附件、串流及歷史隔離。TestSubprojectBrowser 系列核對雙引擎與寬窄畫面。
- SP51 複驗按頂層名稱去重共 137 項，失敗及略過均為零。SP52 整批回歸另計，不將重複案例相加。私人證據依套件及引擎分檔，保留首次結果及逐案索引。
- [三語範例](../../../examples/subproject/README.md)與[消費端指南](../../guides/consumer-integration.md)使用現行 HTTP v1、握手 1.0、Flyway V18。SDK 呼叫方式、預設值及錯誤處理未變。母子共用預算與跨案報表留待 SP61。
- SP52 首輪 TestPostgresEA6NodeDirectFallback 發生 unsupported_format，獨立重跑十次有四次失敗。Manager 註冊漏送資源能力，首件可能早於心跳回應。修正 `b9f8cf6` 讓首次及重連註冊都攜帶已設定的宣告，維持 Gateway 核准及能力交集檢查。新增註冊測試先重現再通過，備援連跑十二次、Runtime race 及教室範例五項通過。三語消費端 SDK 不參與節點註冊。
- 修正後從空庫重跑，Flyway V1–V18 migrate、validate 通過。Gateway 418、Integration 70、DB 5、Go SDK race 74、Java 101、Node.js 99、UI 142、Go 契約與嵌入範例 42、Python 契約 22，共 973 項，失敗 0、略過 0。另有 23 個 Go 套件、雙 OpenAPI、UI 建置、Go vet 通過。A2、A4 預建子程序，三語範例與 SDK 依序執行。Chromium、WebKit 均通過 1440 與 390 像素。

## SP61 共用預算與彙總（2026-12-17）

SP5 的 `bc76399` 推送確認後，從該版開發 SP6。QA `f775ed5`、帳務 `7ebc280`、工作台 `276e1be`、三語 `4234c49`，PM 整合至 `99410cc`。使用[本機隔離環境與重現指令](../../../integration/README.md)，以本版 V18 從空庫建立範本。未操作正式環境。

### AC18 證據索引

- TestSP6AC18LastSlot 設母池 10,000、子限 3,000／5,000／5,000。已有 8,000 結算及 1,000 預留，以資料庫鎖等待核對兩名競爭者到齊。兩筆各 1,000 僅一筆成功，另一筆 409，重送仍為原任務。最後 10 筆任務，8 筆收費，預留 2,000。
- TestSP6AC18ParentOwnTask、LayersAndShadow、Currency 驗證母案自身與子案競爭、Workspace／Key／子案限制、日月、失敗取消與重送。hard 超限與異幣在原生及 A2A 拒絕，副作用計數不變。shadow 超限仍能結案。TestTaskBudget 系列補驗缺價、候補、遠端未結與首次新增異幣設定的競爭。
- TestSP6AC18Transfer 在來源 Key 限額 1,499 時拒絕 B2，調高後 B2 先結 500，A1 晚結 1,000。原區與目標區分別只見當地用量，母池及來源譜系各呈現 1,500，實際僅兩筆扣款。TestSP6AC18LateReceipt 跨日及跨月重送收據仍歸原期。
- TestSP6BudgetAdmin、TestSP6AC18Permissions 核對稽核、版本、明細與彙總授權。TestSubprojectBrowserBudgets 以隔離 Gateway 的具名會話讀取預留、設定母池、拒絕下一件並檢查唯讀者畫面。固定回應腳本僅補驗草稿與版本衝突。
- [費用契約](../../../contracts/http-v1.md#任務成功費預算與彙總)只涵蓋固定任務成功費。警示隨查詢顯示，歷史用量採現行門檻比對，不換匯，不跨層加總。

### 首輪差異與複驗

跨月測試首次缺少第二個 Gateway 啟動設定，補足後又因時鐘前進超過供應商心跳期限而回 stale_lease。沿用已核准主機與供應商，在第二個時鐘下續心跳並驗證 Worker 租約。新增 A2A 斷言時，母案已有排隊任務，先觸發 400。調整為先測零額度拒絕，再提高上限送母案自身任務。跨期與兩種 A2A 案例各連跑兩次，七項整合案例再次合跑通過。保留首次紀錄與逐案重跑索引。

### 整批結果

Flyway V1–V18 空庫 migrate、validate 通過。Gateway 422、Integration 78、DB 約束 5、Go SDK race 76、Java 103、Node.js 101、UI 145、Go 契約與嵌入範例 42、Python 契約 22。依頂層測試名稱去重共 994 項，最終失敗 0、略過 0。另有 23 個 Go 套件、雙 OpenAPI、UI 建置、Go vet 通過。A2、A4 預建子程序後併入整合套件。Chromium、WebKit 均驗證 1440 與 390 像素。AC01–17 回歸與 AC18 通過，計畫至此完成。

## SP6 放行後的下游交付檢查（2026-12-17）

從 `9e74905` 核對[部署](../../../deploy/README.md)、[消費端改接](../../guides/subproject-consumer.md)及[套件驗證](../../../integration/README.md#下游套件與實驗環境交接)。修正預算主體 ID、金額上限與異動原因的三語驗證。Node.js 跨工作樹建置改為由同一契約目錄取得 Manifest schema 與兩份 OpenAPI。

- PostgreSQL 17 新庫 V1–V18 migrate、validate 成功。必要物件檢查在新庫回零列，在未套用遷移的空庫找出 11 個缺項。Gateway 與節點建置、管理台建置與首頁、健康檢查通過。首次探測早於監聽，重試後正常。
- 三語套件以獨立消費端驗證 Go 匯入、Java JAR 與內含 schema、npm 安裝及 ESM／CommonJS 執行與型別解析。Go SDK race 76、Java 103、Node.js 101、整合 11、Gateway 預算 4、Go 契約與嵌入範例 42、Python 契約 25，共 362 項。嵌入範例首輪缺測試庫設定而略過，補載後重跑通過。最終失敗與略過均為零。雙 OpenAPI、Go vet 及 Node.js typecheck 通過。
- 上述為本次針對性複驗，與前次完整回歸分開計算。未部署實驗環境，未驗外部專案的實際業務流程。

## SP7 執行面驗收（2026-12-18）

程式基準 `8f5c2d8619e21c350531c4c31f440d69b64740cf`。隔離 PostgreSQL 16.16（pgvector）以 Flyway 13.13.0 從空庫 migrate、validate V1–18，含修訂後的 V11。AC01–18 回歸及 AC19–24 通過。原始紀錄保存在 Git 忽略的私人驗收目錄。

| 案例 | 驗證結果 |
| --- | --- |
| AC19 | TestSP7AliasTaskAccess 以 writer 發布成 alternate，依需求名重讀終態與輸出。同一 Client 換 Key 無法讀取。 |
| AC20 | TestSP7RestartAC20 讓 Go、Java、Node.js 在任務完成後各開新程序查詢、驗回條並取消排隊任務。TestSP7TaskActionBoundaries 分驗唯讀、僅取消及拒絕越權。子案無母案租約、核銷、註冊或工作流權限。 |
| AC21 | TestSP72ConsumerTools 驗宣告、錯誤回填、串流及 GET、兩輪回填與重試冪等，另驗保留期限後清除。 |
| AC22 | TestSP73Receipt、TestSP73ChildReceipt 驗受管成功任務的執行證據、欄位竄改及到期拒絕。每次簽發新 receiptId，期限固定從完成起算 24 小時，摘要取 answer 原始位元組。 |
| AC23 | TestSP74SkillEvidence、TestSP74ChildResources 比對已載入版本與摘要。TestAgentResourcePackageValidation 驗路徑越界及大小限制。 |
| AC24 | TestSP75RegistrationKey、TestRegistrationPartialActivation、TestSubprojectAC08Availability 驗握手、逐項啟用及撤權。TestSP75WorkerSkill 以實際 worker-mcp 與受控測試主機比對 SKILL.md、references/style.md 和 loaded 事件摘要，重讀結果並驗回條。另核對 AC18 預算錯誤與 traceId。 |

沿用 SP6 統計口徑，依套件及案例去重共 1,022 案通過。Gateway 424、Integration 86、DB 5、Go SDK race 77、Java 105、Node.js 109、管理前台 145、Go 契約 38 與嵌入範例 4、Python 29。另通過 runtime 33 案、其他 Go 套件 86 案、雙 OpenAPI 3.1、go vet、前台建置（有分包大小警告）及 Chromium／WebKit 寬窄畫面。工具為 Go 1.27.5、Java 21.0.9、Maven 3.9.16、Node.js 22.24.0、Python 3.13.15。

### 首輪問題與補驗

- Gateway 互通測試首次以系統 Python 3.9 驗測試 CA 失敗。切換 Python 3.13.15 並指定測試 CA 後，managed-echo、go-echo、python-echo 各 15 次通過。
- 路由整合前契約比對失敗，資源查詢回 404，未指定 Worker 執行檔時略過實機程序案例。整合後契約通過，重建 worker-mcp 並設定 CORGI_INTEGRATION_WORKER_MCP、CORGI_TEST_LIVE_SDK=1，八項 SP7 整合案例全過。依最終 Go 測試清單逐案比對 Gateway、Integration 通過紀錄，重跑不重計。
- go vet 首次掃到暫用 Go overlay，將暫存檔改為底線開頭後重跑通過。
- 額外略過四案未計入通過數。TestManagerHost、TestHostProcess 是子程序入口，TestRealHostThreeTasks、TestRealHostManagerCrossGroup 需選用外部 Claude Code。未執行實際部署與 Whippet T05、T14、T15，另見[升級說明](sp7-downstream.md)。
