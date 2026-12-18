# Java 子專案範例

需要 JDK 17 以上、Maven，以及具有母案 `discover` 的 Workspace API Key。請管理員先為來源 Access Client 開放母案建立權。由宿主環境注入 `CORGI_API_KEY`，從專案根目錄執行以下命令。測試時可用 localhost、127.0.0.1 或 [::1] 的 HTTP 端點。

```bash
export CORGI_ENDPOINT=https://gateway.example.invalid
export CORGI_PARENT=testing
export CORGI_EXTERNAL_ID=WS-001
bash examples/subproject/java/run.sh
```

範例會實際建立「結帳流程測試」，以同一冪等鍵重送，再用外部 ID 精確查詢及正式 ID 讀取詳情。四次結果須為同一子案且狀態為 `PENDING_CONFIGURATION`，成功只輸出子案 ID。請使用未占用的外部 ID 或同名待配置案。每次啟動會產生新的冪等鍵，既有同名可見案會沿用。預設模式不送件。兩種模式均不記錄 Key，也不刪除子案。

## 雙案部分啟用與送件

整合測試設定 `CORGI_SP2_LIVE=1`，其餘變數與執行指令相同。母案須已核准 writer 和 reviewer，Key 另需 invoke。請預留兩個新案名額，外部 ID 最長 126 個字元，第二案會加上 `-B`。此模式會建立兩案並實際送件。

1. 程式輸出 `SP2_CREATED <A正式ID> <B正式ID>`。此時沒有子案心跳。由管理員為兩案各配置並啟用支援 `{"note_id":"welcome"}` 的當地 writer，保留 reviewer 未配給，準備好執行節點後在標準輸入送出 `ENABLED`。
2. 程式以同一 Client 核對兩案皆為 `PARTIALLY_AVAILABLE`，確認 reviewer 遭 `agent_not_configured` 阻擋，再各送一筆 writer，輸出 `SP2_SENT <A任務ID> <B任務ID>`。任務 ID 代表已受理。確認兩案都有背景心跳後輸入 `CLOSE`。
3. 收到 `SP2_CLOSED` 後，程序繼續等待。確認子案心跳停止後輸入 `EXIT`。各指令均須獨立一行。

更多用法見 [Java SDK](../../../sdks/java/README.md)。

## SP3 批查、授權與批次啟用

此模式會修改兩個測試子案並**不可逆地封存 A**。沿用上方指令與環境變數，設定 `CORGI_SP3_LIVE=1`。先在母案 `testing` 準備外部 ID 為 `CORGI_EXTERNAL_ID` 與其後加 `-B` 的兩個待配置案，修訂均為 1，使用建立者的 Key。保留 `missing` 為查無結果的 ID。

- 由宿主注入 `CORGI_ADMIN_ENDPOINT`、`CORGI_ADMIN_TOKEN`、`CORGI_WORKSPACE`。獨立的管理 Client 使用 Bearer provider，管理員需有授權管理與配給權限。僅允許 loopback 測試使用明文 HTTP。
- `CORGI_PUBLICATION_A`、`CORGI_PUBLICATION_B` 指定兩案各自的 writer 發布 ID，`CORGI_REVISION_A`、`CORGI_REVISION_B` 填對應發布修訂。
- 程式批查 A、missing、B、A，為 A 的衍生授權開啟更名與封存，再將 A 改為 Reviewed。接著預覽並啟用兩案的 writer，以修訂 3 封存 A，再次批查確認 B 未封存。

此模式優先於 SP2，僅在啟動時握手母案，不建立子案連線、不排程背景心跳、不送件。成功輸出一行 `SP3_OK <A正式ID> <B正式ID>`，失敗以非零狀態結束。重跑前請準備新的一對測試子案。

## SP4 跨工作區往返

設定 `CORGI_SP4_LIVE=1`，沿用開頭的執行指令。此模式優先於 SP2、SP3，使用既有的外部 ID 和原母案 Key，須具備 discover 與 invoke。無須建立權或管理員憑證。起始子案在 A 已部分啟用，writer 支援 SP2 的輸入。全程共用一條子案連線，實際送出三筆新任務。管理動作由外部控制，每個指令獨立一行。

| 外部操作與標準輸入 | 程式驗證與標準輸出 |
| --- | --- |
| 啟動 | 查狀態、送 writer，輸出 `SP4_A1 <childId> <taskId>` |
| A 提出移轉，輸入 `PENDING` | 確認 writer 仍可用，輸出 `SP4_PENDING` |
| B 接受，輸入 `B2` | 確認待配置、writer 拒送，輸出 `SP4_B2` |
| B 重新配給並啟用 writer，輸入 `ENABLE` | 確認可用並送件，輸出 `SP4_SENT <taskId>` |
| 移回 A 生效，輸入 `A3` | 再驗待配置與拒送，輸出 `SP4_A3` |
| A 重新配給並啟用 writer，輸入 `ENABLE` | 確認可用並送件，輸出 `SP4_RETURN <taskId>` |
| 輸入 `CLOSE` | 釋放連線，輸出 `SP4_CLOSED` 後退出 |

## SP5 單案移轉、封存與撤權（AC17）

沿用開頭的四個環境變數，指定未使用的外部 ID。原母案 Key 須有 discover、invoke 與任務讀權，來源 Access Client 須有建立權，母案已核准 writer 與 reviewer。兩端的 writer 都要能處理 `{"note_id":"welcome"}`。此模式優先於 SP2–SP4，會建立一案並實際送出兩筆任務。**封存不可逆**，重跑請換新外部 ID。

```bash
CORGI_SP5_LIVE=1 bash examples/subproject/java/run.sh
```

全程保留同一程序、母案 Key 與子案連線。管理員另用具名會話操作，不需將管理憑證交給範例。每次看到標準輸出後，完成對應操作，再從標準輸入送出一行指令。

| 標準輸出 | 已驗證 | 接下來的管理操作與標準輸入 |
| --- | --- | --- |
| `SP5_CREATED <id>` | 子案待配置，writer 在本機拒送 | A 配給並啟用 writer，保留 reviewer 未配置，輸入 `ENABLED` |
| `SP5_A1 <taskId>` | 部分可用，reviewer 在本機拒送，writer 已受理 | 確認 A1 執行成功，A 提出移轉、B 接受，輸入 `MOVED` |
| `SP5_PENDING` | 同一子案回到待配置，writer 在本機拒送 | B 重新配給並啟用 writer，輸入 `RECONFIGURED` |
| `SP5_B2 <taskId>` | 原連線恢復送件，取得另一個任務 ID | 確認 B2 執行成功，B 封存子案並保留讀權，輸入 `ARCHIVED` |
| `SP5_ARCHIVED` | 已封存，writer 拒送，A1、B2 歷史各自回傳原任務 ID | 撤銷該身分的子案讀權，保持 Key 有效，輸入 `REVOKED` |
| `SP5_OK` | 兩筆歷史都回 HTTP 404，已釋放連線 | 程序結束 |

封存後由母案查詳情，使原子案連線停止送件。歷史查詢使用 SDK 的 A2A 介面，以相同端點、Key 和子案正式 ID 讀取 writer 任務，無須再次握手。指令不符、輸入中斷或驗證失敗時，程序以非零狀態結束，標準錯誤只回報 `SP5 check failed`。

## SP7 在新程序讀回並取消任務

先由另一個程序以同一主體在既有子案的 writer 送兩筆任務。第一筆須已完成，回傳資料的 `summary` 是 `fixture result` 且回條仍有效。第二筆須留在 queued。沿用上方四個環境變數，Key 另需 read 與 cancel，無須建立權。以下命令會實際取消第二筆任務。

```bash
CORGI_SP7_TASK_ID="$completed_id" CORGI_SP7_CANCEL_ID="$queued_id" bash examples/subproject/java/run.sh
```

新 JVM 只開啟既有子案，依需求名與任務 ID 查詢第一筆、比對輸出並向 Gateway 查核回條。通過後才取消第二筆並確認狀態為 canceled。成功只輸出 `SP7_OK`。執行其他模式前請清除這兩個變數。
