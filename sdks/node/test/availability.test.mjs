import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import * as sdk from "../dist/esm/index.js";
import { CorgiAdminClient } from "../dist/esm/admin/index.js";

const { wire } = JSON.parse(
  readFileSync(new URL("../../../integration/testdata/availability/cases.json", import.meta.url)),
);
const [A, B, C] = ["helloA", "helloB", "helloC"].map((k) => wire[k].body.projects[0].ref);
const id = wire.A1.response.projectId;
const flush = () => new Promise(resolve => setImmediate(resolve));
const base = { endpoint: "https://sdk.example.invalid/prefix", apiKey: "K" };
function hello(k = "helloA") {
  const data = structuredClone(wire[k].response);
  data.apiKey.expiresAt = null;
  return data;
}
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

test("one object per parallel handshake, preserving indexes, metadata and denials", async () => {
  const calls = [];
  const result = await sdk.Corgi.plan({ ...base, projects: [B, A, C], fetch: async (url, init) => {
    const k = ["helloB", "helloA", "helloC"][calls.length];
    calls.push([url, init.method, init.headers.Authorization, JSON.parse(init.body)]);
    return Response.json(hello(k));
  }});
  assert.deepEqual(calls, ["helloB", "helloA", "helloC"].map(k =>
    [base.endpoint + wire[k].path, "POST", "Bearer K", wire[k].body]));
  assert.deepEqual(result.workspace, hello().workspace);
  assert.deepEqual(result.apiKey, hello().apiKey);
  assert.deepEqual(result.projects.map(p => p.index), [0, 1]);
  assert.equal(result.projects[1].slug, A);
  assert.equal(result.errors[0].index, 2);
  assert.equal(result.errors[0].code, "project_inaccessible");
});

test("independent projects, local denial and no alias execution or availability polls", async t => {
  let calls = 0;
  const client = sdk.Corgi.connect({ ...base, projects: [A, C], fetch: async (_, init) => {
    calls++;
    return Response.json(hello(JSON.parse(init.body).projects[0].ref === A ? "helloA" : "helloC"));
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
  for (const request of [agent.send("x"), agent.sendMessage(wire.fast.body),
    agent.sendAndWait(wire.fast.body), agent.resumeInput("task", "ctx", {}),
    agent.streamMessage(wire.fast.body).next()]) {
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
  const data = hello("helloB");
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
