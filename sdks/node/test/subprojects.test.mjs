import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { Corgi, CorgiApiError } from "../dist/esm/index.js";
import { CorgiAdminClient, StaticTokenProvider } from "../dist/esm/admin/index.js";

const { wire } = JSON.parse(readFileSync(new URL("../../../integration/testdata/subproject/cases.json", import.meta.url)));
const endpoint = "https://gateway.invalid/prefix";
const { body, response: child } = wire.createWorkspace;
const result = row => Response.json(row.response, { status: row.http, headers: row.responseHeaders });

function connect(t, handle, maxRetries = 0) {
  let handshakes = 0;
  const client = Corgi.connect({ endpoint, apiKey: "sample", ref: "testing",
    retryPolicy: { maxRetries, initialBackoffMs: 0 },
    fetch: async (url, init) => {
      assert.equal(init.headers.Authorization, "Bearer sample");
      assert.equal(init.redirect, "manual");
      if (url === endpoint + "/v1/handshake") {
        handshakes++;
        assert.deepEqual(JSON.parse(init.body), wire.parentHello.body);
        return result(wire.parentHello);
      }
      assert.ok(url.startsWith(endpoint));
      return handle(url.slice(endpoint.length), init);
    } });
  t.after(async () => {
    await client.close();
    assert.ok(handshakes <= 1);
  });
  return client.project();
}

test("SP1 creates, replays and looks up exact external IDs, including pure dots", async t => {
  let row;
  const parent = connect(t, (path, init) => {
    assert.equal(init.method, row.method);
    assert.equal(path.replace(child.parentProjectId, "testing"), row.path);
    if (init.method === "POST") {
      assert.deepEqual(JSON.parse(init.body), row.body);
      assert.equal(init.headers["Idempotency-Key"], row.headers["Idempotency-Key"]);
    }
    return result(row);
  });
  for (row of [wire.createWorkspace, wire.replay, wire.createProject, wire.dot,
      wire.doubleDot, wire.caseDistinct, wire.maxLength]) {
    assert.deepEqual(await parent.createSubproject(row.body, {
      idempotencyKey: row.headers["Idempotency-Key"],
    }), row.response);
  }
  row = wire.list;
  assert.deepEqual(await parent.subproject(".."), wire.doubleDot.response);
  for (row of [wire.detail, wire.independent])
    assert.deepEqual(await parent.getSubproject(child.id), row.response);
});

test("SP1 rejects invalid and injected fields locally", async t => {
  let calls = 0;
  const parent = connect(t, () => calls++);
  for (const [name, row] of Object.entries(wire)) {
    if (row.http === 400 && row.path === wire.createWorkspace.path && name !== "missingKey")
      await assert.rejects(parent.createSubproject(row.body), { code: "invalid_request" }, name);
  }
  for (const promise of [parent.createSubproject(body, { idempotencyKey: "" }),
    parent.createSubproject({ ...body, name: "測".repeat(86) }), parent.subproject("a/b"),
    parent.getSubproject(".."), parent.listSubprojects({ limit: 101 })])
    await assert.rejects(promise, { code: "invalid_request" });
  assert.equal(calls, 0);
});

test("SP1 empty exact result and cursor encoding", async t => {
  const parent = connect(t, path => {
    const query = new URL(endpoint + path).searchParams;
    if (query.has("cursor")) {
      assert.deepEqual(Object.fromEntries(query), { status: child.status, limit: "100", cursor: "+/x=" });
      return Response.json({ subprojects: [child], nextCursor: "next" });
    }
    assert.equal(query.get("externalProjectId"), "Invisible");
    return Response.json({ subprojects: [], nextCursor: null });
  });
  assert.equal(await parent.subproject("Invisible"), undefined);
  const page = await parent.listSubprojects({ status: child.status, limit: 100, cursor: "+/x=" });
  assert.equal(page.nextCursor, "next");
});

test("SP1 retries lost fetch, dropped 201 body and 429 with one generated key and frozen request", async t => {
  const attempts = [];
  const input = { ...body };
  const parent = connect(t, (path, init) => {
    attempts.push([path, init.headers["Idempotency-Key"], init.body]);
    input.name = "changed";
    if (attempts.length === 1) throw new TypeError("fetch failed");
    if (attempts.length === 2) return new Response(new ReadableStream({
      start(controller) { controller.error(new TypeError("terminated")); },
    }), { status: 201 });
    if (attempts.length === 3) return result({ ...wire.rate_limited, responseHeaders: { "Retry-After": "0" } });
    return result(wire.replay);
  }, 3);
  assert.deepEqual(await parent.createSubproject(input), child);
  assert.equal(attempts.length, 4);
  assert.ok(attempts[0][1]);
  assert.deepEqual(JSON.parse(attempts[0][2]), body);
  for (const attempt of attempts) assert.deepEqual(attempt, attempts[0]);
});

test("SP1 preserves HTTP errors, external ID and Retry-After without replaying definitive failures", async t => {
  for (const name of ["forbidden", "invalid_state", "subproject_limit_exceeded", "rate_limited",
      "idempotency_conflict", "external_project_id_conflict", "credential_suspended", "unauthenticated"]) {
    const row = wire[name];
    let calls = 0;
    const parent = connect(t, () => { calls++; return result(row); }, row.http === 429 ? 0 : 3);
    await assert.rejects(parent.createSubproject(row.body), error => {
      assert.ok(error instanceof CorgiApiError);
      assert.equal(error.code, row.response.error.code);
      assert.equal(error.statusCode, row.http);
      assert.equal(error.externalProjectId, row.body.externalProjectId);
      assert.equal(error.retryable, row.http === 429);
      assert.equal(error.retryAfterSeconds, row.http === 429 ? 12 : undefined);
      return true;
    });
    assert.equal(calls, 1);
  }
});

test("SP1 child denials are indistinguishable and leave the parent usable", async t => {
  let row;
  const parent = connect(t, () => result(row));
  for (row of [wire.wrongParent, wire.missing, wire.denied, wire.otherClient])
    await assert.rejects(parent.getSubproject(row.path.split("/").at(-1)),
      { code: "project_inaccessible", statusCode: 404, retryable: false });
  row = wire.detail;
  assert.deepEqual(await parent.getSubproject(child.id), row.response);
});

test("SP1 admin overview, paired policy, independent client revision and non-replayed writes", async () => {
  const calls = [];
  const overview = { revision: 1, limit: 100, activeCount: 1, pendingCount: 1,
    latestRejection: { at: "2026-01-01T00:00:00Z", code: "forbidden" },
    clients: [{ accessClient: "ac_erp", name: "ERP", createSubproject: false, rateLimit: 10, revision: 3 }],
    subprojects: [{ ...child, workspaceId: "demo", accessClient: "ac_erp",
      createdAt: "2026-01-01T00:00:00Z", lastUsedAt: null }] };
  const saved = { revision: 2, auditId: "audit" };
  const admin = new CorgiAdminClient({ baseUrl: endpoint, tokenProvider: new StaticTokenProvider("admin"),
    fetch: async (url, init) => {
      assert.equal(init.headers.Authorization, "Bearer admin");
      calls.push([init.method, url, init.body && JSON.parse(init.body)]);
      if (calls.length === 4) return result(wire.stale);
      if (calls.length === 5) return new Response("", { status: 503 });
      return Response.json(init.method === "GET" ? overview : saved);
    } });
  const root = endpoint + "/v1/admin/workspaces/demo";
  const project = root + "/projects/" + child.parentProjectId;
  const policy = { revision: 1, limit: 110, accessClient: "ac_erp", createSubproject: false };
  const rate = { revision: 3, rateLimit: 20 };
  const update = req => admin.updateSubprojectPolicy("demo", child.parentProjectId, req);
  assert.deepEqual(await admin.listSubprojects("demo", child.parentProjectId), overview);
  assert.deepEqual(await update(policy), saved);
  assert.deepEqual(await admin.updateSubprojectRateLimit("demo", "ac_erp", rate), saved);
  assert.deepEqual(calls, [["GET", project + "/subprojects", undefined],
    ["PATCH", project + "/subproject-policy", policy],
    ["PATCH", root + "/access-clients/ac_erp/subproject-policy", rate]]);
  await assert.rejects(update(policy), { code: "revision_conflict" });
  await assert.rejects(update(policy), { statusCode: 503 });
  for (const req of [{}, { accessClient: "ac_erp" }, { createSubproject: true }, { limit: 0 },
      { limit: 10, revision: 0 }]) assert.throws(() => update({ revision: 1, ...req }), TypeError);
  assert.throws(() => admin.updateSubprojectRateLimit("demo", "ac_erp", { ...rate, rateLimit: -1 }), TypeError);
  assert.equal(calls.length, 5);
});

test("SP1 rejects mismatched identity, invalid response and cancellation without replay", async t => {
  let calls = 0;
  const parent = connect(t, () => {
    calls++;
    return calls === 1 ? result(wire.caseDistinct) : Response.json({});
  }, 3);
  await assert.rejects(parent.createSubproject(body), { code: "invalid_response", externalProjectId: body.externalProjectId });
  await assert.rejects(parent.getSubproject(child.id), { code: "invalid_response" });
  await assert.rejects(parent.createSubproject(body, { signal: AbortSignal.abort() }), { name: "AbortError" });
  assert.equal(calls, 2);
});
