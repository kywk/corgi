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
