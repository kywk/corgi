import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { Corgi, AgentUnavailableError } from "@whippet/corgi-sdk";

const { wire } = JSON.parse(readFileSync(new URL(
  "../../../integration/testdata/availability/cases.json", import.meta.url)));
const endpoint = "https://sdk.example.invalid/prefix";
const pin = { name: "review", bindingId: "bind_review", bindingRevision: 7 };
const task = { taskId: "task-1", contextId: "ctx-1", status: "input_required" };
const done = { ...task, status: "completed", output: { result: "通過" } };
const sse = (...rows) => new Response(": ping\r\n" +
  rows.map(row => "data: " + JSON.stringify(row) + "\r\n\r\n").join(""),
  { headers: { "content-type": "text/event-stream; charset=utf-8" } });

async function setup(t, reply, { sdk = Corgi, configure = () => {}, manifest } = {}) {
  const h = structuredClone(wire.helloA.response);
  h.apiKey.expiresAt = null;
  const p = h.projects[0];
  p.permissions.actions = ["discover", "invoke", "resume"];
  const at = new Date().toISOString();
  const until = new Date(Date.now() + 30000).toISOString();
  p.agents = [{ ...pin, available: true, ready: false, enabled: true, online: "online",
    observedAt: at, onlineValidUntil: until, statusValidUntil: until, reason: "capacity_busy" }];
  configure(p);
  const calls = [];
  const client = sdk.connect({ endpoint, apiKey: "K", ref: p.slug, manifest, fetch: async (url, init) => {
    if (url === endpoint + "/v1/handshake") return Response.json(h);
    const body = JSON.parse(init.body);
    calls.push({ url, ...init, body });
    return reply(body, calls.length);
  } });
  t.after(() => client.close());
  const agent = client.agent(pin.name);
  await client.waitUntilAvailable({ timeout: 500 });
  return { client, agent, calls, path: endpoint + "/v1/projects/" + p.id, p };
}

for (const [format, sdk] of [["ESM", Corgi], ["CJS", createRequire(import.meta.url)("@whippet/corgi-sdk").Corgi]]) {
  test(format + " pins send and resume across Project handles without A2A", async t => {
    const { client, agent, calls, path, p } = await setup(t, (_, n) =>
      Response.json(n === 1 ? task : done), { sdk });
    assert.ok(agent.isAvailable());
    assert.equal(agent.isReady(), false);
    assert.equal(await agent.waitUntilReady({ timeout: 5 }), false);
    agent.status().bindingRevision = 99;
    assert.deepEqual(await agent.send("start", { messageId: "first" }), { task });
    const other = client.project(p.id).agent(pin.name);
    assert.deepEqual(await other.resumeInput(task.taskId, task.contextId, { ok: true }), { task: done });
    assert.deepEqual(calls[0].body, { ...pin, input: "start", messageId: "first" });
    assert.match(calls[1].body.messageId, /^[0-9a-f-]{36}$/);
    assert.deepEqual(calls[1].body, { ...pin, input: { ok: true }, taskId: task.taskId,
      contextId: task.contextId, messageId: calls[1].body.messageId });
    for (const call of calls) {
      assert.equal(call.url, path + "/messages:send");
      assert.equal(call.method, "POST");
      assert.equal(call.redirect, "manual");
      assert.deepEqual(call.headers, { Authorization: "Bearer K", "Content-Type": "application/json",
        Accept: "application/json" });
    }
  });
}

test("single user parts, manifest hash, streaming continuation and sendAndWait use native routes", async t => {
  const manifest = { manifestVersion: "1.0", project: wire.helloA.response.projects[0].slug, agents: [pin] };
  const { agent, calls, path } = await setup(t, (_, n) => n === 1 ? Response.json(task) :
    sse(task, done), { manifest, configure: p => { p.permissions.actions = ["invoke", "resume"]; } });
  const message = { messageId: "one", role: "ROLE_USER", parts: [{ data: { foo: 1 } }] };
  await agent.sendMessage({ message });
  const manifestHash = Corgi.validate(manifest).manifestHash;
  assert.deepEqual(calls[0].body, { ...pin, manifestHash, input: { foo: 1 }, messageId: "one" });
  const rows = [];
  for await (const event of agent.streamMessage({ message: { ...message, messageId: "two",
    taskId: task.taskId, contextId: task.contextId, parts: [{ text: "more" }] } })) {
    assert.equal(event.kind, "task");
    rows.push(event.task);
  }
  assert.deepEqual(rows, [task, done]);
  assert.deepEqual(calls[1].body, { ...pin, manifestHash, input: "more", messageId: "two",
    taskId: task.taskId, contextId: task.contextId });
  assert.deepEqual(await agent.sendAndWait({ input: "next" }), done);
  assert.equal(calls.length, 3);
  for (const c of calls.slice(1)) {
    assert.equal(c.url, path + "/messages:stream");
    assert.equal(c.headers.Accept, "text/event-stream");
  }
});

test("unknown task, wrong context, cross-agent and malformed requests fail before I/O", async t => {
  const { agent, client, calls } = await setup(t, () => sse(task), { configure: p =>
    p.agents.push({ ...p.agents[0], name: "other", bindingRevision: 8 }) });
  for await (const event of agent.streamMessage({ input: "new" })) assert.deepEqual(event.task, task);
  await assert.rejects(agent.resumeInput("unknown", task.contextId, {}), { code: "version_mismatch" });
  await assert.rejects(agent.resumeInput(task.taskId, "wrong", {}), { code: "version_mismatch" });
  await assert.rejects(client.agent("other").resumeInput(task.taskId, task.contextId, {}),
    { code: "version_mismatch" });
  for (const req of [{ input: [] }, { input: 1 }, { input: "a", taskId: task.taskId },
    { input: "a", messageId: "bad id" }, { input: "x", bindingRevision: 1 },
    { message: { parts: [{ text: "one" }, { text: "two" }] } }]) {
    await assert.rejects(agent.sendMessage(req), { code: "invalid_request" });
  }
  assert.equal(calls.length, 1);
});

test("no invoke, no resume or pending approval blocks the corresponding operation", async t => {
  for (const configure of [p => { p.permissions.actions = ["discover"]; },
    p => { p.agents[0].registration = "pending_review"; }]) {
    const { agent, calls } = await setup(t, () => Response.json(task), { configure });
    await assert.rejects(agent.send("new"), AgentUnavailableError);
    assert.equal(calls.length, 0);
  }
  const { agent, calls } = await setup(t, () => Response.json(task),
    { configure: p => { p.permissions.actions = ["discover", "invoke"]; } });
  await agent.send("new");
  await assert.rejects(agent.resumeInput(task.taskId, task.contextId, {}), { code: "permission_denied" });
  assert.equal(calls.length, 1);
});

test("version failure and revocation invalidate the pin, transient errors never replay", async t => {
  for (const [status, code] of [[409, "version_mismatch"], [403, "resource_revoked"], [503, "transport_error"]]) {
    const { agent, calls } = await setup(t, () => Response.json({ error: {
      code, traceId: "trace-demo", message: "failed", retryable: status === 503,
    } }, { status }));
    await assert.rejects(agent.send("new"), { code, traceId: "trace-demo" });
    if (status !== 503) {
      assert.equal(agent.status().reason, code);
      await assert.rejects(agent.streamMessage({ input: "new" }).next(), AgentUnavailableError);
    }
    assert.equal(calls.length, 1);
  }
});

test("reject A2A envelopes, switched stream IDs and pre-cancelled calls without replay", async t => {
  const { agent, calls } = await setup(t, (_, n) => n === 1 ? Response.json({ task }) :
    sse(task, { ...done, taskId: "other" }));
  await assert.rejects(agent.send("start"), { code: "invalid_task" });
  const iter = agent.streamMessage({ input: "start" });
  assert.deepEqual((await iter.next()).value.task, task);
  await assert.rejects(iter.next(), { code: "invalid_task" });
  await assert.rejects(agent.send("cancel", { signal: AbortSignal.abort() }), { name: "AbortError" });
  assert.equal(calls.length, 2);
});
