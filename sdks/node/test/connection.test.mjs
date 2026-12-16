import { test } from "node:test";
import assert from "node:assert/strict";
import { hello, id } from "./handshake.mjs";
import * as sdk from "../dist/esm/index.js";
const A = "demo-a", B = id.slice(0, -1) + "1", C = id.slice(0, -1) + "2";
const flush = () => new Promise(resolve => setImmediate(resolve));
const base = { endpoint: "https://sdk.example.invalid/prefix", apiKey: "K" };

test("one object per parallel handshake, preserving indexes, metadata and denials", async () => {
  const calls = [];
  const result = await sdk.Corgi.plan({ ...base, projects: [B, A, C], fetch: async (url, init) => {
    const k = [B, A, C][calls.length];
    calls.push([url, init.method, init.headers.Authorization, JSON.parse(init.body)]);
    return Response.json(hello(k));
  }});
  assert.deepEqual(calls, [B, A, C].map(k =>
    [base.endpoint + "/v1/handshake", "POST", "Bearer K", {
      protocolVersion: "1.0", capabilities: { required: ["agent_bindings"], optional: ["incremental_sync"] },
      projects: [{ ref: k, manifestVersion: "1.0", source: "discover" }] }]));
  assert.deepEqual(result.workspace, hello().workspace);
  assert.deepEqual(result.apiKey, hello().apiKey);
  assert.deepEqual(result.projects.map(p => p.index), [0, 1]);
  assert.equal(result.projects[1].slug, A);
  assert.equal(result.errors[0].index, 2);
  assert.equal(result.errors[0].code, "project_inaccessible");
});

test("independent projects, local denial and no alias execution", async t => {
  let calls = 0;
  const client = sdk.Corgi.connect({ ...base, projects: [A, C], fetch: async (_, init) => {
    calls++;
    return Response.json(hello(JSON.parse(init.body).projects[0].ref));
  }});
  t.after(() => client.close());
  assert.throws(() => client.agent("x"));
  const p = client.project(A);
  assert.equal(await p.waitUntilReady({ timeout: 500 }), true);
  assert.equal(p, client.project(id));
  assert.equal(client.project(C).status().state, "UNAUTHORIZED");
  await assert.rejects(client.project(C).waitUntilReady({ timeout: 100 }), { code: "project_inaccessible" });
  const agent = p.agent("x");
  assert.equal(agent.isAvailable(), false);
  for (const request of [agent.send("x"), agent.sendMessage({ input: "x" }),
    agent.sendAndWait({ input: "x" }), agent.resumeInput("task", "ctx", {}),
    agent.streamMessage({ input: "x" }).next()]) {
    await assert.rejects(request, sdk.AgentUnavailableError);
  }
  assert.equal(calls, 2);
});

test("ID and slug share one handle and abort the slower request", async t => {
  let signal;
  const client = sdk.Corgi.connect({ ...base, projects: [A, id], fetch: async (_, init) => {
    if (JSON.parse(init.body).projects[0].ref === A) return Response.json(hello());
    signal = init.signal;
    return new Promise(() => {});
  }});
  t.after(() => client.close());
  const early = client.project(id);
  assert.ok(await early.waitUntilReady({ timeout: 500 }));
  assert.equal(client.project(), client.project(id));
  assert.ok(signal.aborted);
});

test("expiry and close clear projections, cancel waiters and prevent more I/O", async t => {
  const data = hello();
  let now = Date.now();
  t.mock.method(Date, "now", () => now);
  data.apiKey.expiresAt = new Date(now + 5000).toISOString();
  let calls = 0;
  const client = sdk.Corgi.connect({ ...base, projects: [A], fetch: async () => {
    calls++;
    return Response.json(data);
  }});
  t.after(() => client.close());
  await flush();
  const p = client.project();
  assert.ok(p.isAvailable());
  const pending = assert.rejects(client.agent("x").waitUntilReady({ timeout: 500 }), { code: "key_expired" });
  now += 5000;
  assert.equal(p.status().state, "UNAUTHORIZED");
  assert.equal(p.status().project, undefined);
  await pending;
  await assert.rejects(p.summary(), sdk.ProjectUnavailableError);
  await client.close();
  assert.equal(p.status().state, "CLOSED");
  assert.equal(calls, 1);
});

test("discovery needs discover, null slug with ID works, old format rejected", async () => {
  const data = hello(B);
  data.projects[0].slug = null;
  const options = { ...base, projects: [B], fetch: async () => Response.json(data) };
  assert.equal((await sdk.Corgi.plan(options)).projects[0].slug, null);
  data.projects[0].permissions.actions = ["invoke"];
  await assert.rejects(sdk.Corgi.plan(options), { code: "permission_denied" });
  delete data.protocolVersion;
  await assert.rejects(sdk.Corgi.plan(options), { code: "invalid_handshake" });
});

test("synchronous option validation before any project starts", async () => {
  let calls = 0;
  for (const invalid of [{ endpoint: "http://bad.invalid" }, { apiKey: " " }, { projects: [] },
    { projects: [A, "bad--slug"] }, { timeoutMs: NaN }, { maxAttempts: 4 },
    { projects: [A, { ref: B, source: "hybrid" }] }, { registration: "unknown" }]) {
    assert.throws(() => sdk.Corgi.connect({ ...base, projects: [A], fetch: () => calls++, ...invalid }),
      { category: "ConfigurationError" });
  }
  await flush();
  assert.equal(calls, 0);
});

test("AC01 parent handshake accepts effective creation permission and rejects self-parenting", async () => {
  const { readFile } = await import("node:fs/promises");
  const url = new URL("../../../integration/testdata/subproject/handshake.json", import.meta.url);
  const { request, response } = JSON.parse(await readFile(url, "utf8"));
  const options = { ...base, projects: ["accounting"], fetch: async (_, init) => {
    assert.deepEqual(JSON.parse(init.body), request);
    return Response.json(response);
  }};
  const plan = await sdk.Corgi.plan(options);
  assert.deepEqual(plan.projects, response.projects);
  response.projects[0].permissions.createSubproject = true;
  assert.deepEqual((await sdk.Corgi.plan(options)).projects, response.projects);
  response.projects[0].parentProjectId = response.projects[0].id;
  await assert.rejects(sdk.Corgi.plan(options), { code: "invalid_handshake" });
});
