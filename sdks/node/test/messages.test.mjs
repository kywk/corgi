import test from "node:test";
import assert from "node:assert/strict";
import { hello } from "./handshake.mjs";
import { createRequire } from "node:module";
import { Corgi, AgentUnavailableError } from "@whippet/corgi-sdk";

const endpoint = "https://sdk.example.invalid/prefix";
const pin = { name: "review", bindingId: "bind_review", bindingRevision: 7 };
const task = { taskId: "task-1", contextId: "ctx-1", status: "input_required" };
const done = { ...task, status: "completed", output: { result: "通過" } };
const sse = (...rows) => new Response(": ping\r\n" +
  rows.map(row => "data: " + JSON.stringify(row) + "\r\n\r\n").join(""),
  { headers: { "content-type": "text/event-stream; charset=utf-8" } });

async function setup(t, reply, { sdk = Corgi, configure = () => {}, manifest, retryPolicy } = {}) {
  const h = hello();
  h.apiKey.expiresAt = null;
  const p = h.projects[0];
  p.permissions.actions = ["discover", "invoke", "resume"];
  const at = new Date().toISOString();
  const until = new Date(Date.now() + 30000).toISOString();
  p.agents = [{ ...pin, available: true, ready: false, enabled: true, online: "online",
    observedAt: at, onlineValidUntil: until, statusValidUntil: until, reason: "capacity_busy" }];
  configure(p);
  const calls = [];
  const client = sdk.connect({ endpoint, apiKey: "K", ref: p.slug, manifest, retryPolicy, fetch: async (url, init) => {
    if (url === endpoint + "/v1/handshake") return Response.json(h);
    const body = init.body === undefined ? undefined : JSON.parse(init.body);
    calls.push({ url, ...init, raw: init.body, body });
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
  const manifest = { manifestVersion: "1.0", project: hello().projects[0].slug, agents: [pin] };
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

const fast = { initialBackoffMs: 1, jitter: false };
const problem = (status, code, retryable = true, retryAfter = 0, header = 0) =>
  Response.json({ error: { code, traceId: "trace-demo", message: "failed", retryable, retryAfter } },
    { status, headers: { "Retry-After": String(header) } });

test("native send retries the exact request, including generated ID and continuation", async t => {
  const input = { nested: { n: 1 } };
  const { agent, calls } = await setup(t, (_, n) => {
    if (n === 1) {
      input.nested.n++;
      throw new TypeError("fetch failed", { cause: { code: "ECONNRESET" } });
    }
    if (n === 2) return new Response("", { status: 502 });
    if (n === 3) return new Response(new ReadableStream({
      start(controller) { controller.error(new TypeError("terminated")); },
    }));
    if (n === 5) return problem(504, "transport_error");
    return Response.json(n === 4 ? task : done);
  }, { retryPolicy: fast });
  assert.deepEqual(await agent.sendMessage({ input, contextId: task.contextId }), { task });
  assert.deepEqual(await agent.resumeInput(task.taskId, task.contextId, "more", { messageId: "second" }),
    { task: done });
  assert.equal(calls.length, 6);
  assert.equal(calls[0].body.input.nested.n, 1);
  assert.match(calls[0].body.messageId, /^[0-9a-f-]{36}$/);
  assert.equal(calls[4].body.messageId, "second");
  for (const [i, call] of calls.entries()) {
    assert.equal(call.raw, calls[i < 4 ? 0 : 4].raw);
    assert.equal(call.headers.Authorization, "Bearer K");
    assert.equal(call.url, calls[0].url);
  }
});

test("default and maximum three retries after first send, zero disables", async t => {
  for (const [maxRetries, count] of [[undefined, 4], [9, 4], [0, 1]]) {
    const { agent, calls } = await setup(t, () => problem(503, "transport_error"),
      { retryPolicy: { ...fast, maxRetries } });
    await assert.rejects(agent.send("new"), { code: "transport_error", traceId: "trace-demo" });
    assert.equal(calls.length, count);
  }
});

test("native 429 honors the longer server delay and abort interrupts backoff", async t => {
  for (const [body, header] of [[1, 0], [0, 1]]) {
    const { agent, calls } = await setup(t, (_, n) =>
      n === 1 ? problem(429, "rate_limited", true, body, header) : Response.json(task),
      { retryPolicy: fast });
    const start = performance.now();
    await agent.send("new");
    assert.ok(performance.now() - start >= 950);
    assert.equal(calls.length, 2);
  }
  const ctrl = new AbortController();
  const { agent, calls } = await setup(t, () => problem(429, "rate_limited", true, 5));
  const pending = agent.send("new", { signal: ctrl.signal });
  await new Promise(resolve => setImmediate(resolve));
  ctrl.abort();
  await assert.rejects(pending, { name: "AbortError" });
  assert.equal(calls.length, 1);
});

test("no replay on rejection, conflict, revocation, explicit veto or streaming", async t => {
  for (const [status, code] of [[409, "version_mismatch"], [403, "resource_revoked"],
    [409, "idempotency_conflict"], [503, "binding_revoked"], [503, "transport_error"]]) {
    const { agent, calls } = await setup(t, () => problem(status, code, code !== "transport_error"),
      { retryPolicy: fast });
    await assert.rejects(agent.send("new"), { code, traceId: "trace-demo" });
    if (code !== "transport_error" && code !== "idempotency_conflict") {
      assert.equal(agent.status().reason, code);
      await assert.rejects(agent.streamMessage({ input: "new" }).next(), AgentUnavailableError);
    }
    assert.equal(calls.length, 1);
  }
  const { agent, calls } = await setup(t, () => problem(503, "transport_error"));
  await assert.rejects(agent.sendAndWait({ input: "new" }), { code: "transport_error" });
  assert.equal(calls.length, 1);
});

test("concurrent revocation blocks a pending retry", async t => {
  const { agent, calls } = await setup(t, (_, n) => n === 1 ?
    problem(503, "transport_error") : problem(403, "resource_revoked"), { retryPolicy: fast });
  const pending = agent.send("first");
  await assert.rejects(agent.send("other"), { code: "resource_revoked" });
  await assert.rejects(pending, AgentUnavailableError);
  assert.equal(calls.length, 2);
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

test("task budget denials preserve native codes and A2A reasons without disabling the agent", async t => {
  const { parseApiError } = await import("../dist/esm/errors.js");
  for (const [status, code] of [[409, "task_budget_exhausted"], [403, "task_price_unavailable"]]) {
    const { agent, calls, path } = await setup(t, () => problem(status, code, true));
    await assert.rejects(agent.send("new"), { code, statusCode: status, retryable: false });
    assert.equal(calls.length, 1);
    assert.equal(calls[0].url, path + "/messages:send");
    assert.equal(agent.status().available, true);
    const error = parseApiError(403, JSON.stringify({ error: { code: 403,
      details: [{ reason: code }, { reason: "PERMISSION_DENIED" }] } }));
    assert.equal(error.code, code);
    assert.equal(error.retryable, false);
  }
});

test("SP7 native stream sends consumer tools and keeps the tool call", async t => {
  const consumerTools = [{ name: "count", execution: "consumer" }];
  const toolCall = { toolCallId: "call-1", name: "count", arguments: { values: [] } };
  const { agent, calls } = await setup(t, () => sse({ ...task, toolCall }));
  for await (const event of agent.streamMessage({ input: "count", consumerTools }))
    assert.deepEqual(event.task.toolCall, toolCall);
  assert.deepEqual(calls[0].body.consumerTools, consumerTools);
});

test("stream, read and cancel use the accepted requirement and original key", async t => {
  const active = { ...task, status: "working" };
  const { agent, calls, path } = await setup(t, (_, n) => n === 1 ? sse(active) :
    Response.json(n === 2 ? active : { ...task, status: "cancelling" }),
    { configure: p => p.permissions.actions.push("read", "cancel") });
  for await (const { task: event } of agent.streamMessage({ input: "start" })) {
    assert.deepEqual(await agent.getTask(event.taskId), {
      id: event.taskId, contextId: event.contextId, status: { state: "working" },
    });
    assert.deepEqual(await agent.cancelTask(event.taskId), {
      id: event.taskId, contextId: event.contextId, status: { state: "cancelling" },
    });
  }
  const url = path + "/requirements/review/tasks/task-1";
  assert.deepEqual(calls.map(c => [c.method, c.url]), [
    ["POST", path + "/messages:stream"], ["GET", url], ["POST", url + ":cancel"],
  ]);
  assert.equal(calls[1].raw, undefined);
  assert.equal(calls[2].raw, "{}");
  assert.equal(calls[2].headers["Content-Type"], "application/json");
  for (const call of calls) assert.equal(call.headers.Authorization, "Bearer K");
});

test("fresh connection reads without a pin and never falls back on errors", async t => {
  const replies = [Response.json(done), Response.json(task), problem(404, "task_not_found"),
    problem(403, "task_action_denied"), problem(503, "transport_error")];
  const { agent, calls } = await setup(t, () => replies.shift(), {
    configure: p => { p.agents = []; p.permissions.actions = ["discover", "read", "cancel"]; },
  });
  assert.deepEqual((await agent.getTask(task.taskId)).output, done.output);
  await assert.rejects(agent.getTask("../other"), { code: "invalid_request" });
  await assert.rejects(agent.getTask("other"), { code: "invalid_task" });
  await assert.rejects(agent.getTask("missing"), { code: "task_not_found", traceId: "trace-demo" });
  await assert.rejects(agent.cancelTask(task.taskId), { code: "task_action_denied", traceId: "trace-demo" });
  await assert.rejects(agent.cancelTask(task.taskId), { code: "transport_error", traceId: "trace-demo" });
  assert.equal(calls.length, 5);
  for (const call of calls) assert.match(call.url, /\/requirements\/review\/tasks\//);
});
