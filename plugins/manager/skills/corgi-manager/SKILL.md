---
name: corgi-manager
description: 配置 Corgi AI Manager，確認模型清冊、Worker 並行上限與連線授權，啟動並驗證 MCP 模型供應服務。
---

1. 詢問 Gateway 管理網址、Provider ID、Gateway 能連到的 Manager HTTPS /mcp 網址、反向代理及本機監聽位址。確認模型上游為支援非串流 Chat Completions 的完整 URL。向部署者取得環境變數名稱，由部署者在服務環境注入密鑰。跨主機連線使用 TLS。
2. 請使用者逐一勾選允許 Corgi 使用的精確模型 ID，指定可授權的 Workspace 及正整數 Worker 並行上限。解釋每個 Worker 名額代表本服務執行中的一次推論，多個模型共用上限。每個核准池只啟動一個 Manager 程序。上游服務可能另行收費。
3. 回述端點、模型、範圍、並行量、清冊 revision 與啟動位置，取得使用者明確同意後才寫入配置或啟用。變更授權時重新確認，清冊變更遞增 revision。尚未回答的欄位保持待定。
4. 依下列結構產生部署專用 JSON，數值使用同意結果。設定 CORGI_MANAGER_TOKEN 作為 Gateway 連入的專用密鑰，upstream_token_env 指向上游憑證。從本 Skill 目錄先執行 `python3 scripts/manager.py --check-config /絕對路徑/manager.json`，再執行 `python3 scripts/manager.py /絕對路徑/manager.json`。服務只使用 Python 3 標準函式庫，也可由服務管理器直接啟動，確認反向代理轉到 /mcp。
   
   ```json
   {"manager_id":"example","revision":1,"listen":"127.0.0.1","port":8765,"chat_url":"https://upstream.example/v1/chat/completions","upstream_token_env":"MODEL_TOKEN","models":["summary-model", "coding-model"],"max_workers":1}
   ```

5. 由有權限的管理者在工作台建立同 ID 的 mcp_manager Provider，填入 HTTPS 端點及專用憑證。同一 chat_url 可供應多個核准模型，請逐項核對上游接受的模型 ID。同步後比對模型清冊與工作台「最近同步的推論容量」（使用中／上限），只對已同意的 Workspace 建立 grant。使用授權範圍做一次經同意的測試呼叫，記錄成功、拒絕或尚待驗證。停用時先撤回 grant，再停止服務。
