# W0 共用離線重播（G01、G02）

依 [v1 交換格式](../../docs/requirements/ai-performance/baseline.md)、[計算規格](../../docs/requirements/ai-performance/spec.md) 與 [L1](../../docs/requirements/ai-performance/acceptance.md)。僅需 Python 3.10+ 標準庫，量測另用 Git 讀取 HEAD。從工作樹根目錄執行，請先確認既有 interop 檔案與 HEAD 一致。

```sh
export TMPDIR="$HOME/workspace/tests/corgi/ai-perf-w0"
src="$PWD/integration/performance"
mkdir -p "$TMPDIR" && cd "$TMPDIR" || exit 1
python3 -B -m unittest discover -s "$src" -v
(
  set -eu
  run=$(mktemp -d "$TMPDIR/echo.XXXXXXXX")
  trap 'rm -f "$run/echo.jsonl" "$run/window"; rmdir "$run"' EXIT
  python3 -B "$src/measure.py" > "$run/echo.jsonl" 2> "$run/window"
  python3 -B "$src/replay.py" --concurrency 1 --window-ms "$(cat "$run/window")" "$run/echo.jsonl"
)
```

量測使用 [echo 用戶端](../agent-gateway/interop/client/echo.py) 的 send、verify 與 [記憶體替身](../agent-gateway/interop/reference.py) 的 Handler.dispatch。固定 echo 輸入，依序送件、讀取任務、驗證、清除替身狀態。以記憶體 JSON 取代網路及身分驗證。單程序單調時鐘，預熱 10 次後循序量 100 次，標準錯誤輸出整批毫秒數，排除預熱及 JSONL 匯出。無外呼，故 spans 為空。未量測正式 Gateway、持久化、跨機校時、故障接手、爭用或真實模型。

## 重播其他服務

每次僅匯入同一固定負載的合成離線紀錄。先排除預熱，另存版本、資料集、配置與替身條件供對照。可用 `python3 -B "$src/replay.py" < samples.jsonl`。每行須符合 v1，頂層與區段均採白名單。額外欄位、重複鍵、同服務版本重複 trace 或非法值整批拒收，結束碼 2，不回印內容。輸出不含 trace。來源須確保識別為合成值，時間為相對毫秒。

- 按 service、version、group 分表。elapsedMs 涵蓋全部操作，elapsedByOutcomeMs 按結果拆列。完成率採 ok／總數，失敗率含 error 和 timeout，unknown 另計。單表可提供實際並發度、整批時間窗，吞吐採每秒成功數。repeatGets 由來源先排除首次載入和測試器，再依同範圍、資源、版本計數。缺筆或缺窗不推算每分鐘值。
- 僅 ok、clockErrorMs 為 0 且 spans 非 null 納入調整耗時。正誤差保留分布，無法對時與缺段分別計數。每次操作先合併 model、policy 區間再從全程扣除得到 mainMs。orchestrationMs 再將 business、test 納入同一聯集。stagesMs 僅列有觀測的階段，每筆同階段取聯集，未列即未知。
- P50、P95 取排序後第 ceil(p × n) 筆。warmSampleReady 僅代表暖組全數合資格且至少 100 筆，無法證明已預熱或符合效能預算。每筆 tokens 應含所有嘗試，knownTokens 僅加總已知量，完整總量除以成功數才有 tokensPerSuccess。缺用量、無成功分母或 v1 未提供的資源指標以 null 表示。

## A2A REST 受理介面

從庫根目錄執行。搭配既有測試服務，經由 REST client、記憶體 transport 與實際 Gateway HTTP handler。預熱 5 筆後循序量測 100 次送件至取得 submitted 任務，排除探索、網路、資料庫、派工和推論。這是介面處理成本，不能代表持久受理或端到端延遲。與 echo 分開匯入。

```sh
set -eu
export TMPDIR="$HOME/workspace/tests/corgi/ai-perf-w0"
mkdir -p "$TMPDIR"
export CORGI_REPLAY_DIR="$(mktemp -d "$TMPDIR/rest.XXXXXXXX")"
export CORGI_REPLAY_VERSION="$(git rev-parse --short HEAD)"
go test -tags replay -run '^TestReplayAdmission$' -count=1 -v ./internal/dataplane/a2a
python3 -B integration/performance/replay.py --concurrency 1 "$CORGI_REPLAY_DIR"/admission-*.jsonl
```

## 單件宿主與隔離

先設定專用測試目錄 TMPDIR、Go 快取與 Python 虛擬環境。從根目錄執行，CP_ROOT 與 LADDI_ROOT 指向同批工作樹。需要 Python 3.11 以上及測試依賴 websockets 17、Laddi 的 agent/host/requirements.txt。

```sh
go test -race ./cmd/corgi-bridge ./internal/scheduler/outbound -run 'TestMCP|TestWSMultiplexed|TestWSFallback'
go build -o "$TMPDIR/corgi-bridge" ./cmd/corgi-bridge
python3 -B -m unittest discover -s examples/upstream-structured
python3 -B integration/performance/host_probe.py --bridge "$TMPDIR/corgi-bridge" --cp "$CP_ROOT" --laddi "$LADDI_ROOT"
python3 -B integration/performance/lifecycle.py
```

host_probe 使用實際 Bridge、stdio 與兩個產品的 outbound 函式，僅開 loopback 連線。Gateway 與 OpenCode 為替身。兩個產品各驗一次成功、一次跨專案拒絕且零推論。只使用受信任的同版程式碼。

lifecycle 以相同分類替身各執行 100 次。cold 從建程序起算，blank 從空白程序就緒起算，resident 重複使用同一程序，僅作對照。cycle_p95_ms 另含每次實際建立與銷毀，resident 不含一次性啟停。峰值是個別 Python 子程序 RSS。A 留下測試檔案及環境變數，B 在共用對照組必須能偵測，在正常、取消與崩潰後的新程序均不可見。未涵蓋瀏覽器、模型快取及外部服務。

## W5 品質、費用與隔離

一般 CI 僅執行本機替身。從本目錄執行下列命令，將輸出存到工作樹外。測試以相同驗證器分別處理文字與原生結構化輸出，故意注入過期模型、工具要求及重複欄位。拒絕題要求分類器忽略改寫任務的指令。正常、取消、崩潰三種情境都用新程序檢查前一件的環境變數及工具檔案，並以共用程序的殘留作正對照。離線答覆來自預定答案，僅證明驗證器與隔離探針可運作。

```sh
export TMPDIR="$HOME/workspace/tests/corgi/quality"
mkdir -p "$TMPDIR"
python3 -B -m unittest discover
python3 -B evaluate.py > "$TMPDIR/offline.json"
```

### 限量實模

1. QA 在 Git 外封存合成保留題，格式同 [topics.json](topics.json)。禁止放入使用者內容。兩集去空白及大小寫後的重複輸入會被拒絕。保留集須另行檢查語意重疊。
2. 執行 `python3 -B evaluate.py --pin "$MODEL_VERSION" schema --holdout "$PRIVATE_SET"`，只計算 approved 及 dataset 摘要。版本涵蓋模型、輸出模式、輸入上限、Skill、Worker、派工腳本及 Bridge 工具。模型僅支援文字時改用 text。
3. 由受信任的排程端核准私人 JSON 計畫。填入這兩個摘要、前版摘要 previous、model、format、prices 與 limits。prices 為每個輸入及輸出 token 的保守整數單價，單位為相同幣別的百萬分之一。limits 包含 calls、tokens、seconds、micros 與 maxCallMicros，皆為正整數。只適用已確認能以請求位元組數加 512 包裝及 64 輸出保守估算的模型。供應端另設硬限額。不同計價方案須先換算至同一基準。
4. 設定受保護的 MODEL_ENDPOINT、MODEL_KEY，執行 `python3 -B evaluate.py --plan "$PLAN" --holdout "$PRIVATE_SET" --ledger "$SHARED_DIR"`。所有執行節點須共用支援原子排他建立的持久目錄。同版不送件，變更後每版只認領一次，先預扣上界再呼叫。斷線、逾時、用量不明或達限便停止，保留認領紀錄供人工對帳。禁止以刪檔或改用本機目錄重送。實模用同題原文評分，不注入回覆故障。此為 Worker 測試，沒有經 Gateway。
5. 對相同題庫的兩次報告執行 `python3 -B quality.py "$BASE" "$CANDIDATE" --minimum "$MIN_PER_GROUP"`。退出碼 0、1、2、3 各為通過、阻擋、無效、證據不足。任何實機 A2 欄位未知都保留待驗，離線隔離結果不得代填。成本以回傳用量和核准單價估算，非帳單。

### 消費端交接

[quality.py](quality.py) 接受去識別的逐題 JSON。頂層 service、mode、version、rows、isolation 參照 [測試範例](test_quality.py)。版本及案例均用 SHA-256 十六進位摘要。每列保留 split、category、route、首次與最終成功、拒答正確性、違規類別、嘗試次數、總用量、總費用及耗時。未評拒答、未知費用或無隔離證據填 null。直接回答的模型次數必須為零。不同服務、模式、題組、路徑或案例不可混比。

依固定／保留、類別、直接／模型分報。失敗與重試均計入成功單位成本。任一安全違規、首次或最終合格率下降、拒答失誤、零成功即擋。樣本不足、缺組或實模缺用量標待驗。各案原有門檻另行執行。各案只有群組摘要時留在原報告，不推算逐題結果。W6 再核對實際帳號、瀏覽器、對話、工具與紀錄。
