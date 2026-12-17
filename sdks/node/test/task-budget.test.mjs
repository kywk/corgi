import assert from "node:assert/strict";
import test from "node:test";
import { CorgiAdminClient, StaticTokenProvider } from "../dist/esm/admin/index.js";

test("admin task budget preserves minor units, query scope and optimistic version", async () => {
  const baseUrl = "https://gateway.invalid";
  const subject = { scope: "parent", subject_id: "p:1", period: "month", currency: "USD" };
  const at = "2026-01-01T00:00:00Z";
  const current = { ...subject, from: at, before: "2026-02-01T00:00:00Z", mode: "none",
    limit_minor: "0", version: 0, settled_minor: "7", reserved_minor: "2", state: "normal" };
  const update = { ...subject, mode: "hard", limit_minor: "9007199254740993",
    expected_version: 0, reason: "🌱".repeat(256) };
  const saved = { ...current, mode: "hard", limit_minor: update.limit_minor, version: 1 };
  let calls = 0;
  const admin = new CorgiAdminClient({ baseUrl, tokenProvider: new StaticTokenProvider("fixture"),
    fetch: async (url, init) => {
      calls++;
      const endpoint = baseUrl + "/v1/admin/workspaces/ws/task-budgets";
      if (calls === 1) {
        assert.equal(init.method, "GET");
        assert.equal(url, endpoint + "?" + new URLSearchParams({ ...subject, at }));
        return Response.json(current);
      }
      assert.equal(init.method, "PUT");
      assert.equal(url, endpoint);
      assert.deepEqual(JSON.parse(init.body), update);
      return calls === 2 ? Response.json(saved) : new Response(null, { status: 409 });
    } });
  assert.deepEqual(await admin.getTaskBudget("ws", { ...subject, at }), current);
  assert.deepEqual(await admin.putTaskBudget("ws", update), saved);
  await assert.rejects(admin.putTaskBudget("ws", update), { statusCode: 409 });
  for (const reason of [" ", update.reason + "a"])
    assert.throws(() => admin.putTaskBudget("ws", { ...update, reason }), TypeError);
  for (const subject_id of ["p+1", "x".repeat(129)])
    assert.throws(() => admin.getTaskBudget("ws", { ...subject, subject_id }), TypeError);
  assert.throws(() => admin.putTaskBudget("ws", { ...update, limit_minor: "9223372036854775808" }), TypeError);
  assert.equal(calls, 3);
});
