# Corgi 消費端 CLI

從儲存庫根目錄建置，使用根模組指定的 Go 工具鏈及本地 [Go SDK](../../sdks/go/README.md)。以下離線範例可直接執行。

```sh
unset GOROOT
go build -o ./corgi ./cmd/corgi
./corgi manifest validate --file cmd/corgi/corgi.yaml --json
go test -race ./cmd/corgi
```

未指定 `--file` 時讀取目前目錄的 `corgi.yaml`。[範例](corgi.yaml)宣告必要的 invoice-reader 和選用的 invoice-writer。含 Skill 正文的範例見 [first.yaml](../../integration/testdata/consumer-registration/first.yaml)。Manifest 與相對路徑規則見[設定指南](../../docs/guides/consumer-registration.md)。

## CI 送件

由 CI 機密管理服務注入 HTTPS 端點 `CORGI_ENDPOINT` 與註冊用 `CORGI_API_KEY`，關閉命令追蹤。CLI 拒絕命令列的端點與憑證。validate 不需連線，plan 只送索引和需求。確認比對結果後再執行 register。申請 Agent 需要 requestAgent，補送 Skill 或 Harness 分別需要 registerSkill 或 registerHarness。

```sh
cd cmd/corgi
../../corgi manifest validate
../../corgi manifest plan --json
../../corgi manifest register --json
```

只有 register 可寫入申請。它重新比對後只補缺少的正文，201 與冪等 200 都列出 registrationId。受理待審時結束碼為 0。中斷不會撤回伺服器已受理的申請。

## 正式環境查詢

改由機密管理服務提供同一 Access Client 的執行 Key。下列指令沿用範例目錄，預設採 verify-only。可明示 `--verify-only` 防止誤用 register，兩者並用會在連線前回 2。

```sh
../../corgi manifest status --verify-only --json
../../corgi agent list
../../corgi agent status invoice-reader
../../corgi agent wait invoice-reader --timeout 60s --json
../../corgi agent wait invoice-reader --ready --timeout 2m
```

- plan 完成比對就回 0。status 依目前清單檢查必要 Agent 是否已啟用，保留選用項目的結果。資源的 missing 和 present 只代表握手是否列為缺件。逐項審核結果以 register 回應為準。
- list 只探索該專案授權的配給，需要 discover，空清單成功。status 和 wait 依清單內的名稱精查，不要求 discover。
- agent status 分開列出 enabled、online、available、ready。wait 預設等到可送件，加 `--ready` 等到可立即執行。等待上限預設 60 秒，接受正值 Go duration。逾時保留最後狀態，Ctrl-C 或 SIGTERM 取消請求和背景心跳。

## 自動化輸出

文字模式按清單順序列出名稱、狀態及可見原因。加 `--json` 後 stdout 只有一行 UTF-8 JSON，診斷送至 stderr。固定欄位為 command、ok、code、items，可另含 registrationId、traceId、retryAfter（秒）。例如等待逾時會輸出

```json
{"command":"agent wait","ok":false,"code":"timeout","items":[{"name":"invoice-reader","status":"pending_review","kind":"agent"}]}
```

| 結束碼 | 意義 |
| --- | --- |
| 0 | 命令成功 |
| 2 | 用法或設定錯誤 |
| 3 | 身分或授權失敗 |
| 4 | 尚未啟用、暫不可用或等待逾時 |
| 5 | 拒絕、撤銷或版本衝突 |
| 6 | 限流、傳輸或回應錯誤 |
| 130 | 使用者中斷 |

整體錯誤優先。部分成功時保留逐項結果，依必要項目的 3、5、6、4 順序決定結束碼。完整定義見 [CLI 契約](../../docs/requirements/consumer-registration/sdk.md#cli-契約)。
