# 三語 SDK 心跳與配給匯出整合測試

在儲存庫根目錄注入隔離 PostgreSQL 的 `GATEWAY_TEST_DATABASE_URL` 後執行下列指令。沿用[整合測試](../README.md)的 Flyway 空庫範本與測試庫權限，另需 Go 專案工具鏈、JDK 17 以上（含 keytool）、Maven、Node.js 20 以上及 npm。

```sh
./integration/sdk_availability/run.sh
```

CI 保留 `at41` 標籤、`TestWorkbenchAvailability`、`TestAT24InvokeWithoutDiscover` 和 `TestSDKAvailability/{go,java,node}`。腳本從目前簽出的 SDK 和契約在暫存目錄建置，結束後清除。只驗證註冊、審核、版本隔離與原生送件時可單獨執行下列測試。

```sh
env -u GOROOT go test -tags at41 -count=1 ./integration -run '^TestSDKAvailabilityReview$'
```

預設入口另跑 `TestSDKRequirementTask`。這個一般專案案例另授 cancel，將 writer 配給 reporting，從原生串流取得任務，領件後取消兩次，回收後再取消一次。核對任務、派工、預留與扣款數，並驗證已完成任務的輸出與終態。可用 `go test -tags at41 -count=1 ./integration -run '^TestSDKRequirementTask$'` 單獨驗證。

只驗證 AC02 與 AC18 的 Context 隔離時，執行 `./integration/sdk_availability/run.sh export`。這會建置相同的三語 Probe，只跑 `TestSDKAvailabilityExport/{go,java,node}`。預設入口也包含此測試。

每種語言獨立建庫。管理端核發限單一發布目標的 Key，授予 requestAgent、invoke 和 read。具名 LDAP 審核者逐批預覽候選、試跑並用通過的證據核准啟用。測試 Worker 透過節點 API 登錄、領件及回報完成，無須外部推論。

SDK 透過標準輸入取得 Key，信任測試用 TLS 憑證，使用 Manifest 和 verify-only。每個程序只握手一次。背景心跳以單次 POST availability/query 精查完整需求集。測試核對需求摘要、四維狀態、原生送件次數及資料庫中的任務配給版本與 Manifest 摘要。

| 案例 | 斷言 |
| --- | --- |
| AC02 | 具名管理者啟用後匯出 Consumer Manifest。同 Client 的 invoke、read Key 載入原檔，握手不帶正文、不送申請，兩筆任務各命中指定配給與匯出摘要。另一 Client 使用同檔須收到 access_client_mismatch，SDK 阻擋送件，直接送件回 404，任務數不變。 |
| AC03 | 四項需求先配三項，待審項在本機阻擋。核准第四項後，同一程序靠背景心跳更新並成功送件。 |
| AC06 | 同名需求變更 required，兩程序共用 Key。新版待審時舊版仍可送件，核准後各用固定版。獨立測試另驗混用 Manifest 與配給版本回 409。 |
| AC08 部分 | Worker 唯一名額忙碌時，require-online 與 allow-queue 配給均在線、可送件且無法立即執行。實際排隊並完成任務後驗證恢復。 |
| AC09 部分 | 中斷舊版程序的心跳連線，保留有效證據。驗證 Degraded、重新連線、恢復事件及業務零重送。 |
| AC18 部分 | 使用原申請檔分別驗證兩個 Binding 可送件，再用新訊息跨 Binding 沿用 Context。Go、Java 收到 409，Node.js 在本機拒絕後另以原生 HTTP 驗證 409，任務數不變。 |

此入口未涵蓋離線、滿佇列、Group 混合成員、精確時間邊界、證據提前過期、GET 304 或遲到回應。完整驗收依[註冊驗收表](../../docs/requirements/consumer-registration/acceptance.md)另行核對。
