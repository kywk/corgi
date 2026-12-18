import { createInterface } from "node:readline";
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { Corgi } from "../../../sdks/node/dist/esm/index.js";
import { CorgiAdminClient, StaticTokenProvider } from "../../../sdks/node/dist/esm/admin/index.js";

function loopback(endpoint) {
  const { hostname } = new URL(endpoint);
  return ["localhost", "[::1]"].includes(hostname) || /^127(\.\d+){3}$/.test(hostname);
}

async function governance(parent, external) {
  const { CORGI_ADMIN_ENDPOINT: baseUrl, CORGI_ADMIN_TOKEN: token, CORGI_WORKSPACE: workspace } = process.env;
  assert.ok(loopback(baseUrl) && workspace);
  const admin = new CorgiAdminClient({ baseUrl, allowInsecureHttp: true,
    tokenProvider: new StaticTokenProvider(token) });
  const ids = [external, "missing", external + "-B", external];
  const { results } = await parent.subprojectStatuses(ids);
  assert.deepEqual(results.map(row => row.index), [0, 1, 2, 3]);
  assert.equal(results[1].error?.code, "project_inaccessible");
  const a = results[0].subproject, b = results[2].subproject;
  assert.deepEqual(results[3].subproject, a);
  assert.notEqual(a.id, b.id);
  for (const row of [a, b]) {
    assert.equal(row.revision, 1);
    assert.equal(row.status, "PENDING_CONFIGURATION");
  }

  const { grants } = await admin.listSubprojectGrants(workspace, a.id);
  const grant = grants.find(g => g.derived && g.projectId === a.id);
  assert.ok(grant);
  const flags = { independent: false, denied: false, rename: true, archive: true };
  const updated = await admin.updateSubprojectGrant(workspace, a.id, grant.grantId, {
    ...flags, revision: grant.revision, reason: "Review approved",
  });
  assert.equal(updated.revision, grant.revision + 1);
  for (const [key, value] of Object.entries(flags)) assert.equal(updated[key], value);

  const renamed = await parent.renameSubproject(a.id, { name: "Reviewed", revision: a.revision });
  assert.equal(renamed.name, "Reviewed");
  assert.equal(renamed.revision, 2);
  const items = [renamed, b].map(({ id: projectId, revision }, index) => {
    const suffix = index === 0 ? "A" : "B";
    return { projectId, revision, activate: true, bindings: [{ name: "writer", enabled: true,
      publicationId: process.env["CORGI_PUBLICATION_" + suffix],
      publicationRevision: Number(process.env["CORGI_REVISION_" + suffix]) }] };
  });
  const preview = await admin.previewSubprojectBindingsBatch(workspace, { items });
  assert.equal(preview.results.length, 2);
  const confirmed = items.map((item, index) => {
    const row = preview.results[index];
    assert.equal(row.index, index);
    assert.equal(row.projectId, item.projectId);
    assert.equal(row.result.revision, item.revision);
    return { ...item, previewHash: row.result.previewHash };
  });
  const applied = await admin.applySubprojectBindingsBatch(workspace, { batchId: preview.batchId, items: confirmed });
  assert.equal(applied.batchId, preview.batchId);
  assert.equal(applied.results.length, 2);
  for (const [index, row] of applied.results.entries()) {
    assert.equal(row.index, index);
    assert.equal(row.projectId, items[index].projectId);
    assert.equal(row.result.revision, items[index].revision + 1);
    assert.equal(row.result.activated, true);
  }

  const archived = await parent.archiveSubproject(a.id, { reason: "Review complete", revision: 3 });
  assert.equal(archived.status, "ARCHIVED");
  const final = await parent.subprojectStatuses([external, external + "-B"]);
  assert.equal(final.results[0].subproject.id, a.id);
  assert.equal(final.results[0].subproject.status, "ARCHIVED");
  assert.equal(final.results[1].subproject.id, b.id);
  assert.notEqual(final.results[1].subproject.status, "ARCHIVED");
  console.log("SP3_OK", a.id, b.id);
}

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

async function transfer(parent, externalProjectId) {
  const child = parent.subprojectRef(externalProjectId);
  const input = createInterface({ input: process.stdin, crlfDelay: Infinity });
  const lines = input[Symbol.asyncIterator]();
  const expect = async command => assert.equal((await lines.next()).value, command);
  const invoke = () => child.invoke("writer", { input: { note_id: "welcome" } });
  const send = async () => {
    const { task } = await invoke();
    assert.ok(task.taskId);
    return task.taskId;
  };
  try {
    await child.open();
    const first = await child.status();
    assert.equal(first.status, "PARTIALLY_AVAILABLE");
    assert.equal(first.agents.find(a => a.name === "writer")?.available, true);
    console.log("SP4_A1", first.id, await send());

    async function check(available) {
      const detail = await child.status();
      assert.equal(detail.id, first.id);
      assert.equal(detail.agents.find(a => a.name === "writer")?.available, available);
      if (available) assert.ok(["AVAILABLE", "PARTIALLY_AVAILABLE"].includes(detail.status));
      else assert.equal(detail.status, "PENDING_CONFIGURATION");
    }
    await expect("PENDING");
    await check(true);
    console.log("SP4_PENDING");
    for (const [stage, sent] of [["B2", "SP4_SENT"], ["A3", "SP4_RETURN"]]) {
      await expect(stage);
      await check(false);
      await assert.rejects(invoke(), { code: "agent_not_configured", retryable: false });
      console.log("SP4_" + stage);
      await expect("ENABLE");
      await check(true);
      console.log(sent, await send());
    }
    await expect("CLOSE");
  } finally {
    input.close();
    await child.close();
  }
  console.log("SP4_CLOSED");
}

async function lifecycle(parent, { id, externalProjectId }, endpoint, apiKey) {
  const child = parent.subprojectRef(externalProjectId);
  const input = createInterface({ input: process.stdin, crlfDelay: Infinity });
  const lines = input[Symbol.asyncIterator]();
  const expect = async command => assert.equal((await lines.next()).value, command);
  const invoke = name => child.invoke(name, { input: { note_id: "welcome" } });
  const reject = (agentName, code) => assert.rejects(invoke(agentName), {
    statusCode: 0, code, retryable: false, externalProjectId, agentName,
  });
  async function check(statuses, available) {
    const detail = await child.status();
    assert.equal(detail.id, id);
    assert.ok(statuses.includes(detail.status));
    assert.equal(detail.agents.find(a => a.name === "writer")?.available, available);
    return detail;
  }
  async function send() {
    const { task } = await invoke("writer");
    assert.match(task.taskId, /^\S+$/);
    return task.taskId;
  }
  // 封存會清除 SDK 送件快照，歷史讀權由 Gateway 以原 Key 逐筆判定。
  async function history(taskIds, expected) {
    const base = endpoint.replace(/\/+$/, "") + "/v1/projects/" + id + "/agents/writer/http/tasks/";
    for (const taskId of taskIds) {
      const response = await fetch(base + encodeURIComponent(taskId), {
        headers: { Authorization: "Bearer " + apiKey, "A2A-Version": "1.0", Accept: "application/a2a+json" },
        redirect: "error", signal: AbortSignal.timeout(15000),
      });
      assert.equal(response.status, expected);
      if (expected === 200) assert.equal((await response.json()).id, taskId);
      else await response.body?.cancel();
    }
  }
  try {
    console.log("SP5_CREATED", id);
    await expect("ENABLED");
    const first = await check(["PARTIALLY_AVAILABLE"], true);
    assert.equal(first.agents.find(a => a.name === "reviewer")?.available, false);
    await reject("reviewer", "agent_not_configured");
    const a1 = await send();
    console.log("SP5_A1", a1);

    await expect("MOVED");
    await check(["PENDING_CONFIGURATION"], false);
    await reject("writer", "agent_not_configured");
    console.log("SP5_PENDING");

    await expect("RECONFIGURED");
    await check(["PARTIALLY_AVAILABLE", "AVAILABLE"], true);
    const b2 = await send();
    assert.notEqual(b2, a1);
    console.log("SP5_B2", b2);

    await expect("ARCHIVED");
    assert.equal((await parent.getSubproject(id)).status, "ARCHIVED");
    await reject("writer", "archived");
    await history([a1, b2], 200);
    console.log("SP5_ARCHIVED");

    await expect("REVOKED");
    await history([a1, b2], 404);
  } finally {
    input.close();
    await child.close();
  }
}

async function reopened(parent, externalProjectId, taskId, cancelId) {
  assert.ok(taskId && cancelId && taskId !== cancelId);
  const child = parent.subprojectRef(externalProjectId);
  try {
    await child.open();
    const task = await child.getTask("writer", taskId);
    assert.equal(task.status, "completed");
    assert.equal(task.output?.summary, "fixture result");
    assert.ok(task.executionReceipt);
    assert.equal(await child.verifyReceipt("writer", taskId, task.executionReceipt), true);
    const canceled = await child.cancelTask("writer", cancelId);
    assert.equal(canceled.status, "canceled");
  } finally {
    await child.close();
  }
  return "SP7_OK";
}

async function main() {
  const { CORGI_ENDPOINT: endpoint, CORGI_API_KEY: apiKey, CORGI_PARENT: ref,
    CORGI_EXTERNAL_ID: externalProjectId } = process.env;
  if (!endpoint || !apiKey || !ref || !externalProjectId) throw Error();
  const sp3 = process.env.CORGI_SP3_LIVE === "1";
  const sp5 = process.env.CORGI_SP5_LIVE === "1";
  if (sp5 && (sp3 || process.env.CORGI_SP2_LIVE === "1" || process.env.CORGI_SP4_LIVE === "1")) throw Error();
  const client = Corgi.connect({ endpoint, apiKey, ref, deferHandshake: sp3, allowInsecureHttp: loopback(endpoint) });
  try {
    const parent = client.project(ref);
    if (process.env.CORGI_SP7_TASK_ID !== undefined)
      return await reopened(parent, externalProjectId, process.env.CORGI_SP7_TASK_ID, process.env.CORGI_SP7_CANCEL_ID);
    if (process.env.CORGI_SP4_LIVE === "1") return await transfer(parent, externalProjectId);
    if (sp3) return await governance(parent, externalProjectId);
    const input = { externalProjectId, name: "結帳流程測試" };
    const options = { idempotencyKey: randomUUID() };
    const first = await parent.createSubproject(input, options);
    if (sp5) {
      assert.equal(first.externalProjectId, externalProjectId);
      assert.equal(first.status, "PENDING_CONFIGURATION");
      await lifecycle(parent, first, endpoint, apiKey);
      return "SP5_OK";
    }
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

main().then(result => {
  if (result) console.log(result);
}).catch(() => {
  console.error("子專案驗證失敗，請檢查環境變數、母案權限與子案狀態。");
  process.exitCode = 1;
});
