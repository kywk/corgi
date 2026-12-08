# 15: Key 軟性警示與預算事件

**對應需求：** CG-17、CG-20

**What to build:** Workspace 管理者可以為 Key 設定軟性成本警示門檻，超過時收到通知但不中斷服務；Project 預算到達警示或用盡時，主動送出事件，不必等人打開成本頁。

**Blocked by:** [14](14-cost-by-lineage.md)、[08](08-event-outlet.md)

**Status:** ready-for-agent

- [ ] 依譜系與幣別設定或刪除週期警示門檻，權限 `budget.write`。
- [ ] 超過門檻時每週期只發一次 `key.cost_warning`，請求照常成功。
- [ ] Project 預算進入警示或硬上限時，各發一次 `budget.warning`、`budget.exhausted`。
- [ ] 輪替後門檻與本週期累計延續（以譜系計）。
- [ ] 管理台 Key 詳情可設定警示門檻。
