import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import test from "node:test";
import { Corgi } from "../dist/esm/index.js";
import { CorgiAdminClient, StaticTokenProvider } from "../dist/esm/admin/index.js";

const contracts = process.env.CORGI_CONTRACTS_DIR ?? fileURLToPath(new URL("../../../contracts", import.meta.url));
const vectors = name => JSON.parse(readFileSync(resolve(contracts, "../integration/testdata/subproject", name))).wire;
const wire = vectors("sp3.json");
const { id, parentProjectId, externalProjectId } = wire.rename.response;
const endpoint = "https://gateway.invalid";
const base = { endpoint, apiKey: "sample", ref: "testing", deferHandshake: true };
const flush = () => new Promise(resolve => setImmediate(resolve));

function transport(t, expected) {
  const calls = [];
  t.after(() => assert.deepEqual(calls, expected));
  return async (url, init) => {
    const name = expected[calls.length];
    calls.push(name);
    const row = wire[name];
    assert.equal(url, endpoint + row.path);
    assert.equal(init.method, row.method);
    assert.deepEqual(init.body && JSON.parse(init.body), row.body);
    assert.equal(init.headers.Authorization, row.path.startsWith("/v1/admin/") ? "Bearer admin" : "Bearer sample");
    if (init.body) assert.equal(init.headers["Content-Type"], "application/json");
    assert.equal(init.headers["Idempotency-Key"], undefined);
    return Response.json(row.response, { status: row.http });
  };
}

test("AC10–11 ordered duplicate and hidden rows, permission changes, conflict and archive without heartbeat", async t => {
  const fetch = transport(t, ["batch", "renameForbidden", "rename", "stale", "archiveForbidden", "archive"]);
  const client = Corgi.connect({ ...base, fetch });
  t.after(() => client.close());
  const parent = client.project();
  const query = ids => parent.subprojectStatuses(ids);
  for (const ids of [[], Array(101).fill(externalProjectId), ["bad/id"], new Array(2)])
    await assert.rejects(query(ids), { code: "invalid_request" });
  assert.deepEqual(await query(wire.batch.body.externalProjectIds), wire.batch.response);
  const rename = req => parent.renameSubproject(id, req);
  const archive = req => parent.archiveSubproject(id, req);
  await assert.rejects(rename(wire.renameInjection.body), { code: "invalid_request" });
  await assert.rejects(archive({ reason: " ", revision: 2 }), { code: "invalid_request" });
  await assert.rejects(rename(wire.rename.body), { statusCode: 403 });
  assert.deepEqual(await rename(wire.rename.body), wire.rename.response);
  await assert.rejects(rename(wire.stale.body), { code: "revision_conflict", retryable: false });
  await assert.rejects(archive(wire.archive.body), { statusCode: 403 });
  assert.deepEqual(await archive(wire.archive.body), wire.archive.response);
  await flush();
  assert.equal(client.status().projects.length, 1);
});

test("AC10 validates response identities, row count, hidden shape and index at the 100-row limit", async t => {
  const ids = Array(100).fill(externalProjectId);
  let results = ids.map((_, index) => ({ index, subproject: wire.rename.response }));
  const client = Corgi.connect({ ...base, fetch: async () => Response.json({ results }) });
  t.after(() => client.close());
  const query = () => client.project().subprojectStatuses(ids);
  assert.deepEqual(await query(), { results });
  for (const row of [{ ...results[0], index: 1 }, { ...results[0], error: wire.batch.response.results[1].error },
      { index: 0, subproject: { ...wire.rename.response, externalProjectId: "other" } }]) {
    results[0] = row;
    await assert.rejects(query(), { code: "invalid_response" });
  }
  results = [];
  await assert.rejects(query(), { code: "invalid_response" });
});

test("AC10–11 admin grants, independent revision, impact, cross-workspace denial and lifecycle", async t => {
  const fetch = transport(t, ["grantCreate", "grantList", "impact", "grantRevoke", "grantStale",
    "grantCrossWorkspace", "adminRename", "adminArchive"]);
  const admin = new CorgiAdminClient({ baseUrl: endpoint, tokenProvider: new StaticTokenProvider("admin"), fetch });
  const grant = await admin.createSubprojectGrant("demo", id, wire.grantCreate.body);
  assert.deepEqual(grant, wire.grantCreate.response);
  assert.deepEqual(await admin.listSubprojectGrants("demo", id), wire.grantList.response);
  assert.deepEqual(await admin.subprojectAccessImpact("demo", parentProjectId, grant.accessClient), wire.impact.response);
  const update = req => admin.updateSubprojectGrant("demo", id, grant.grantId, req);
  assert.throws(() => update(wire.grantIncomplete.body), TypeError);
  assert.deepEqual(await update(wire.grantRevoke.body), wire.grantRevoke.response);
  await assert.rejects(update(wire.grantStale.body), { code: "revision_conflict" });
  await assert.rejects(admin.createSubprojectGrant("demo", id, wire.grantCrossWorkspace.body),
    { code: "project_inaccessible" });
  assert.deepEqual(await admin.renameSubproject("demo", id, wire.adminRename.body), wire.adminRename.response);
  assert.deepEqual(await admin.archiveSubproject("demo", id, wire.adminArchive.body), wire.adminArchive.response);
});

test("AC13 explicit activation, per-row failures and replay without automatic retry", async t => {
  const fetch = transport(t, ["batchPreview", "batchApply", "applyReplay"]);
  const admin = new CorgiAdminClient({ baseUrl: endpoint, tokenProvider: new StaticTokenProvider("admin"), fetch });
  const preview = req => admin.previewSubprojectBindingsBatch("demo", req);
  const apply = req => admin.applySubprojectBindingsBatch("demo", req);
  const item = wire.batchPreview.body.items[0];
  for (const items of [[], Array(101).fill(item), wire.duplicateProject.body.items, [{ ...item, activate: undefined }]])
    assert.throws(() => preview({ items }), TypeError);
  assert.throws(() => apply(wire.missingBatchId.body), TypeError);
  assert.throws(() => apply({ ...wire.batchApply.body, items: [item] }), TypeError);
  assert.deepEqual(await preview(wire.batchPreview.body), wire.batchPreview.response);
  assert.deepEqual(await apply(wire.batchApply.body), wire.batchApply.response);
  assert.deepEqual(await apply(wire.applyReplay.body), wire.applyReplay.response);
});

test("independent accessClient stays on its own project through preview and confirmation", async () => {
  const sp2 = vectors("sp2.json");
  const accessClient = wire.grantCreate.body.accessClient;
  const calls = [];
  const admin = new CorgiAdminClient({ baseUrl: endpoint, tokenProvider: new StaticTokenProvider("admin"),
    fetch: async (_, init) => {
      calls.push(JSON.parse(init.body));
      return Response.json([sp2.preview, sp2.apply, wire.batchPreview, wire.batchApply][calls.length - 1].response);
    } });
  const single = { ...sp2.preview.body, accessClient };
  const preview = await admin.previewSubprojectBindings("demo", single);
  const confirmed = { ...single, previewHash: preview.previewHash };
  await admin.applySubprojectBindings("demo", confirmed);
  const items = wire.batchPreview.body.items.map((item, i) => i === 1 ? { ...item, accessClient } : item);
  const batch = await admin.previewSubprojectBindingsBatch("demo", { items });
  const apply = { batchId: batch.batchId,
    items: items.map((item, i) => ({ ...item, previewHash: batch.results[i].result.previewHash })) };
  await admin.applySubprojectBindingsBatch("demo", apply);
  assert.throws(() => admin.previewSubprojectBindings("demo", { ...single, accessClient: " " }), TypeError);
  assert.deepEqual(calls, [single, confirmed, { items }, apply]);
});
