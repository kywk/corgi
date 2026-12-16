import test from "node:test";
import assert from "node:assert/strict";
import { Corgi } from "@whippet/corgi-sdk";
import { hello } from "./handshake.mjs";

const flush = () => new Promise(resolve => setImmediate(resolve));
const origin = Date.parse("2026-01-01T00:00:00Z");
const iso = ms => new Date(origin + ms).toISOString();
const headers = (ms, etag = '"v1"') => ({ Date: new Date(origin + ms).toUTCString(),
  ETag: etag, "Cache-Control": "private, no-cache" });
const problem = code => ({ code, traceId: "trace-demo", message: code, retryable: false, actionRequired: "admin" });
const row = (ms = 0) => ({ name: "review", bindingId: "bind_review", bindingRevision: 1,
  online: "online", available: true, ready: true, enabled: true, capabilities: ["text"],
  observedAt: iso(ms), onlineValidUntil: iso(ms + 30000), statusValidUntil: iso(ms + 90000) });

function clock(t) {
  let now = 0;
  const timers = new Set();
  t.mock.method(performance, "now", () => now);
  t.mock.method(Math, "random", () => 0.5);
  t.mock.method(globalThis, "setTimeout", (fn, delay) => {
    const timer = { at: now + delay, fn, unref() {} };
    timers.add(timer);
    return timer;
  });
  t.mock.method(globalThis, "clearTimeout", timer => timers.delete(timer));
  return { timers, async tick(ms) {
    now = ms;
    for (const task of [...timers]) if (task.at <= ms && timers.delete(task)) task.fn();
    await flush();
  } };
}

async function setup(t, opts = {}, fields = {}, minimum = 0) {
  const h = hello();
  const p = h.projects[0];
  p.agents = [{ ...row(), ...fields }];
  p.serverMinInterval = minimum;
  const { id, accessClient, revision, available, agents } = p;
  const snapshot = { id, accessClient, revision, available, agents };
  const calls = [];
  const pending = [];
  const client = Corgi.connect({ endpoint: "https://sdk.example.invalid", apiKey: "K", ref: p.slug,
    ...opts, fetch: async (url, init) => {
      if (url.endsWith("/handshake")) return Response.json(h, { headers: headers(0) });
      calls.push({ url, ...init });
      return pending.shift()();
    } });
  t.after(() => client.close());
  const agent = client.agent("review");
  await flush();
  return { client, agent, calls, pending, snapshot };
}

test("10/30/90 seconds, queue policy, recovery and cancellation of timers", async t => {
  const { tick, timers } = clock(t);
  const { client, agent, calls, pending, snapshot } = await setup(t, {}, { allowQueue: true });
  const changes = [];
  agent.on("offline", () => changes.push("offline"));
  agent.on("statusChanged", e => changes.push(e.current.online));
  pending.push(() => Response.json({ error: problem("rate_limited") },
    { status: 429, headers: { "Retry-After": "80" } }));
  await tick(10000);
  assert.equal(client.status().connection, "Degraded");
  assert.ok(agent.isReady());
  await assert.rejects(client.refresh(), { retryAfter: 80 });
  await tick(29999);
  assert.ok(agent.isOnline());
  await tick(30000);
  assert.equal(agent.status().connection, "Disconnected");
  assert.equal(agent.isReady(), false);
  assert.ok(agent.isAvailable());
  assert.deepEqual(changes, ["unknown"]);
  await tick(89999);
  assert.ok(agent.isAvailable());
  assert.equal(calls.length, 1);
  let reply;
  pending.push(() => new Promise(resolve => { reply = resolve; }));
  await tick(90000);
  assert.equal(agent.isAvailable(), false);
  await assert.rejects(agent.send("blocked"), { code: "status_expired" });
  const refresh = Promise.all([agent.refresh(), client.refresh()]);
  reply(Response.json({ ...snapshot, agents: [row(90000)] }, { headers: headers(90000) }));
  await refresh;
  assert.equal(calls.length, 2);
  assert.equal(client.status().connection, "Connected");
  assert.ok(agent.isReady());
  await client.close();
  assert.equal(timers.size, 0);
});

test("304 does not renew evidence, same revision allows newer health, stale replies rejected", async t => {
  const { tick } = clock(t);
  const { agent, pending, calls, snapshot } = await setup(t, { appName: "sample", appVersion: "1" });
  const events = [];
  agent.on("statusChanged", e => events.push(e));
  snapshot.revision = 2;
  pending.push(() => Response.json(snapshot, { headers: headers(10000) }),
    () => new Response(null, { status: 304, headers: headers(20000) }));
  await tick(10000);
  await tick(20000);
  assert.equal(calls[1].headers["If-None-Match"], '"v1"');
  assert.equal(calls[0].headers["Corgi-Sdk-Language"], "node");
  assert.equal(calls[0].headers["Corgi-App-Name"], "sample");
  assert.equal(events.length, 0);
  await tick(29999);
  assert.ok(agent.isReady());
  pending.push(() => new Response(null, { status: 304, headers: headers(30000) }));
  await tick(30000);
  assert.equal(calls[2].headers["If-None-Match"], undefined);
  assert.equal(agent.isAvailable(), false);
  assert.equal(events[0].current.online, "unknown");
  pending.push(() => Response.json({ ...snapshot, agents: [row(30000)] }, { headers: headers(30000) }));
  await agent.refresh();
  for (const [revision, at] of [[1, 31000], [2, 29000]]) {
    pending.push(() => Response.json({ ...snapshot, revision, agents: [row(at)] }, { headers: headers(30000) }));
    await assert.rejects(agent.refresh(), { code: "stale_snapshot" });
    assert.equal(agent.info().observedAt, iso(30000));
  }
  assert.ok(Object.isFrozen(agent.capabilities()));
});

for (const [profile, minimum, deadline] of [["background", 0, 39000], ["realtime", 0, 30000],
  ["standard", 45, 51000]]) {
  test(profile + " connection deadline, early health expiry and close", async t => {
    const { tick, timers } = clock(t);
    const { client, agent, pending, calls } = await setup(t, { profile }, { onlineValidUntil: iso(12000) }, minimum);
    pending.push(() => new Promise(() => {}));
    await tick(12000);
    assert.equal(agent.isOnline(), false);
    assert.equal(agent.isAvailable(), false);
    await tick(deadline - 1);
    assert.notEqual(client.status().connection, "Disconnected");
    await tick(deadline);
    assert.equal(client.status().connection, "Disconnected");
    const wait = assert.rejects(agent.waitUntilReady({ timeout: 1000 }), { code: "closed" });
    await client.close();
    await wait;
    assert.ok(calls[0].signal.aborted);
    assert.equal(timers.size, 0);
  });
}

test("scoped POST, full queue, terminal rejection, revocation and wrong Client", async t => {
  const manifest = { manifestVersion: "1.0", project: "demo-a", agents: [{ name: "review" }] };
  const { client, agent, pending, calls, snapshot } = await setup(t, { manifest, instanceId: false });
  const changes = [];
  const off = agent.on("unavailable", e => changes.push(e.reason));
  for (const [code, registration] of [["queue_full", "enabled"], ["binding_revoked", "revoked"]]) {
    const item = { ...row(), available: false, ready: false, allowQueue: true, error: problem(code), registration };
    pending.push(() => Response.json({ ...snapshot, agents: [item] }, { headers: headers(0) }));
    await agent.refresh();
    assert.equal(agent.isAvailable(), false);
  }
  off();
  assert.deepEqual(changes, ["queue_full"]);
  assert.equal(agent.isOnline(), false);
  await assert.rejects(client.waitUntilReady({ timeout: 500 }), { code: "revoked" });
  assert.deepEqual(client.project().status().notReady, ["review"]);
  assert.ok(calls.every(c => c.method === "POST" && c.url.endsWith("/availability/query")));
  assert.equal(calls[0].headers["Corgi-Instance-Id"], undefined);
  assert.equal(JSON.parse(calls[0].body).agents[0].requirementHash, Corgi.validate(manifest).agents[0].requirementHash);
  pending.push(() => Response.json({ ...snapshot, accessClient: "ac_other" }, { headers: headers(0) }));
  await assert.rejects(client.refresh(), { category: "AuthorizationError" });
  assert.equal(client.status().connection, "Unauthorized");
});

test("request time reduces TTL, cancellation detaches just one refresh waiter", async t => {
  const { tick } = clock(t);
  const { agent, pending, calls, snapshot } = await setup(t);
  let finish;
  pending.push(() => new Promise(resolve => { finish = resolve; }));
  const refresh = agent.refresh();
  const ctrl = new AbortController();
  const cancelled = assert.rejects(agent.refresh(ctrl.signal), { name: "AbortError" });
  ctrl.abort();
  await cancelled;
  await tick(2000);
  snapshot.agents[0].onlineValidUntil = iso(5000);
  finish(Response.json(snapshot, { headers: headers(0) }));
  await refresh;
  assert.equal(calls.length, 1);
  await tick(4999);
  assert.ok(agent.isReady());
  await tick(5000);
  assert.equal(agent.isOnline(), false);
  assert.equal(agent.isAvailable(), false);
});

test("consumer can tighten offline queuing and a 401 clears all evidence", async t => {
  const { agent, client, pending } = await setup(t, { requireOnline: true },
    { online: "offline", ready: false, allowQueue: true });
  assert.equal(agent.isAvailable(), false);
  pending.push(() => Response.json({ error: problem("credential_suspended") }, { status: 401 }));
  await assert.rejects(client.refresh(), { category: "AuthenticationError" });
  assert.equal(client.status().connection, "Unauthorized");
  assert.equal(agent.status().online, "unknown");
  assert.equal(agent.status().bindingId, undefined);
});
