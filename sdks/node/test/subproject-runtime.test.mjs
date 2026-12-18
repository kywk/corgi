import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import test from "node:test";
import { Corgi } from "../dist/esm/index.js";
import { CorgiAdminClient, StaticTokenProvider } from "../dist/esm/admin/index.js";

const contracts = process.env.CORGI_CONTRACTS_DIR ?? fileURLToPath(new URL("../../../contracts", import.meta.url));
const vectors = name => JSON.parse(readFileSync(resolve(contracts, "../integration/testdata/subproject", name))).wire;
const wire = vectors("cases.json");
const sp2 = vectors("sp2.json");
const { id, parentProjectId, externalProjectId } = wire.createWorkspace.response;
const endpoint = "https://gateway.invalid/prefix";
const base = { endpoint, apiKey: "sample" };
const headers = { Date: "Thu, 01 Jan 2026 00:00:00 GMT", ETag: '"snapshot"' };
const reply = row => Response.json(row.response, { status: row.http, headers });
const flush = () => new Promise(resolve => setImmediate(resolve));
const selector = wire.childHello.body.projects[0].subproject;
const partial = sp2.partialAvailability.response;
const hello = (snapshot = partial) => Response.json({ ...wire.childHello.response,
  projects: [{ ...wire.childHello.response.projects[0], ...snapshot }] }, { headers });

function setup(t, handler) {
  const client = Corgi.connect({ ...base, ref: "testing", fetch: async (url, init) => {
    assert.equal(init.headers.Authorization, "Bearer sample");
    const path = url.slice(endpoint.length);
    const body = init.body && JSON.parse(init.body);
    if (path === "/v1/handshake" && body.projects[0].ref === "testing") return reply(wire.parentHello);
    if (path === "/v1/projects/" + parentProjectId + "/availability")
      return Response.json({ ...partial, id: parentProjectId, agents: [] }, { headers });
    return handler(path, body, init);
  } });
  t.after(() => client.close());
  return { client, parent: client.project() };
}

test("SP2 structured and direct discovery, mixed success/error indexes and selector boundaries", async () => {
  for (const row of [wire.childHello, sp2.directHello]) {
    const result = await Corgi.plan({ ...base, ...row.body.projects[0], fetch: async (_, init) => {
      assert.deepEqual(JSON.parse(init.body), row.body);
      return reply(row);
    } });
    assert.deepEqual(result, row.response);
  }
  const mixed = sp2.mixedVisibility;
  const result = await Corgi.plan({ ...base, projects: mixed.body.projects, fetch: async (_, init) =>
    JSON.parse(init.body).projects[0].subproject.externalProjectId === externalProjectId ? reply(wire.childHello) :
      Response.json({ ...mixed.response, projects: [], errors: [{ ...mixed.response.errors[0], index: 0 }] }) });
  assert.deepEqual(result, mixed.response);
  for (const opts of [wire.mixedSelector.body.projects[0], { subproject: { ...selector, externalProjectId: "/" } },
    { subproject: selector, source: "manifest" }, { subproject: { ...selector, workspace: "other" } }])
    assert.throws(() => Corgi.connect({ ...base, ...opts }), { category: "ConfigurationError" });
  for (const parent of [null, id, id.slice(0, -1) + "f"])
    await assert.rejects(Corgi.plan({ ...base, subproject: { ...selector, parent: parentProjectId },
      fetch: async () => hello({ parentProjectId: parent }) }), { retryable: false });
});

test("AC08 six detail states, partial send, local and Gateway denials never replay or fall back", async t => {
  let detail = sp2.partialDetail.response;
  let response = sp2.send;
  const sends = [];
  const { parent } = setup(t, (path, body) => {
    if (path === wire.childHello.path) {
      assert.deepEqual(body, wire.childHello.body);
      return hello();
    }
    if (path === sp2.partialDetail.path.replace("testing", parentProjectId)) return Response.json(detail);
    sends.push([path, body]);
    return reply(response);
  });
  const child = parent.subprojectRef(externalProjectId);
  for (const status of ["PENDING_CONFIGURATION", "AVAILABLE", "UNAVAILABLE", "SUSPENDED", "ARCHIVED",
      "PARTIALLY_AVAILABLE"]) {
    detail = { ...detail, status };
    assert.deepEqual(await child.status(), detail);
  }
  const request = { input: "測試", messageId: "sample-1" };
  const denied = { code: "agent_not_configured", retryable: false, externalProjectId, statusCode: 0 };
  await assert.rejects(child.invoke("reviewer", request), { ...denied, agentName: "reviewer" });
  assert.equal(sends.length, 0);
  assert.deepEqual(await child.invoke("writer", request), { task: sp2.send.response });
  response = { http: 503, response: {} };
  await assert.rejects(child.invoke("writer", request), { statusCode: 503, agentName: "writer" });
  response = wire.agent_not_configured;
  await assert.rejects(child.invoke("writer", request), { ...denied, agentName: "writer", statusCode: 409 });
  await assert.rejects(child.invoke("writer", request), { ...denied, agentName: "writer" });
  assert.deepEqual(sends, Array(3).fill([sp2.send.path, sp2.send.body]));
});

test("AC09 100 references, three active children, timer coalescing, last release and late response", async t => {
  t.mock.method(Math, "random", () => 0.5);
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const rows = Array.from({ length: 100 }, (_, i) => ({ ...wire.createWorkspace.response,
    id: id.slice(0, -3) + (i + 1).toString(16).padStart(3, "0"), externalProjectId: "WS-" + i }));
  const opened = [], polls = [];
  let hold, release;
  const { client, parent } = setup(t, async (path, body, init) => {
    if (path.endsWith("/subprojects?limit=100")) return Response.json({ subprojects: rows, nextCursor: null });
    if (path === "/v1/handshake") {
      const key = body.projects[0].subproject.externalProjectId;
      opened.push(key);
      return hello({ ...partial, id: rows.find(row => row.externalProjectId === key).id });
    }
    assert.equal(init.method, "GET");
    assert.equal(init.headers["Corgi-Manifest-Hash"], undefined);
    const project = rows.find(row => path === "/v1/projects/" + row.id + "/availability");
    polls.push(project.id);
    if (hold === project.id) await new Promise(resolve => { release = resolve; });
    return Response.json({ ...partial, id: project.id, revision: hold === project.id ? 99 : 3 }, { headers });
  });
  const page = await parent.listSubprojects({ limit: 100 });
  const refs = page.subprojects.map(row => parent.subprojectRef(row.externalProjectId));
  await flush();
  assert.equal(opened.length, 0);
  const shared = parent.subprojectRef(rows[0].externalProjectId);
  await Promise.all([...refs.slice(0, 3), shared].map(c => c.open()));
  assert.deepEqual(opened, rows.slice(0, 3).map(row => row.externalProjectId));
  hold = rows[0].id;
  t.mock.timers.tick(10000);
  await flush();
  assert.deepEqual(polls.sort(), rows.slice(0, 3).map(row => row.id));
  const cancel = new AbortController();
  const waiter = shared.refresh({ signal: cancel.signal });
  cancel.abort();
  await assert.rejects(waiter, { name: "AbortError" });
  const waiting = refs[0].refresh();
  await shared.close();
  await shared.close();
  await flush();
  assert.equal(polls.length, 3);
  await Promise.all(refs.map(c => c.close()));
  await assert.rejects(waiting);
  await assert.rejects(shared.open(), { code: "closed" });
  const next = parent.subprojectRef(rows[0].externalProjectId);
  await next.open();
  release();
  await flush();
  assert.equal(client.project(hold).status().revision, 2);
  await next.close();
  t.mock.timers.tick(30000);
  await flush();
  assert.equal(polls.length, 3);
  assert.equal(client.status().projects.length, 1);
});

test("SP2 preview and confirmation carry the exact revision, hash, explicit switch and audit ID", async () => {
  let row;
  let calls = 0;
  const admin = new CorgiAdminClient({ baseUrl: endpoint, tokenProvider: new StaticTokenProvider("admin"),
    fetch: async (url, init) => {
      calls++;
      assert.equal(url, endpoint + row.path);
      assert.equal(init.method, row.method);
      assert.deepEqual(JSON.parse(init.body), row.body);
      return reply(row);
    } });
  row = sp2.preview;
  const preview = await admin.previewSubprojectBindings("demo", row.body);
  assert.deepEqual(preview, row.response);
  const apply = req => admin.applySubprojectBindings("demo", req);
  row = sp2.apply;
  assert.deepEqual(await apply({ ...sp2.preview.body, previewHash: preview.previewHash }), row.response);
  for (row of [sp2.revision_conflict, sp2.invalid_state, sp2.project_inaccessible, sp2.forbidden])
    await assert.rejects(apply(row.body), { code: row.response.error.code, statusCode: row.http });
  for (const patch of [{ previewHash: "" }, { bindings: [] }, { revision: 0 },
    { bindings: [{ ...sp2.apply.body.bindings[0], enabled: undefined }] }])
    assert.throws(() => apply({ ...sp2.apply.body, ...patch }), TypeError);
  assert.equal(calls, 6);
});

test("AC01 child handshake errors retain the external ID, only 401 invalidates sibling projects", async t => {
  const hidden = { ...sp2.mixedVisibility.response, projects: [],
    errors: [{ ...sp2.mixedVisibility.response.errors[0], index: 0 }] };
  for (const row of [wire.unauthenticated, wire.credential_suspended, { http: 200, response: hidden }]) {
    const { client, parent } = setup(t, () => reply(row));
    const child = parent.subprojectRef("hidden");
    await assert.rejects(child.open(), { externalProjectId: "hidden", retryable: false,
      code: row.response.error?.code ?? "project_inaccessible", statusCode: row.http === 401 ? 401 : 0 });
    assert.equal(client.project().status().state, row.http === 401 ? "UNAUTHORIZED" : "AVAILABLE");
    await child.close();
  }
  for (const invalid of [{ parentProjectId: null }, { parentProjectId: id }, { index: 1 },
      { accessClient: "ac_other" }, { permissions: { ...wire.childHello.response.projects[0].permissions,
        createSubproject: true } }]) {
    const { parent } = setup(t, () => hello(invalid));
    await assert.rejects(parent.subprojectRef(externalProjectId).open(), { externalProjectId, retryable: false });
  }
});

test("AC08 pending, offline without queue, suspended, recovery and access loss on child heartbeat", async t => {
  let snapshot, sends = 0;
  const { client, parent } = setup(t, (path, body, init) => {
    if (path === wire.childHello.path) return reply(wire.childHello);
    if (path === sp2.partialAvailability.path) {
      assert.equal(init.method, "GET");
      assert.ok(!body);
      return snapshot ? Response.json(snapshot, { headers }) : reply(wire.denied);
    }
    assert.equal(path, sp2.send.path);
    sends++;
    return reply(sp2.send);
  });
  const child = parent.subprojectRef(externalProjectId);
  const send = () => child.invoke("writer", { input: { note_id: "welcome" } });
  await assert.rejects(send(), { code: "agent_not_configured", statusCode: 0 });
  for (const reason of ["runtime_unavailable", "project_suspended", "target_disabled"]) {
    snapshot = { ...partial, available: false, agents: partial.agents.map(row => row.name !== "writer" ? row :
      { ...row, online: "offline", ready: false, available: false, allowQueue: false, reason,
        error: { ...partial.agents[0].error, code: reason } }) };
    await child.refresh();
    await assert.rejects(send(), { code: reason,
      externalProjectId, agentName: "writer", retryable: false });
  }
  assert.equal(sends, 0);
  snapshot = partial;
  await child.refresh();
  assert.equal((await send()).task.taskId, sp2.send.response.taskId);
  snapshot = undefined;
  await assert.rejects(child.refresh(), { code: "project_inaccessible", externalProjectId });
  assert.equal(client.project(id).status().project, undefined);
  assert.equal(sends, 1);
});

test("AC10 permission changes, denial and archive discard in-flight polls and invalidate shared leases", async t => {
  const { client, parent } = setup(t, async (path, body) => {
    if (path === "/v1/handshake") return hello();
    if (path.endsWith("/availability")) {
      await new Promise(resolve => { release = resolve; });
      return Response.json({ ...partial, revision: 99 }, { headers });
    }
    if (path.endsWith("/archive")) return reply(wire.archive);
    assert.ok(path.endsWith("/status-query"));
    assert.deepEqual(body.externalProjectIds, [externalProjectId]);
    return Response.json({ results: [row] });
  });
  let row = wire.batch.response.results[0], release;
  const refs = [parent.subprojectRef(externalProjectId), parent.subprojectRef(externalProjectId)];
  const query = () => parent.subprojectStatuses([externalProjectId]);
  await Promise.all(refs.map(child => child.open()));
  await query();
  row = { index: 0, subproject: { ...row.subproject, permissions: wire.rename.response.permissions } };
  assert.equal((await query()).results[0].subproject.permissions.rename, true);
  assert.equal(client.project(id).status().reason, "stale_snapshot");
  for (const reason of ["project_inaccessible", "archived"]) {
    await refs[0].open();
    const waiting = assert.rejects(refs[1].refresh());
    await flush();
    if (reason === "archived") await parent.archiveSubproject(id, wire.archive.body);
    else {
      row = { index: 0, error: wire.batch.response.results[1].error };
      await query();
    }
    release();
    await waiting;
    await flush();
    assert.equal(client.project(id).status().project, undefined);
    await assert.rejects(refs[1].invoke("writer", { input: "blocked" }), { code: reason, externalProjectId });
  }
  await refs[0].close();
  assert.equal(client.status().projects.length, 2);
  await refs[1].close();
  assert.equal(client.status().projects.length, 1);
});

test("AC11 late status query cannot replace the archive response", async t => {
  let release;
  const { parent } = setup(t, async path => {
    if (path.endsWith("/archive")) return reply(wire.archive);
    await new Promise(resolve => { release = resolve; });
    return reply(wire.batch);
  });
  const query = parent.subprojectStatuses(wire.batch.body.externalProjectIds);
  await flush();
  await parent.archiveSubproject(id, wire.archive.body);
  release();
  await assert.rejects(query, { code: "stale_snapshot" });
});

const sp4 = vectors("sp4.json");

test("AC14 transfer endpoints match SP4 bodies, headers, decisions and conflicts without replay", async () => {
  let row, calls = 0;
  const admin = new CorgiAdminClient({ baseUrl: endpoint, tokenProvider: new StaticTokenProvider("admin"),
    fetch: async (url, init) => {
      calls++;
      assert.equal(url, endpoint + row.path);
      assert.equal(init.method, row.method);
      assert.deepEqual(init.body && JSON.parse(init.body), row.body);
      assert.equal(init.headers.Authorization, "Bearer admin");
      assert.equal(init.headers["Idempotency-Key"], row.headers?.["Idempotency-Key"]);
      return reply(row);
    } });
  const { projectId, transferId } = sp4.request.response;
  const request = () => admin.requestSubprojectTransfer("alpha", projectId, row.body,
    { idempotencyKey: row.headers["Idempotency-Key"] });
  const preview = () => admin.previewSubprojectTransfer("alpha", projectId);
  const list = () => admin.listSubprojectTransfers("beta");
  const accept = () => admin.acceptSubprojectTransfer("beta", transferId, row.body);
  const reject = () => admin.rejectSubprojectTransfer("beta", transferId, row.body);
  const operations = {
    preview, request, inbox: list, accept, acceptedList: list, reject,
    cancel: () => admin.cancelSubprojectTransfer("alpha", transferId, row.body),
    immediate: request, missingKey: request, blankReason: request, emptyDecision: reject,
    noSession: list, readOnly: preview,
    wrongSide: () => admin.acceptSubprojectTransfer("alpha", transferId, row.body),
    oldProjection: preview, staleEpoch: accept, staleRevision: request,
    keyConflict: request, alreadyPending: request,
  };
  for (const [name, op] of Object.entries(operations)) {
    row = sp4[name];
    const before = calls;
    if (row.http === 400) assert.throws(op, TypeError);
    else if (row.http === 200) assert.deepEqual(await op(), row.response);
    else await assert.rejects(op(), { code: row.response.error.code, statusCode: row.http, retryable: false });
    assert.equal(calls - before, row.http === 400 ? 0 : 1);
  }
  for (const patch of [{ epoch: 0 }, { revision: 1.5 }, { acceptImmediately: undefined },
      { reason: "字".repeat(501) }, { targetWorkspaceId: "" }]) {
    row = { ...sp4.request, body: { ...sp4.request.body, ...patch } };
    assert.throws(request, TypeError);
  }
});

test("AC15 same leases across A1 B2 A3 discard late detail, poll and 304 and only send new pins", async t => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  t.mock.method(Math, "random", () => 0.5);
  const sent = [], polls = [];
  let revision = sp4.preview.response.revision, pin = "bind_A1", hold = false;
  let releaseDetail, releasePoll;
  const agents = () => pin ? partial.agents.map(a => a.available ? { ...a, bindingId: pin } : a)
    : wire.childHello.response.projects[0].agents;
  const snapshot = () => ({ ...partial, agents: agents(), revision, available: !!pin });
  const { client, parent } = setup(t, async (path, body, init) => {
    if (path === wire.childHello.path) {
      assert.deepEqual(body, wire.childHello.body);
      return hello(snapshot());
    }
    if (path.endsWith("/subprojects/" + id)) {
      const detail = { ...sp2.partialDetail.response, agents: agents(), revision,
        ...(!pin && { configured: 0, available: 0, status: "PENDING_CONFIGURATION" }) };
      if (hold) await new Promise(resolve => { releaseDetail = resolve; });
      return Response.json(detail);
    }
    if (path === sp2.partialAvailability.path) {
      polls.push(init.headers["If-None-Match"]);
      const data = snapshot();
      if (hold) {
        await new Promise(resolve => { releasePoll = resolve; });
        if (data.revision === 9) return new Response(null, { status: 304, headers });
      }
      return Response.json(data, { headers });
    }
    assert.equal(path, sp2.send.path);
    sent.push(body.bindingId);
    return reply(sp2.send);
  });
  const child = parent.subprojectRef(externalProjectId);
  const shared = parent.subprojectRef(externalProjectId);
  const invoke = () => shared.invoke("writer", { input: "test" });
  await Promise.all([child.open(), shared.open()]);
  assert.equal((await child.status()).status, "PARTIALLY_AVAILABLE");
  await invoke();
  for (const next of ["bind_B2", "bind_A3"]) {
    await child.refresh();
    hold = true;
    const late = assert.rejects(child.status(), { code: "stale_snapshot" });
    const poll = assert.rejects(shared.refresh());
    await flush();
    hold = false;
    revision++;
    pin = undefined;
    assert.equal((await child.status()).status, "PENDING_CONFIGURATION");
    await assert.rejects(invoke(), { code: "agent_not_configured", statusCode: 0 });
    revision++;
    pin = next;
    assert.equal((await child.status()).status, "PARTIALLY_AVAILABLE");
    releaseDetail();
    releasePoll();
    await Promise.all([late, poll]);
    assert.equal(client.project(id).status().revision, revision);
    await invoke();
  }
  assert.deepEqual(sent, ["bind_A1", "bind_B2", "bind_A3"]);
  assert.deepEqual(polls, [undefined, headers.ETag, undefined, headers.ETag]);
  await child.close();
  t.mock.timers.tick(10000);
  await flush();
  assert.equal(polls.length, 5);
  await shared.close();
  t.mock.timers.tick(20000);
  await flush();
  assert.equal(polls.length, 5);
  assert.equal(client.status().projects.length, 1);
});

test("AC15 explicit denial, lost access and rotated credentials invalidate an open child", async t => {
  for (const denial of [wire.denied, wire.unauthenticated]) {
    let denied = false, sends = 0;
    const { parent, client } = setup(t, path => {
      if (path === wire.childHello.path) return hello();
      if (path === sp2.send.path) { sends++; return reply(sp2.send); }
      return denied ? reply(denial) : reply(sp2.partialDetail);
    });
    const child = parent.subprojectRef(externalProjectId);
    await child.status();
    denied = true;
    await assert.rejects(child.status(), { code: denial.response.error.code });
    await assert.rejects(child.invoke("writer", { input: "blocked" }));
    assert.equal(sends, 0);
    assert.equal(client.project().status().state, denial.http === 401 ? "UNAUTHORIZED" : "AVAILABLE");
    await child.close();
  }
});

test("AC15 newer heartbeat supersedes outstanding reads, even before the first detail", async t => {
  let release, denied = false;
  const { client, parent } = setup(t, async path => {
    if (path === wire.childHello.path) return hello();
    if (path.endsWith("/availability")) return denied ? reply(wire.denied) :
      Response.json({ ...partial, revision: 3, available: false,
        agents: wire.childHello.response.projects[0].agents }, { headers });
    await new Promise(resolve => { release = resolve; });
    return reply(sp2.partialDetail);
  });
  const child = parent.subprojectRef(externalProjectId);
  await child.open();
  for (denied of [false, true]) {
    const late = assert.rejects(child.status(), { code: "stale_snapshot" });
    await flush();
    if (denied) await assert.rejects(child.refresh(), { code: "project_inaccessible" });
    else await child.refresh();
    release();
    await late;
    assert.equal(client.project(id).status().revision, denied ? -1 : 3);
    await assert.rejects(child.invoke("writer", { input: "blocked" }),
      { code: denied ? "project_inaccessible" : "agent_not_configured" });
  }
  await child.close();
});

test("AC15 a replacement key has its own lease, evidence and ETag after rotation", async t => {
  const sent = [];
  function connect(key) {
    const client = Corgi.connect({ ...base, ref: "testing", apiKey: key, fetch: async (url, init) => {
      assert.equal(init.headers.Authorization, "Bearer " + key);
      if (url.endsWith("/handshake"))
        return JSON.parse(init.body).projects[0].ref ? reply(wire.parentHello) : hello();
      if (url.endsWith("/availability")) {
        if (init.headers["If-None-Match"]) return reply(wire.unauthenticated);
        return Response.json(partial, { headers });
      }
      sent.push(key);
      return reply(sp2.send);
    } });
    t.after(() => client.close());
    return client.project().subprojectRef(externalProjectId);
  }
  const old = connect("before");
  await old.open();
  await old.refresh();
  const replacement = connect("after");
  await replacement.open();
  await assert.rejects(old.refresh(), { statusCode: 401 });
  await assert.rejects(old.invoke("writer", { input: "blocked" }));
  await replacement.refresh();
  await replacement.invoke("writer", { input: "test" });
  assert.deepEqual(sent, ["after"]);
  await Promise.all([old.close(), replacement.close()]);
});

const { taskId } = sp2.send.response;
const taskPath = `/v1/projects/${id}/requirements/writer/tasks/${taskId}`;
const receipt = {
  receiptId: "receipt-1", taskId, nodeId: "node-1", attemptId: "attempt-1", leaseVersion: 2,
  resultDigest: "a".repeat(64), issuedAt: "2026-12-18T01:00:00Z", expiresAt: "2026-12-18T02:00:00Z",
};
const completed = { ...sp2.send.response, status: "completed", output: "ok", executionReceipt: receipt };
const result = { toolCallId: "call-1", messageId: "result-1", status: "completed", output: { count: 3 } };

test("SP7 fresh client reads by requirement without a current agent or a local pin", async t => {
  const first = setup(t, path => path === wire.childHello.path ? hello() : reply(sp2.send));
  const original = first.parent.subprojectRef(externalProjectId);
  const { task } = await original.invoke("writer", { input: "測試" });
  await original.close();
  await first.client.close();

  const requests = [];
  const { parent } = setup(t, (path, body, init) => {
    if (path === wire.childHello.path) return hello({ ...partial, available: false, agents: [] });
    requests.push([init.method, path, body]);
    if (path.endsWith("/receipt:verify")) return Response.json({ valid: true });
    return Response.json(completed);
  });
  const child = parent.subprojectRef(externalProjectId);
  await child.open();
  const read = await child.getTask("writer", task.taskId);
  assert.deepEqual(read, completed);
  assert.equal(await child.verifyReceipt("writer", taskId, read.executionReceipt), true);
  for (let i = 0; i < 2; i++) assert.deepEqual(await child.cancelTask("writer", taskId), completed);
  assert.deepEqual(requests, [
    ["GET", taskPath, undefined], ["POST", taskPath + "/receipt:verify", receipt],
    ["POST", taskPath + ":cancel", {}], ["POST", taskPath + ":cancel", {}],
  ]);
  await child.close();
  await assert.rejects(child.getTask("writer", taskId), { code: "closed" });
});

test("SP7 consumer tool declaration, input and explicit result submission", async t => {
  const consumerTools = [{ name: "count", execution: "consumer" }];
  const toolCall = { toolCallId: result.toolCallId, name: "count", arguments: { list: [1, 2, 3] } };
  const requests = [];
  const { parent } = setup(t, (path, body, init) => {
    if (path === wire.childHello.path) return hello();
    requests.push([init.method, path, body]);
    return Response.json(path === sp2.send.path ? { ...sp2.send.response, status: "input_required", toolCall } : completed);
  });
  const child = parent.subprojectRef(externalProjectId);
  const req = { input: "測試", messageId: "sample-1", consumerTools };
  assert.deepEqual((await child.invoke("writer", req)).task.toolCall, toolCall);
  assert.deepEqual(await child.submitToolResult("writer", taskId, result), completed);
  await assert.rejects(child.invoke("writer", { ...req, consumerTools: [{ name: "count", execution: "node" }] }),
    { code: "invalid_request" });
  await assert.rejects(child.submitToolResult("writer", taskId, { ...result, status: "queued" }), { code: "invalid_request" });
  assert.deepEqual(requests, [
    ["POST", sp2.send.path, { ...sp2.send.body, consumerTools }], ["POST", taskPath + "/tool-results", result],
  ]);
});

test("SP7 reject malformed evidence, mismatched tasks and unsafe paths", async t => {
  const file = { path: "references/spec.md", sha256: "b".repeat(64) };
  const resources = { skills: [{ name: "notes", version: "1", manifestSha256: "c".repeat(64), files: [file], loaded: true }] };
  let data = resources;
  const { parent } = setup(t, (path, body, init) => {
    if (path === wire.childHello.path) return hello();
    if (data === resources) assert.deepEqual([init.method, path], ["GET", taskPath + "/resources"]);
    return Response.json(data);
  });
  const child = parent.subprojectRef(externalProjectId);
  assert.deepEqual(await child.getTaskResources("writer", taskId), resources);
  for (const patch of [{ loaded: false }, { files: [{ ...file, path: "../secret" }] }, { manifestSha256: "bad" }]) {
    data = { skills: [{ ...resources.skills[0], ...patch }] };
    await assert.rejects(child.getTaskResources("writer", taskId), { code: "invalid_response" });
  }
  data = { valid: false };
  await assert.rejects(child.verifyReceipt("writer", taskId, receipt), { code: "invalid_response" });
  for (const patch of [{ taskId: "other" }, { leaseVersion: 1.5 }, { issuedAt: "today" }, { resultDigest: "A".repeat(64) }]) {
    data = { ...completed, executionReceipt: { ...receipt, ...patch } };
    await assert.rejects(child.getTask("writer", taskId), { code: "invalid_task" });
  }
  data = { ...sp2.send.response, taskId: "other" };
  await assert.rejects(child.getTask("writer", taskId), { code: "invalid_task" });
  await assert.rejects(child.getTask("..", taskId), { code: "invalid_request" });
  await assert.rejects(child.cancelTask("writer", "../other"), { code: "invalid_request" });
});

test("SP7 Gateway errors retain status, cause and trace without replay or alias fallback", async t => {
  let code, statusCode, count = 0;
  const { parent } = setup(t, path => {
    if (path === wire.childHello.path) return hello();
    assert.ok(path.startsWith(taskPath));
    count++;
    return Response.json({ error: { code, message: "denied", traceId: "trace-7", retryable: statusCode === 503 } },
      { status: statusCode });
  });
  const child = parent.subprojectRef(externalProjectId);
  for (const [method, status, reason, ...args] of [
    ["getTask", 403, "project_inaccessible"], ["cancelTask", 403, "task_action_denied"],
    ["getTask", 404, "task_not_found"], ["getTask", 409, "task_binding_changed"],
    ["getTask", 409, "task_project_transferred"], ["submitToolResult", 403, "tool_not_allowed", result],
    ["submitToolResult", 409, "tool_result_conflict", result], ["verifyReceipt", 403, "receipt_invalid", receipt],
    ["verifyReceipt", 410, "receipt_expired", receipt], ["getTaskResources", 409, "resource_load_unverified"],
    ["getTaskResources", 409, "resource_digest_mismatch"], ["cancelTask", 503, "busy"],
    ["submitToolResult", 503, "busy", result],
  ]) {
    code = reason;
    statusCode = status;
    const before = count;
    await assert.rejects(child[method]("writer", taskId, ...args),
      { code, statusCode, traceId: "trace-7", externalProjectId, agentName: "writer" });
    assert.equal(count, before + 1);
  }
});

function taskStream(...tasks) {
  return new Response(tasks.map(task => "data: " + JSON.stringify(task) + "\n\n").join(""),
    { headers: { "Content-Type": "text/event-stream" } });
}

test("SP7 child stream pins writer, forwards tools and yields native events lazily", async t => {
  const consumerTools = [{ name: "count", execution: "consumer" }];
  const waiting = { ...sp2.send.response, status: "input_required",
    toolCall: { toolCallId: result.toolCallId, name: "count", arguments: { list: [1] } } };
  const requests = [];
  const { parent } = setup(t, (path, body, init) => {
    if (path === wire.childHello.path) return hello();
    requests.push([path, init.method, init.headers.Accept, body]);
    return requests.length === 1 ? taskStream(sp2.send.response, waiting) : taskStream(completed);
  });
  const child = parent.subprojectRef(externalProjectId);
  const stream = child.streamMessage("writer", { input: "測試", messageId: "sample-1", consumerTools });
  assert.equal(requests.length, 0);
  const tasks = [];
  for await (const event of stream) {
    assert.equal(event.kind, "task");
    assert.equal(event.task, event.raw);
    tasks.push(event.task);
  }
  assert.deepEqual(tasks, [sp2.send.response, waiting]);
  assert.deepEqual(requests, [[`/v1/projects/${id}/messages:stream`, "POST", "text/event-stream",
    { ...sp2.send.body, consumerTools }]]);
  const terminal = child.streamMessage("writer", { input: "完成" });
  assert.deepEqual((await terminal.next()).value.task, completed);
  assert.equal((await terminal.next()).done, true);
});

test("SP7 child stream preserves denial and decoding context without retries", async t => {
  let sends = 0;
  const { parent } = setup(t, path => {
    if (path === wire.childHello.path) return hello();
    if (++sends === 1) return Response.json({ error: { code: "busy", message: "busy", traceId: "s7" } },
      { status: 503 });
    return taskStream(sp2.send.response, { ...completed, taskId: "other" });
  });
  const child = parent.subprojectRef(externalProjectId);
  const start = name => child.streamMessage(name, { input: "測試" });
  await assert.rejects(start("reviewer").next(),
    { code: "agent_not_configured", externalProjectId, agentName: "reviewer", retryable: false });
  assert.equal(sends, 0);
  await assert.rejects(start("writer").next(),
    { code: "busy", statusCode: 503, traceId: "s7", externalProjectId, agentName: "writer" });
  assert.equal(sends, 1);
  const stream = start("writer");
  await stream.next();
  await assert.rejects(stream.next(), { code: "invalid_task", externalProjectId, agentName: "writer" });
  assert.equal(sends, 2);
});

test("SP7 abort and child close stop buffered stream events", async t => {
  const { parent } = setup(t, path => path === wire.childHello.path ? hello() : taskStream(sp2.send.response, completed));
  const child = parent.subprojectRef(externalProjectId);
  const controller = new AbortController();
  const first = child.streamMessage("writer", { input: "測試" }, { signal: controller.signal });
  await first.next();
  controller.abort();
  await assert.rejects(first.next(), { name: "AbortError" });
  const second = child.streamMessage("writer", { input: "測試" });
  await second.next();
  await child.close();
  await assert.rejects(second.next(), { code: "closed", externalProjectId, agentName: "writer" });
});
