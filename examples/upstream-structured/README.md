# 單件 Outbound 宿主

宿主透過本機 `corgi-bridge mcp` 領一件工作。每次使用獨立的帳號範圍、暫存目錄及程序，退出後由監督程序回收整個程序樹與目錄。未通過隔離驗證前不得重用程序。

兩種入口均須在 PATH 提供同版 Bridge，透過秘密管理服務注入 CORGI_AGENT_TOKEN，以 CORGI_GATEWAY_URL 指向受信任的 HTTPS Gateway。Bridge 子程序只取得 PATH 與其專用憑證。不要輸出環境或將憑證寫入名片、參數或模型上下文。使用受控目錄及唯讀已核准的版本。單槽位只約束本執行者，專案政策仍由伺服器執行。

## 固定分類

`python3 -B worker.py` 使用 topic-v1，一次接收一個文字 Part。宿主直接呼叫 MODEL_ENDPOINT 指定的相容 Chat Completions HTTPS 端點，使用 MODEL_KEY。MODEL_VERSION 指定回覆中需精確匹配的版本，不用浮動別名。依已驗證的部署能力設定 MODEL_OUTPUT 為 schema 或 text。前者送出原生 JSON Schema，後者只用文字指令。兩者都拒絕額外欄位、重複鍵、工具呼叫、拒答、截斷與版本失配。執行時不自動改模式重試。Gateway 掛載的 Skill 與 Harness 依序接在固定指令之後，一併計入請求上限。

REQUEST_BYTES 預設 16384，上限 32768，計入序列化的指令、Schema 和使用者輸入。這是位元組上限。stderr 只記版本、模式、請求大小、外呼時間與可取得的 Token 數。缺值為 null。外呼時間包含傳輸，不可直接視為供應商推論時間。

## 產品入口

`python3 -B dispatch.py` 另需 AGENT_CARD、HOST_MODULE、EXPECTED_WORKSPACE_ID、EXPECTED_PROJECT_ID、EXPECTED_AGENT_ID、EXPECTED_ALIAS。使用獨立 Outbound Worker 名片。HOST_MODULE 只接受部署端核准的絕對 Python 檔案路徑，載入前先隔離 Bridge 憑證。包版本與模型路由由部署固定，使用前安裝各包相依套件。

領件後逐一比對四個範圍欄位，通過後才把資料交給 `outbound(task, running)`。`task["resources"]` 是 Gateway 掛載的 Skill 與 Harness，由宿主決定如何套用。CP 使用 cowyao/agent/opencode/host.py，Laddi 使用 agent/host/worker.py。running 透過同代次進度回報核對工作。宿主回傳 JSON 物件，例外只交付固定失敗碼。失去回應時不重送終態。驗證流程見[跨產品測試](../../integration/performance/README.md)。
