# 工作台共用元件

[English](README.md) | 繁體中文

從 `@agent-gateway/ui` 匯入，管理台也可由 `components.tsx` 匯入。使用既有的 `.ag-ui` 容器與 `@agent-gateway/ui/styles.css`。

```tsx
<Stepper current="check" steps={[
  { id: 'edit', label: '編輯', complete: true, onSelect: edit },
  { id: 'check', label: '檢查', complete: false, onSelect: check },
  { id: 'apply', label: '套用', complete: false, blockedReason: '請先完成檢查' },
]} />
<ChangeSummary target="每日上限" scope={scope}
  changes={[{ id: 'limit', label: '金額', before: 'TWD 500', after: 'TWD 600' }]}
  impact="每日可多使用 TWD 100" review="需管理員覆核" />
<Status label="結果未知" tone="active" detail="請查詢最新狀態" />
<SortableList label="優先順序" items={draft} onChange={setDraft} disabled={busy} />
```

- 步驟依明確的 `complete` 計數，第一個未完成、有 `onSelect` 且未受阻的步驟為下一步。呼叫端負責授權、驗證及讀回。
- 差異只傳入已正規化、遮蔽敏感值的變更。明列單位與清除效果，無待覆核事項可省略 `review`。狀態沿用 `BadgeTone`，用文字區分原因。
- 排序項目須有穩定唯一的字串 `id` 和可辨識的 `label`。拖至目標列、按上下移或在按鈕上按 ↑／↓，都會交回保留其他欄位的新陣列。同步更新草稿，確認後另行儲存。可用 `moveError(item, to)` 回傳拒絕原因，允許時回傳 `undefined`，`to` 是從 0 起算的最終位置。

在本套件執行 `../../node_modules/.bin/tsc --noEmit` 與 `node tests/workflow.cjs`。後者需讓 Node 可載入 Playwright 及對應的 Chromium、WebKit，僅在記憶體中掛載範例。
