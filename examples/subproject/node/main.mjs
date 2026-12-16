import { createInterface } from "node:readline";
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { Corgi } from "../../../sdks/node/dist/esm/index.js";

async function live(parent, first) {
  const second = await parent.createSubproject({
    externalProjectId: first.externalProjectId + "-B", name: "結帳流程測試 B",
  });
  assert.equal(second.status, "PENDING_CONFIGURATION");
  assert.notEqual(first.id, second.id);
  const rows = [first, second];
  const children = rows.map(row => parent.subprojectRef(row.externalProjectId));
  const input = createInterface({ input: process.stdin, crlfDelay: Infinity });
  const lines = input[Symbol.asyncIterator]();
  try {
    console.log("SP2_CREATED", first.id, second.id);
    assert.equal((await lines.next()).value, "ENABLED");
    const tasks = await Promise.all(children.map(async (child, i) => {
      const detail = await child.status();
      assert.equal(detail.id, rows[i].id);
      assert.equal(detail.status, "PARTIALLY_AVAILABLE");
      assert.equal(detail.agents.find(a => a.name === "writer")?.available, true);
      assert.equal(detail.agents.find(a => a.name === "reviewer")?.available, false);
      const request = { input: { note_id: "welcome" } };
      await assert.rejects(child.invoke("reviewer", request), {
        code: "agent_not_configured", retryable: false, externalProjectId: rows[i].externalProjectId,
        agentName: "reviewer",
      });
      return (await child.invoke("writer", request)).task.taskId;
    }));
    assert.notEqual(tasks[0], tasks[1]);
    console.log("SP2_SENT", ...tasks);
    assert.equal((await lines.next()).value, "CLOSE");
    await Promise.all(children.map(child => child.close()));
    console.log("SP2_CLOSED");
    assert.equal((await lines.next()).value, "EXIT");
  } finally {
    input.close();
    await Promise.all(children.map(child => child.close()));
  }
}

async function main() {
  const { CORGI_ENDPOINT: endpoint, CORGI_API_KEY: apiKey, CORGI_PARENT: ref,
    CORGI_EXTERNAL_ID: externalProjectId } = process.env;
  if (!endpoint || !apiKey || !ref || !externalProjectId) throw Error();
  const { hostname } = new URL(endpoint);
  const client = Corgi.connect({ endpoint, apiKey, ref,
    allowInsecureHttp: ["localhost", "[::1]"].includes(hostname) || /^127\./.test(hostname) && /^\d+(\.\d+){3}$/.test(hostname) });
  try {
    const parent = client.project(ref);
    const input = { externalProjectId, name: "結帳流程測試" };
    const options = { idempotencyKey: randomUUID() };
    const first = await parent.createSubproject(input, options);
    const replay = await parent.createSubproject(input, options);
    const found = await parent.subproject(externalProjectId);
    const detail = await parent.getSubproject(first.id);
    for (const row of [first, replay, found, detail]) {
      if (!row || row.id !== first.id || row.externalProjectId !== externalProjectId ||
          row.status !== "PENDING_CONFIGURATION") throw Error();
    }
    if (process.env.CORGI_SP2_LIVE === "1") await live(parent, first);
    else console.log(first.id);
  } finally {
    await client.close();
  }
}

main().catch(() => {
  console.error("子專案驗證失敗，請檢查環境變數、母案權限與子案狀態。");
  process.exitCode = 1;
});
