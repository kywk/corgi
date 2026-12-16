import test from "node:test";
import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import { hello } from "./handshake.mjs";
import { Corgi, AgentUnavailableError } from "@whippet/corgi-sdk";

const root = new URL("../../../integration/testdata/", import.meta.url);
const fixture = file => fileURLToPath(new URL("consumer-registration/" + file, root));
const manifest = fixture("first.yaml");
const m = Corgi.validate(manifest);
const base = { endpoint: "https://sdk.example.invalid", apiKey: "K", manifest };
const problem = { code: "unassigned", message: "Not assigned", retryable: false,
  actionRequired: "consumer", traceId: "trace-test" };
const at = "2026-01-01T00:00:00Z";
const row = name => ({ name, enabled: false, online: "unknown", available: false, ready: false,
  error: problem, observedAt: at, onlineValidUntil: at, statusValidUntil: at });
const receipt = { registrationId: "reg_first", items: m.agents.map(({ name }, index) => ({
  kind: "agent", itemId: "item_" + index, name, revision: 1, status: "pending_review", actionRequired: "admin",
})) };
function setup() {
  const h = hello();
  h.apiKey.expiresAt = null;
  const p = h.projects[0];
  p.slug = m.project;
  p.permissions.actions = ["requestAgent", "registerSkill"];
  p.missing = m.resources.slice(1);
  p.agents = m.agents.map(a => row(a.name));
  const calls = [];
  const fetch = async (url, init) => {
    calls.push({ url, ...init });
    return url.endsWith("/handshake") ? Response.json(h) : Response.json(receipt, { status: 201 });
  };
  return { h, p, calls, fetch };
}
const flush = () => new Promise(resolve => setImmediate(resolve));

test("plan stays read-only, register uses the original declaration and only missing bodies", async () => {
  const { fetch, calls, p } = setup();
  const result = await Corgi.plan({ ...base, fetch });
  assert.deepEqual(result.projects[0], p);
  assert.equal(calls.length, 1);
  assert.deepEqual(JSON.parse(calls[0].body).projects, [JSON.parse(m.handshake())]);
  assert.ok(!calls[0].body.includes('"content":'));
  const registered = await Corgi.register({ ...base, fetch });
  assert.deepEqual(registered.projects[0].registration, receipt);
  assert.equal(calls.length, 3);
  assert.equal(calls[2].url, base.endpoint + "/v1/projects/" + p.id + "/registrations");
  assert.equal(calls[2].body, m.register(p.missing));
  const body = JSON.parse(calls[2].body);
  assert.equal(body.resources.length, 5);
  assert.equal(body.resources.filter(r => r.content).length, 4);
  assert.equal(body.agents.length, 3);
  assert.ok(calls.every(c => c.method === "POST" && c.headers.Authorization === "Bearer K"));
});

test("auto can request agents without missing resources, retains pending and optional status", async t => {
  const { fetch, calls, p } = setup();
  p.missing = [];
  const client = Corgi.connect({ ...base, fetch });
  t.after(() => client.close());
  const agent = client.agent("invoice-writer");
  await flush();
  assert.equal(calls.length, 2);
  assert.equal(calls[1].body, m.register([]));
  assert.equal(client.project().status().receipt.registrationId, "reg_first");
  assert.equal(agent.status().required, false);
  assert.equal(agent.status().registration, "pending_review");
  assert.equal(agent.status().item.itemId, "item_2");
  assert.equal(agent.status().requirementHash, m.agents[2].requirementHash);
  assert.equal(await agent.waitUntilAvailable({ timeout: 5 }), false);
  await assert.rejects(agent.send({ invoice: "example" }), AgentUnavailableError);
  await assert.rejects(client.project().listAgents(), { code: "permission_denied" });
  assert.equal(calls.length, 2);
});

test("verify-only, pending and rejected declarations never auto-submit", async t => {
  for (const state of ["verify-only", "pending_review", "rejected"]) {
    const { fetch, calls, p } = setup();
    const options = { ...base, fetch };
    if (state === "verify-only") {
      options.registration = state;
      await assert.rejects(Corgi.register(options), { category: "ConfigurationError" });
    } else {
      p.missing = [];
      for (const a of p.agents) a.registration = state;
    }
    const client = Corgi.connect(options);
    t.after(() => client.close());
    await flush();
    assert.equal(calls.length, 1);
    assert.equal(client.agent("invoice-reader").status().reason,
      state === "verify-only" ? "unassigned" : state);
  }
});

test("hybrid requires discovery, keeps distinct names, and rejects ambiguous bindings", async () => {
  const { fetch, calls, p } = setup();
  const options = { ...base, fetch, source: "hybrid" };
  await assert.rejects(Corgi.plan(options), { code: "permission_denied" });
  assert.equal(JSON.parse(calls[0].body).projects[0].source, "hybrid");
  p.permissions.actions.push("discover");
  p.agents.push(row("extra"));
  assert.equal((await Corgi.plan(options)).projects[0].agents.length, 4);
  await assert.rejects(Corgi.plan({ ...base, fetch }), { code: "invalid_handshake" });
  p.agents.push({ ...row("extra"), bindingId: "bind_demo", bindingRevision: 2 });
  await assert.rejects(Corgi.plan(options), { code: "version_conflict" });
});

test("consumer export is pinned to identity, project and revision", async () => {
  const { fetch, p } = setup();
  const options = { ...base, fetch, manifest: fixture("export.json") };
  const exported = Corgi.validate(options.manifest);
  p.id = exported.project.id;
  p.missing = [];
  p.permissions.actions = ["invoke"];
  p.agents = [row("invoice-reviewer")];
  await assert.rejects(Corgi.plan(options), { code: "access_client_mismatch" });
  p.accessClient = exported.accessClient;
  Object.assign(p.agents[0], { bindingId: "bind_review", bindingRevision: 6 });
  await assert.rejects(Corgi.plan(options), { code: "version_conflict" });
  p.agents[0].bindingRevision = 7;
  assert.equal((await Corgi.plan(options)).projects[0].agents[0].bindingRevision, 7);
  p.slug = "other";
  await assert.rejects(Corgi.plan(options), { code: "project_inaccessible" });
});

test("never send a body for a forged missing index or missing action", async () => {
  const { fetch, calls, p } = setup();
  p.permissions.actions = ["requestAgent"];
  await assert.rejects(Corgi.register({ ...base, fetch }), { code: "permission_denied" });
  p.permissions.actions.push("registerSkill");
  p.missing = [{ ...p.missing[0], name: "other.skill" }];
  await assert.rejects(Corgi.register({ ...base, fetch }), { code: "invalid_missing" });
  assert.equal(calls.length, 2);
});

test("retry same registration bytes on transport failure and accept idempotent 200", async () => {
  const { fetch, calls } = setup();
  const submissions = [];
  const result = await Corgi.register({ ...base, backoffMs: 1, fetch: async (url, init) => {
    if (url.endsWith("/handshake")) return fetch(url, init);
    submissions.push(init.body);
    if (submissions.length === 1) throw Error("network");
    if (submissions.length === 2) return new Response("", { status: 503 });
    return Response.json(receipt);
  }});
  assert.equal(calls.length, 1);
  assert.equal(submissions.length, 3);
  assert.equal(new Set(submissions).size, 1);
  assert.equal(result.projects[0].registration.registrationId, "reg_first");
});

test("error metadata and Retry-After survive maxAttempts=1", async () => {
  let count = 0;
  const error = { ...problem, code: "rate_limited", retryable: true, retryAfter: 4, reasons: ["limit"] };
  await assert.rejects(Corgi.plan({ ...base, maxAttempts: 1, fetch: async () => {
    count++;
    return Response.json({ error }, { status: 429, headers: { "Retry-After": "7" } });
  }}), { ...error, category: "RateLimitError", retryAfter: 7 });
  assert.equal(count, 1);
});

test("abort during backoff and close during upload release timers and ignore late replies", async t => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const ctrl = new AbortController();
  let count = 0;
  const pending = assert.rejects(Corgi.plan({ ...base, fetch: async () => {
    count++;
    return new Response("", { status: 503, headers: { "Retry-After": "10" } });
  }}, ctrl.signal), { name: "AbortError" });
  await flush();
  t.mock.timers.tick(9999);
  await flush();
  assert.equal(count, 1);
  ctrl.abort();
  await pending;
  let signal, resolve;
  const { fetch } = setup();
  const client = Corgi.connect({ ...base, fetch: async (url, init) => {
    if (url.endsWith("/handshake")) return fetch(url, init);
    signal = init.signal;
    return new Promise(r => { resolve = r; });
  }});
  await flush();
  const agent = client.agent("invoice-reader");
  const waiter = new AbortController();
  const wait = assert.rejects(agent.waitUntilReady({ timeout: 500, signal: waiter.signal }), { name: "AbortError" });
  waiter.abort();
  await wait;
  assert.equal(signal.aborted, false);
  await client.close();
  assert.ok(signal.aborted);
  resolve(Response.json(receipt));
  await flush();
  t.mock.timers.tick(60000);
  assert.equal(client.project().status().receipt, undefined);
  assert.equal(count, 1);
});

test("three approved bindings are available independently of the fourth demand", async t => {
  const { fetch, calls, p } = setup();
  p.permissions.actions = ["invoke"];
  p.missing = [];
  const agents = ["one", "two", "three", "four"].map(name => ({ name }));
  p.agents = agents.slice(0, 3).map(({ name }) => ({
    ...row(name), error: undefined, bindingId: "bind_" + name, bindingRevision: 1,
    enabled: true, online: "online", available: true, ready: true,
    observedAt: new Date().toISOString(), onlineValidUntil: new Date(Date.now() + 30000).toISOString(),
    statusValidUntil: new Date(Date.now() + 90000).toISOString(),
  }));
  const client = Corgi.connect({ ...base, fetch,
    manifest: { manifestVersion: "1.0", project: p.slug, agents } });
  t.after(() => client.close());
  await flush();
  assert.deepEqual(client.project().status().agents.map(a => a.name), agents.map(a => a.name));
  for (const { name } of agents) {
    const agent = client.agent(name);
    assert.ok(agent.status().requirementHash);
    assert.equal(agent.isAvailable(), name !== "four");
  }
  assert.ok(await client.agent("one").waitUntilReady({ timeout: 100 }));
  assert.equal(await client.waitUntilAvailable({ timeout: 5 }), false);
  await assert.rejects(client.agent("four").send("demo"), AgentUnavailableError);
  assert.equal(client.agent("four").status().reason, "unassigned");
  assert.equal(client.agent("one").status().bindingRevision, 1);
  assert.equal(calls.length, 1);
});

test("401 clears every project and preserves the Gateway problem", async t => {
  const { fetch, h } = setup();
  const error = { ...problem, code: "credential_suspended" };
  const client = Corgi.connect({ endpoint: base.endpoint, apiKey: base.apiKey,
    projects: [{ manifest, registration: "verify-only" }, "other"],
    fetch: async (url, init) => {
      if (JSON.parse(init.body).projects[0].ref === "other")
        return Response.json({ error }, { status: 401 });
      return fetch(url, init);
    }});
  t.after(() => client.close());
  await flush();
  assert.equal(client.status().state, "UNAUTHORIZED");
  assert.equal(client.project(h.projects[0].slug).status().project, undefined);
  await assert.rejects(client.waitUntilAvailable({ timeout: 500 }), {
    ...error, category: "AuthenticationError",
  });
});

test("a transport ignoring abort still hits the per-attempt deadline", async () => {
  let signal;
  await assert.rejects(Corgi.plan({ ...base, timeoutMs: 10, maxAttempts: 1, fetch: (_, init) => {
    signal = init.signal;
    return new Promise(() => {});
  }}), { category: "TransportError", retryable: true });
  assert.equal(signal.aborted, true);
});
