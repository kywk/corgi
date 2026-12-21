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
