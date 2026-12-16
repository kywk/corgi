import assert from "node:assert/strict";
import test from "node:test";
import { Corgi } from "@whippet/corgi-sdk";
import { hello } from "./handshake.mjs";

const manifest = revision => ({ project: "demo-a", manifestVersion: "1.0",
  agents: [{ name: "review", bindingId: "bind_review", bindingRevision: revision }] });
const task = { taskId: "task-1", contextId: "ctx-1", status: "input_required" };
const flush = () => new Promise(resolve => setImmediate(resolve));

async function setup(t) {
  const calls = [];
  const h = hello();
  const p = h.projects[0];
  p.permissions.actions.push("resume");
  let handle;
  const respond = (revision, pending = false) => {
    const now = Date.now();
    p.revision = revision;
    p.agents = [{ ...manifest(revision).agents[0], enabled: !pending, available: !pending,
      online: pending ? "unknown" : "online", ready: !pending,
      registration: pending ? "pending_review" : "enabled",
      error: pending ? { code: "approval_required", message: "Review", retryable: false,
        traceId: "trace-demo", actionRequired: "admin" } : undefined,
      observedAt: new Date(now).toISOString(), onlineValidUntil: new Date(now + 30000).toISOString(),
      statusValidUntil: new Date(now + 90000).toISOString() }];
    const { id, accessClient, available, agents } = p;
    return { id, accessClient, available, agents, revision };
  };
  respond(1);
  const client = Corgi.connect({ endpoint: "https://sdk.example.invalid", apiKey: "K", manifest: manifest(1),
    registration: "verify-only", fetch: async (url, init) => {
      calls.push({ url, body: JSON.parse(init.body), signal: init.signal });
      if (handle) return handle(url);
      return Response.json(url.endsWith("/handshake") ? h : task);
    } });
  t.after(() => client.close());
  const agent = client.agent("review");
  assert.ok(await client.waitUntilReady({ timeout: 500 }));
  return { client, agent, calls, respond, set: fn => { handle = fn; } };
}

test("keep active until approval, then bind new work and resume the in-flight task on its original pin", async t => {
  const { client, agent, calls, respond, set } = await setup(t);
  const versions = [];
  client.on("bindingChanged", e => versions.push(e.current.bindingRevision));
  let complete;
  set(() => new Promise(resolve => { complete = resolve; }));
  const sent = agent.send("first");
  await flush();
  set(undefined);
  respond(2, true);
  const diff = await client.reloadManifest(manifest(2));
  assert.deepEqual(diff.changed, ["review"]);
  assert.deepEqual(diff.pending, ["review"]);
  assert.equal(agent.status().activeRevision, 1);
  assert.equal(agent.status().desiredRevision, 2);
  assert.ok(agent.isReady());
  await agent.send("during review");
  assert.equal(calls.at(-1).body.bindingRevision, 1);
  assert.equal(calls.at(-1).body.manifestHash, diff.previousHash);
  set(() => Response.json(respond(2), { headers: { date: new Date().toUTCString() } }));
  await client.refresh();
  complete(Response.json(task));
  await sent;
  assert.deepEqual(versions, [2]);
  assert.equal(agent.info().activeRevision, 2);
  assert.equal(agent.info().pendingApproval, false);
  await assert.rejects(agent.sendMessage({ input: "bad", contextId: task.contextId }), { code: "version_mismatch" });
  set(() => Response.json({ ...task, status: "completed" }));
  await agent.resumeInput(task.taskId, task.contextId, "next");
  assert.equal(calls.at(-1).body.bindingRevision, 1);
  assert.equal(calls.at(-1).body.manifestHash, diff.previousHash);
  await agent.send("new");
  assert.equal(calls.at(-1).body.bindingRevision, 2);
  assert.equal(calls.at(-1).body.manifestHash, diff.manifestHash);
});

test("invalid local reload and cross-project input preserve the active generation without I/O", async t => {
  const { client, agent, calls } = await setup(t);
  for (const invalid of [{}, { ...manifest(2), project: "demo-b" }, { ...manifest(2), accessClient: "ac_other" }])
    await assert.rejects(client.reloadManifest(invalid));
  assert.equal(calls.length, 1);
  assert.ok(agent.isReady());
});

test("immediate blocks dispatch while resolving, cancels the previous poll and never downgrades", async t => {
  const { client, agent, calls, respond, set } = await setup(t);
  let late;
  set(() => new Promise(resolve => { late = resolve; }));
  const poll = assert.rejects(client.refresh(), { name: "AbortError" });
  await flush();
  const signal = calls.at(-1).signal;
  respond(2, true);
  set(undefined);
  const reload = client.project().reloadManifest(manifest(2), "immediate");
  assert.equal(agent.isAvailable(), false);
  await reload;
  await poll;
  assert.ok(signal.aborted);
  late(Response.json(respond(9), { headers: { date: new Date().toUTCString() } }));
  await flush();
  await assert.rejects(agent.send("blocked"), { code: "pending_review" });
  assert.equal(agent.info().activeRevision, undefined);
  assert.equal(agent.info().desiredRevision, 2);
  assert.equal(calls.length, 3);
});

test("cancelled and superseded reload cannot publish a late declaration", async t => {
  const { client, agent, respond, set } = await setup(t);
  set(() => new Promise(() => {}));
  const controller = new AbortController();
  const first = assert.rejects(client.reloadManifest(manifest(2), "immediate", controller.signal), { name: "AbortError" });
  controller.abort();
  await first;
  assert.ok(agent.isReady());
  const second = assert.rejects(client.reloadManifest(manifest(2)), { name: "AbortError" });
  set(undefined);
  respond(3);
  await client.reloadManifest(manifest(3));
  await second;
  assert.equal(agent.info().bindingRevision, 3);
});

test("independent promotion, removed optional demand, and revocation of a retained pin", async t => {
  const { client, agent, respond, set } = await setup(t);
  const h = hello();
  const p = h.projects[0];
  const pending = respond(2, true).agents[0];
  const enabled = { ...respond(2).agents[0], name: "other", bindingId: "bind_other" };
  p.agents = [pending, enabled];
  set(() => Response.json(h));
  const next = manifest(2);
  next.agents.push({ name: "other", required: false });
  const diff = await client.reloadManifest(next);
  assert.deepEqual(diff.added, ["other"]);
  assert.equal(client.agent("other").status().activeRevision, 2);
  assert.equal(agent.status().activeRevision, 1);
  set(() => Response.json({ error: { code: "binding_revoked", message: "revoked",
    traceId: "trace-demo", actionRequired: "admin", retryable: false } }, { status: 403 }));
  await assert.rejects(agent.send("denied"), { code: "binding_revoked" });
  assert.equal(agent.isAvailable(), false);
  assert.ok(client.agent("other").isAvailable());
  set(undefined);
  assert.deepEqual((await client.reloadManifest(manifest(2))).removed, ["other"]);
  assert.equal(client.agent("other").isAvailable(), false);
});
