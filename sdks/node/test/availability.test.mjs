import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import * as sdk from "../dist/esm/index.js";
import { CorgiAdminClient } from "../dist/esm/admin/index.js";

const { wire, steps } = JSON.parse(
  readFileSync(new URL("../../../integration/testdata/availability/cases.json", import.meta.url)),
);
const [A, B, C] = ["helloA", "helloB", "helloC"].map((k) => wire[k].body.projects[0]);
const id = wire.A1.response.projectId;
const flush = () => new Promise((resolve) => setImmediate(resolve));
// Keep B0 sample credentials valid independently of the test runner's calendar.
function reply(k) {
  const { response, http } = wire[k];
  if (response.apiKey)
    return Response.json(
      { ...response, apiKey: { ...response.apiKey, expiresAt: null } },
      { status: http },
    );
  return Response.json(response, { status: http });
}
function delay() {
  let resolve;
  const promise = new Promise((r) => {
    resolve = r;
  });
  return { promise, resolve };
}
function setup(t, handler, options = {}) {
  const calls = [];
  let now = 0;
  t.mock.timers.enable({ apis: ["setTimeout"] });
  t.mock.method(performance, "now", () => now);
  const client = sdk.Corgi.connect({
    endpoint: "https://sdk.example.invalid/prefix",
    apiKey: "K",
    projects: [A],
    fetch: async (url, init) => {
      const path = url.split("/prefix")[1];
      const body = init.body && JSON.parse(init.body);
      calls.push({ path, body, method: init.method, auth: init.headers.Authorization });
      return handler(path, body, init);
    },
    ...options,
  });
  t.after(() => client.close());
  return {
    client,
    calls,
    tick: async (ms) => {
      now += ms;
      t.mock.timers.tick(ms);
      await flush();
    },
  };
}
test("AT-31 independent handshakes, waiters and project denials", async (t) => {
  const slow = delay();
  const { client, calls, tick } = setup(
    t,
    (path, body) => {
      if (body?.projects)
        return body.projects[0] === B
          ? slow.promise
          : reply(body.projects[0] === A ? "helloA" : "helloC");
      if (path.endsWith("availability")) return reply(path === wire.A1.path ? "A1" : "B1");
      return reply("fast");
    },
    { projects: [B, A, C] },
  );
  const b = client.project(B);
  const waiting = b.waitUntilReady({ timeout: 500 });
  const timeout = assert.rejects(b.waitUntilReady({ timeout: 10 }), /timeout/i);
  await tick(10);
  await timeout;
  assert.deepEqual(
    calls.slice(0, 3).map((c) => c.body.projects),
    [[B], [A], [C]],
  );
  assert.equal(client.project(C).status().state, "UNAUTHORIZED");
  assert.equal(b.status().state, "HANDSHAKING");
  await assert.rejects(b.agent("x").send("demo"), sdk.ProjectUnavailableError);
  await client.project(A).agent("x").sendMessage(wire.fast.body);
  assert.equal(calls.length, 5);
  assert.equal(calls.at(-1).path, wire.fast.path);
  slow.resolve(reply("helloB"));
  await waiting;
  assert.ok(b.agent("x").isAvailable());
  const c = client.project(C);
  assert.equal(c.status().state, "UNAUTHORIZED");
  const count = calls.length;
  await assert.rejects(c.agent("x").send("demo"), sdk.ProjectUnavailableError);
  assert.equal(calls.length, count);
  assert.ok(calls.every((c) => c.auth === "Bearer K"));
});

function a2aError(code, reason) {
  const denied = code === 403;
  const details = [{
    "@type": "type.googleapis.com/google.rpc.ErrorInfo",
    domain: "a2a-protocol.org",
    reason: denied ? "UNAUTHORIZED" : "TASK_NOT_FOUND",
  }];
  if (reason) details.unshift({ "@type": "type.googleapis.com/google.protobuf.Struct", reason });
  return Response.json({
    error: {
      code,
      status: denied ? "PERMISSION_DENIED" : "NOT_FOUND",
      message: denied ? "permission denied" : "task not found",
      details,
    },
  }, { status: code });
}

for (const [status, reason, projectState, enabled] of [
  [403, "target_disabled", "AVAILABLE", false],
  [404, "target_inaccessible", "AVAILABLE", true],
  [403, "project_suspended", "SUSPENDED", true],
  [404, "project_inaccessible", "UNAUTHORIZED", undefined],
]) {
  test("AT-41 stale A2A send isolates " + reason, async (t) => {
    const { client, calls } = setup(t, (path, body) => {
      if (body?.projects) return reply(body.projects[0] === B ? "helloB" : "helloA");
      if (path.endsWith("availability")) return reply(path === wire.A1.path ? "A1" : "B1");
      return a2aError(status, reason);
    }, { projects: [A, B] });
    await flush();
    const a = client.project(A), x = a.agent("x"), y = a.agent("y");
    const count = calls.length;
    await assert.rejects(x.sendMessage(wire.stale.body), {
      statusCode: status, rpcCode: status, code: reason, retryable: false,
    });
    assert.equal(calls.at(-1).path, wire.stale.path);
    assert.equal(a.status().state, projectState);
    assert.equal(x.status().reason, reason);
    assert.equal(x.status().enabled, enabled);
    assert.ok(client.project(B).agent("x").isAvailable());
    if (projectState === "AVAILABLE") {
      assert.ok(y.isAvailable());
      await assert.rejects(x.send("blocked"), sdk.AgentUnavailableError);
    } else {
      assert.equal(y.status().reason, reason);
      await assert.rejects(y.send("blocked"), sdk.ProjectUnavailableError);
    }
    assert.equal(calls.length, count + 1);
  });
}

test("AT-41 A2A task 404 and action denial leave the target available", async (t) => {
  const { client } = setup(t, (path, body) => {
    if (body?.projects) return reply("helloA");
    if (path.endsWith("availability")) return reply("A1");
    return body ? a2aError(403, "action_denied") : a2aError(404);
  });
  await flush();
  const x = client.project().agent("x");
  await assert.rejects(x.getTask("missing"), { statusCode: 404, code: "404" });
  assert.ok(x.isAvailable());
  await assert.rejects(x.send("demo"), { statusCode: 403, code: "action_denied" });
  assert.ok(x.isAvailable());
});
test("AT-32 B0 transitions, no local I/O, ordered events, unsubscribe and close", async (t) => {
  let current = "A1";
  const late = delay();
  const { client, calls, tick } = setup(t, (path, body) =>
    body?.projects
      ? reply("helloA")
      : path.endsWith("availability")
        ? current
          ? reply(current)
          : late.promise
        : reply("stale"),
  );
  const p = client.project(),
    x = p.agent("x"),
    events = [];
  client.on("project.statusChanged", () => events.push("project"));
  client.on("agent.statusChanged", () => {
    throw Error();
  });
  const off = client.on("agent.statusChanged", (e) => events.push(e.alias));
  await flush();
  function check(step) {
    assert.deepEqual(events.splice(0), steps.find((s) => s.id === step).expect.events);
  }
  check("poll-A1");
  current = null;
  await tick(30000);
  await assert.rejects(x.sendMessage(wire.stale.body), { code: "target_disabled" });
  check("stale");
  late.resolve(reply("A1"));
  await flush();
  const n = calls.length;
  assert.equal(x.isAvailable(), false);
  assert.ok(p.isAvailable());
  await assert.rejects(x.send("demo"), sdk.AgentUnavailableError);
  assert.equal(calls.length, n);
  for (current of ["A2", "A3", "A4", "A5", "A6", "A7"]) {
    await tick(30000);
    check("poll-" + current);
    for (const row of wire[current].response.targets)
      assert.equal(p.agent(row.alias).isAvailable(), row.available);
  }
  off();
  current = "A3";
  await tick(30000);
  assert.deepEqual(events, []);
  const pending = assert.rejects(p.agent("unknown").waitUntilReady({ timeout: 500 }), /closed/i);
  await client.close();
  await pending;
  const count = calls.length;
  await tick(120000);
  assert.equal(calls.length, count);
  assert.equal(p.status().state, "CLOSED");
});
test("AT-33 timeout, backoff, TTL, recovery and retry cap", async (t) => {
  let healthy = true,
    stalled = false;
  const { client, calls, tick } = setup(
    t,
    (path, body, init) => {
      if (body?.projects) return reply("helloA");
      if (body?.message) return new Response("", { status: 503 });
      if (stalled) return new Promise(() => {});
      return healthy ? reply("A1") : new Response("", { status: 502 });
    },
    { retryPolicy: { maxRetries: 9, initialBackoffMs: 0 } },
  );
  const x = client.project().agent("x");
  await flush();
  healthy = false;
  stalled = true;
  await tick(30000);
  assert.equal(calls.length, 3);
  await tick(5000);
  stalled = false;
  for (const ms of [5000, 10000, 20000, 40000, 60000, 60000]) {
    const n = calls.length;
    await tick(ms - 1);
    assert.equal(calls.length, n);
    await tick(1);
    assert.equal(calls.length, n + 1);
  }
  await assert.rejects(x.send("demo"), sdk.ProjectUnavailableError);
  assert.equal(calls.filter((c) => c.body?.message).length, 0);
  healthy = true;
  await tick(60000);
  await assert.rejects(x.send("demo"), { statusCode: 503 });
  const sent = calls.filter((c) => c.body?.message);
  assert.equal(sent.length, 4);
  assert.ok(
    sent.every(
      (c) =>
        c.path === wire.fast.path && c.body.message.messageId === sent[0].body.message.messageId,
    ),
  );
});
test("AT-35 local lookup, explicit open, same aliases, no fallback", async (t) => {
  const { client, calls } = setup(t, (path, body) =>
    body?.projects
      ? reply(body.projects[0] === B ? "helloB" : "helloA")
      : path.endsWith("availability")
        ? reply(path === wire.A1.path ? "A2" : "B1")
        : reply("slow"),
  );
  await flush();
  assert.throws(() => client.project(B));
  assert.equal(client.project(id), client.project());
  assert.equal(calls.length, 2);
  const b = await client.projects.open(B);
  await b.waitUntilReady({ timeout: 100 });
  assert.throws(() => client.project());
  await assert.rejects(client.project(A).agent("x").send("demo"), sdk.AgentUnavailableError);
  await b.agent("x").send("demo");
  assert.equal(calls.length, 5);
  assert.equal(calls.at(-1).path, wire.slow.path);
});
test("workspace keys and publication availability", async () => {
  const calls = [];
  const admin = new CorgiAdminClient({
    baseUrl: "https://admin.example.invalid",
    tokenProvider: new sdk.StaticTokenProvider("K"),
    fetch: async (url, init) => {
      calls.push([init.method, new URL(url).pathname, init.body && JSON.parse(init.body)]);
      return Response.json({ items: [] });
    },
  });
  await admin.claimKey("W", "L", { revision: 2 });
  await admin.listKeyRequests("W");
  await admin.setPublicationAvailability("W", id, "x", wire["disable-x"].body);
  assert.deepEqual(calls, [
    ["POST", "/v1/admin/workspaces/W/api-keys/L/claim", { revision: 2 }],
    ["GET", "/v1/admin/workspaces/W/key-requests", undefined],
    ["PUT", wire["disable-x"].path, wire["disable-x"].body],
  ]);
});

test("AT-31 rejects invalid input synchronously without I/O", () => {
  const options = { endpoint: "https://sdk.example.invalid", projects: [A], apiKey: "K" };
  for (const invalid of [
    { endpoint: "http://bad.invalid" },
    { apiKey: " " },
    { projects: [] },
    { projects: [A, "bad--slug"] },
    { ttlMs: 0 },
    { timeoutMs: NaN },
  ]) {
    assert.throws(() => sdk.Corgi.connect({ ...options, ...invalid }));
  }
});

test("AT-32 delayed ID handshake merges handles, close aborts pending work", async (t) => {
  const late = delay();
  let signal;
  const { client, calls, tick } = setup(
    t,
    (path, body, init) => {
      if (body?.projects?.[0] === id) {
        signal = init.signal;
        return late.promise;
      }
      return reply(body?.projects ? "helloA" : "A1");
    },
    { projects: [A, id] },
  );
  const early = client.project(id);
  const wait = early.waitUntilReady({ timeout: 1000 });
  await flush();
  assert.ok(early.isAvailable());
  await wait;
  assert.equal(client.project(), client.project(id));
  assert.equal(signal.aborted, true);
  late.resolve(reply("helloA"));
  await tick(30000);
  assert.equal(calls.length, 4);
});

test("AT-32 closed client ignores in-flight snapshot and removes observers", async (t) => {
  const late = delay();
  let signal;
  const { client, calls, tick } = setup(t, (path, body, init) => {
    if (body) return reply("helloA");
    signal = init.signal;
    return late.promise;
  });
  const events = [];
  client.on("project.statusChanged", (e) => events.push(e));
  await flush();
  await client.close();
  await client.close();
  assert.equal(signal.aborted, true);
  late.resolve(reply("A1"));
  await tick(150000);
  assert.equal(client.project().status().state, "CLOSED");
  assert.deepEqual(events, []);
  assert.equal(calls.length, 2);
  assert.throws(() => client.on("project.statusChanged", () => {}));
});

test("AT-32 exact queries isolate undiscoverable aliases and expire individually", async (t) => {
  const hello = structuredClone(wire.helloA.response);
  hello.apiKey.expiresAt = null;
  hello.projects[0].permissions.actions = ["invoke"];
  let fail = false;
  const { client, calls, tick } = setup(
    t,
    (path, body) => {
      if (body) return Response.json(hello);
      const alias = path.split("?alias=")[1];
      if (fail && alias === "x") return new Response(null, { status: 503 });
      const data = wire.A1.response;
      return Response.json({ ...data, targets: data.targets.filter((row) => row.alias === alias) });
    },
    { intervalMs: 40, ttlMs: 60 },
  );
  const p = client.project(),
    x = p.agent("x"),
    y = p.agent("y");
  await flush();
  assert.ok(x.isAvailable() && y.isAvailable());
  assert.equal(calls.length, 4);
  fail = true;
  await tick(40);
  await tick(20);
  assert.ok(y.isAvailable() && !x.isAvailable());
  assert.equal(x.status().reason, "snapshot_expired");
  await assert.rejects(x.send("demo"), sdk.AgentUnavailableError);
  assert.equal(calls.length, 7);
});

test("AT-32 per-project denial, explicit reauthorization, then shared key invalidation", async (t) => {
  let status = 404;
  const { client, calls, tick } = setup(
    t,
    (path, body) => {
      if (body?.projects) return reply(body.projects[0] === B ? "helloB" : "helloA");
      if (path.endsWith("availability")) return reply(path === wire.A1.path ? "A1" : "B1");
      return Response.json(
        { error: { code: status === 404 ? "project_inaccessible" : "invalid_key" } },
        { status },
      );
    },
    { projects: [A, B] },
  );
  await flush();
  const a = client.project(A),
    b = client.project(B);
  await assert.rejects(a.agent("x").send("demo"), { code: "project_inaccessible" });
  assert.equal(a.status().state, "UNAUTHORIZED");
  assert.ok(b.isAvailable());
  client.projects.open(A);
  await flush();
  assert.equal(calls.at(-2).body.projects[0], id);
  assert.ok(a.isAvailable());
  status = 401;
  await assert.rejects(b.agent("x").send("demo"), { statusCode: 401 });
  const n = calls.length;
  await tick(60000);
  assert.equal(a.status().state, "UNAUTHORIZED");
  assert.equal(b.status().state, "UNAUTHORIZED");
  assert.equal(calls.length, n);
});

test("AT-33 custom timing, Retry-After, stale revision, equal revision recovery", async (t) => {
  let current = "A2";
  const { client, calls, tick } = setup(
    t,
    (path, body) =>
      body
        ? reply("helloA")
        : current
          ? reply(current)
          : new Response(null, { status: 429, headers: { "Retry-After": "1" } }),
    { intervalMs: 10, timeoutMs: 5, backoffMs: 20, maxBackoffMs: 40, ttlMs: 50 },
  );
  await flush();
  current = "A1";
  await tick(10);
  assert.equal(client.project().agent("x").isAvailable(), false);
  current = null;
  await tick(20);
  await tick(20);
  assert.equal(client.project().status().reason, "snapshot_expired");
  current = "A2";
  await tick(979);
  assert.equal(calls.length, 4);
  await tick(1);
  assert.ok(client.project().isAvailable());
});

test("AT-35 catalog, summary and existing tasks stay scoped while suspended", async (t) => {
  const { client, calls } = setup(t, (path, body) => {
    if (body) return reply("helloA");
    if (path.endsWith("availability")) return reply("A3");
    return Response.json({ id, items: [{ alias: "x", card_url: "card" }], next_cursor: "next" });
  });
  await flush();
  const p = client.project();
  assert.equal((await client.projects.list()).nextCursor, "next");
  assert.equal((await p.summary()).id, id);
  assert.deepEqual(await p.listAgents("a/b"), {
    items: [{ alias: "x", cardUrl: "card" }],
    nextCursor: "next",
  });
  await p.agent("x").getTask("old");
  const download = "https://sdk.example.invalid/prefix/artifacts/download?project=";
  await assert.rejects(p.agent("x").downloadArtifact(download + B));
  await assert.rejects(p.agent("x").downloadArtifact(download + id + "&project=" + B));
  await p.agent("x").downloadArtifact(download + id);
  assert.deepEqual(
    calls.slice(2).map((c) => c.path),
    [
      "/v1/projects",
      "/v1/projects/" + id,
      "/v1/projects/" + id + "/agents?cursor=a%2Fb",
      "/v1/projects/" + id + "/agents/x/http/tasks/old",
      "/artifacts/download?project=" + id,
    ],
  );
});

test("AT-32 expired key prevents I/O even before its timer fires", async (t) => {
  const hello = structuredClone(wire.helloA.response);
  let now = Date.parse("2026-01-01T00:00:00Z");
  t.mock.method(Date, "now", () => now);
  hello.apiKey.expiresAt = new Date(now + 1000).toISOString();
  const { client, calls, tick } = setup(t, (path, body) =>
    body ? Response.json(hello) : reply("A1"),
  );
  await flush();
  const x = client.project().agent("x");
  assert.ok(x.isAvailable());
  now += 1000;
  assert.equal(x.status().state, "UNAUTHORIZED");
  await assert.rejects(x.send("demo"), sdk.ProjectUnavailableError);
  await tick(30000);
  assert.equal(calls.length, 2);
});

test("AT-32 archived project stops checks, action and task errors stay local", async (t) => {
  let archived = false;
  const { client, calls, tick } = setup(t, (path, body) => {
    if (body?.projects) return reply("helloA");
    if (path.endsWith("availability")) {
      const snapshot = structuredClone(wire.A1.response);
      if (archived)
        snapshot.project = { enabled: false, available: false, reason: "project_archived" };
      return Response.json(snapshot);
    }
    return Response.json(
      { error: { code: body ? "action_denied" : "task_not_found" } },
      { status: body ? 403 : 404 },
    );
  });
  await flush();
  const x = client.project().agent("x");
  await assert.rejects(x.getTask("old"), { code: "task_not_found" });
  await assert.rejects(x.send("demo"), { code: "action_denied" });
  assert.ok(x.isAvailable());
  archived = true;
  await tick(30000);
  assert.equal(x.status().state, "ARCHIVED");
  await tick(30000);
  assert.equal(calls.length, 5);
});

test("AT-32 independent clients isolate identical Slugs across workspaces", async (t) => {
  const hello = structuredClone(wire.helloA.response);
  const d = wire.helloD.body.projects[0];
  hello.workspace.id = "W2";
  hello.apiKey.expiresAt = null;
  hello.apiKey.name = "K2";
  hello.projects[0].id = d;
  const primary = sdk.Corgi.connect({
    endpoint: "https://sdk.example.invalid",
    apiKey: "K",
    projects: [A],
    fetch: async (url, init) => reply(init.body ? "helloA" : "A1"),
  });
  t.after(() => primary.close());
  const { client, calls } = setup(
    t,
    (path, body) =>
      body?.projects ? Response.json(hello) : Response.json({ ...wire.A2.response, projectId: d }),
    { apiKey: "K2" },
  );
  await flush();
  assert.ok(primary.project(A).agent("x").isAvailable());
  assert.equal(calls[1].path, "/v1/projects/" + d + "/availability");
  assert.ok(calls.every((c) => c.auth === "Bearer K2"));
  assert.equal(client.project(A).agent("x").isAvailable(), false);
  assert.throws(() => client.project(id));
});

test("AT-32 group, stream and resume reject locally, no cross-project resend", async (t) => {
  let current = "A6";
  const { client, calls, tick } = setup(t, (path, body) => {
    if (body?.projects) return reply("helloA");
    return reply(body ? "group-on" : current);
  });
  await flush();
  const g = client.project().agent("g");
  await assert.rejects(g.streamMessage(wire.fast.body).next(), sdk.AgentUnavailableError);
  await assert.rejects(g.resumeInput("task", "ctx", { text: "demo" }), sdk.AgentUnavailableError);
  assert.equal(calls.length, 2);
  current = "A7";
  await tick(30000);
  await g.sendMessage(wire["group-on"].body);
  assert.equal(calls.length, 4);
  assert.equal(calls[3].path, wire["group-on"].path);
});

test("AT-33 a retry rechecks availability before sending, never replays after recovery", async (t) => {
  let current = "A1";
  const { client, calls, tick } = setup(
    t,
    (path, body) => {
      if (body?.projects) return reply("helloA");
      return body ? new Response(null, { status: 503 }) : reply(current);
    },
    { intervalMs: 50, retryPolicy: { initialBackoffMs: 100, jitter: false } },
  );
  await flush();
  const x = client.project().agent("x");
  const sent = assert.rejects(x.send("demo"), sdk.AgentUnavailableError);
  await flush();
  current = "A2";
  await tick(50);
  await tick(50);
  await sent;
  current = "A5";
  await tick(50);
  assert.ok(x.isAvailable());
  assert.equal(calls.filter((c) => c.body?.message).length, 1);
});

test("AT-33 explicit budget refusal and invalid key are never retryable", () => {
  assert.equal(sdk.isRetryableApiError(429, "budget_exceeded"), false);
  assert.equal(sdk.isRetryableApiError(503, "invalid_key"), false);
  assert.equal(sdk.isRetryableApiError(429, "rate_limit"), true);
});

test("CR11 accepts Access Client and registration actions without granting discovery or invoke", async (t) => {
  const hello = structuredClone(wire.helloA.response);
  hello.apiKey.expiresAt = null;
  hello.projects[0].accessClient = "ac_reader";
  hello.projects[0].permissions.actions = ["requestAgent", "registerSkill", "registerHarness"];
  const { client, calls } = setup(t, (_, body) => body ? Response.json(hello) : reply("A1"));
  const project = client.project();
  const agent = project.agent("x");
  await flush();
  assert.equal(calls[1].path, wire.A1.path);
  assert.equal(agent.isAvailable(), false);
  await assert.rejects(agent.send("demo"), sdk.AgentUnavailableError);
  assert.equal(calls.length, 2);
});
