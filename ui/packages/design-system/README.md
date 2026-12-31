# Shared console components

English | [繁體中文](README.zh-TW.md)

Import from `@agent-gateway/ui`. The admin console can also import from `components.tsx`. Use the existing `.ag-ui` container and `@agent-gateway/ui/styles.css`.

```tsx
<Stepper current="check" steps={[
  { id: 'edit', label: 'Edit', complete: true, onSelect: edit },
  { id: 'check', label: 'Check', complete: false, onSelect: check },
  { id: 'apply', label: 'Apply', complete: false, blockedReason: 'Finish the check first' },
]} />
<ChangeSummary target="Daily limit" scope={scope}
  changes={[{ id: 'limit', label: 'Amount', before: 'TWD 500', after: 'TWD 600' }]}
  impact="TWD 100 more can be used per day" review="Needs administrator review" />
<Status label="Result unknown" tone="active" detail="Check the latest status" />
<SortableList label="Priority" items={draft} onChange={setDraft} disabled={busy} />
```

- Steps are counted by their explicit `complete` value. The next step is the first one that is incomplete, has `onSelect` and is not blocked. The caller handles authorization, validation and reading back the result.
- Pass only normalized changes with sensitive values masked. State units and the effect of clearing a value. Omit `review` when nothing needs review. Status uses `BadgeTone`, with text to tell the reasons apart.
- Sortable items need a stable, unique string `id` and a recognizable `label`. Dragging to a target row, using the move buttons, or pressing ↑ or ↓ on a button all return a new array that keeps the other fields. Update the draft right away and save it separately after confirmation. `moveError(item, to)` can return a reason to refuse a move, or `undefined` to allow it. `to` is the final position, counted from 0.

In this package, run `../../node_modules/.bin/tsc --noEmit` and `node tests/workflow.cjs`. The second needs Playwright and matching Chromium and WebKit builds available to Node, and mounts the samples in memory only.
