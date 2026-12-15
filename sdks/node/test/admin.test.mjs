import assert from "node:assert/strict";
import http from "node:http";
import { describe, it } from "node:test";
import { CorgiAdminClient, CorgiApiError, StaticTokenProvider } from "../dist/esm/admin/index.js";

function startMockServer(handler) {
  return new Promise((resolve, reject) => {
    const server = http.createServer(handler);
    server.on("error", reject);
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address();
      if (!addr || typeof addr === "string") {
        reject(new Error("Unexpected server address"));
        return;
      }
      resolve({
        server,
        baseUrl: `http://127.0.0.1:${addr.port}`,
        close: () => new Promise((res) => server.close(() => res())),
      });
    });
  });
}

async function readBody(req) {
  const chunks = [];
  for await (const chunk of req) {
    chunks.push(chunk);
  }
  return Buffer.concat(chunks).toString("utf8");
}

describe("CorgiAdminClient (Management Plane)", () => {
  it("supports session cookie loginWithToken, loginWithLdap, getSession, Origin header, and logout", async () => {
    const seenRequests = [];

    const mock = await startMockServer(async (req, res) => {
      const body = await readBody(req);
      seenRequests.push({
        method: req.method,
        url: req.url,
        cookie: req.headers.cookie,
        origin: req.headers.origin,
        body: body ? JSON.parse(body) : undefined,
      });

      if (req.method === "POST" && req.url === "/v1/admin/session") {
        res.writeHead(200, {
          "Content-Type": "application/json",
          "Set-Cookie": [
            "other_cookie=ignored; Path=/",
            "gateway_admin_session=sess-tok-123; Path=/v1/admin; HttpOnly; SameSite=Strict",
          ],
        });
        res.end(
          JSON.stringify({
            actor: { kind: "bootstrap", id: "bootstrap-1", role: "superadmin" },
            assignments: [],
          }),
        );
        return;
      }

      if (req.method === "POST" && req.url === "/v1/admin/session/ldap") {
        res.writeHead(200, {
          "Content-Type": "application/json",
          "Set-Cookie":
            "gateway_admin_session=ldap-sess-456; Path=/v1/admin; HttpOnly; SameSite=Strict",
        });
        res.end(
          JSON.stringify({
            actor: { kind: "human", id: "ldap:alice", role: "workspace admin" },
            assignments: [{ id: "a-1", role: "workspace admin", scope: { workspace_id: "ws-1" } }],
          }),
        );
        return;
      }

      if (req.method === "GET" && req.url === "/v1/admin/session") {
        if (!req.headers.cookie?.includes("gateway_admin_session=")) {
          res.writeHead(401, { "Content-Type": "application/json" });
          res.end(
            JSON.stringify({ error: { code: "unauthenticated", message: "Missing cookie" } }),
          );
          return;
        }
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end(
          JSON.stringify({
            actor: { kind: "human", id: "ldap:alice", role: "workspace admin" },
            assignments: [],
          }),
        );
        return;
      }

      if (req.method === "DELETE" && req.url === "/v1/admin/session") {
        res.writeHead(204);
        res.end();
        return;
      }

      res.writeHead(404);
      res.end();
    });

    try {
      const admin = new CorgiAdminClient({
        baseUrl: mock.baseUrl,
        origin: "https://admin.example.invalid",
        allowInsecureHttp: true,
      });

      const tokSession = await admin.loginWithToken("boot-secret", { reason: "initial setup" });
      assert.equal(tokSession.actor.id, "bootstrap-1");
      assert.equal(admin.sessionCookie, "sess-tok-123");
      assert.equal(seenRequests[0].origin, "https://admin.example.invalid");
      assert.deepEqual(seenRequests[0].body, {
        admin_token: "boot-secret",
        reason: "initial setup",
      });

      const ldapSession = await admin.loginWithLdap("alice", "s3cr3t");
      assert.equal(ldapSession.actor.id, "ldap:alice");
      assert.equal(admin.sessionCookie, "ldap-sess-456");

      const current = await admin.getSession();
      assert.equal(current.actor.id, "ldap:alice");
      assert.equal(seenRequests[2].cookie, "gateway_admin_session=ldap-sess-456");
      assert.equal(seenRequests[2].origin, "https://admin.example.invalid");

      await admin.logout();
      assert.equal(admin.sessionCookie, undefined);
      assert.equal(seenRequests[3].cookie, "gateway_admin_session=ldap-sess-456");

      // After logout, calling getSession fails because neither cookie nor tokenProvider is set
      await assert.rejects(
        () => admin.getSession(),
        (err) => err instanceof CorgiApiError && err.code === "missing_credentials",
      );
    } finally {
      await mock.close();
    }
  });

  it("manages consumers over Bearer auth", async () => {
    const mock = await startMockServer(async (req, res) => {
      assert.equal(req.headers.authorization, "Bearer admin-bearer");
      const rawBody = await readBody(req);
      const body = rawBody ? JSON.parse(rawBody) : undefined;

      const P = "/v1/admin/workspaces/ws-notes/projects/pr-notes";
      const json = (status, payload) => {
        res.writeHead(status, { "Content-Type": "application/json" });
        res.end(JSON.stringify(payload));
      };

      // Consumers
      if (req.method === "GET" && req.url === `${P}/consumers`) {
        return json(200, {
          consumers: [
            {
              consumer_id: "notes-web",
              issuer: "https://idp.example",
              client_id: "notes-web",
              enabled: true,
              actions: ["discover", "invoke", "read"],
              targets: ["notes-summary"],
            },
          ],
        });
      }
      if (req.method === "GET" && req.url === `${P}/consumers/notes-web`) {
        return json(200, {
          consumer_id: "notes-web",
          issuer: "https://idp.example",
          client_id: "notes-web",
          enabled: true,
          actions: ["discover", "invoke", "read"],
          targets: ["notes-summary"],
        });
      }
      if (req.method === "PUT" && req.url === `${P}/consumers/notes-web`) {
        return json(200, { consumer_id: "notes-web", ...body });
      }

      res.writeHead(404);
      res.end();
    });

    try {
      const admin = new CorgiAdminClient({
        baseUrl: mock.baseUrl,
        tokenProvider: new StaticTokenProvider("admin-bearer"),
        allowInsecureHttp: true,
      });

      // Consumers
      const consumers = await admin.listConsumers("ws-notes", "pr-notes");
      assert.equal(consumers.length, 1);
      const consumer = await admin.getConsumer("ws-notes", "pr-notes", "notes-web");
      assert.equal(consumer.consumer_id, "notes-web");
      const updatedConsumer = await admin.putConsumer("ws-notes", "pr-notes", "notes-web", {
        issuer: "https://idp.example",
        client_id: "notes-web",
        enabled: true,
        actions: ["discover", "invoke", "read", "resume", "cancel"],
        targets: ["notes-summary"],
      });
      assert.equal(updatedConsumer.actions.length, 5);
    } finally {
      await mock.close();
    }
  });
});

describe("Workspace key governance", () => {
  it("keeps a settings-only list distinct from actionable keys", async () => {
    const row = { id: "row-1", grants: [{ projectId: "A", enabled: true, actions: [], targets: [] }] };
    const client = new CorgiAdminClient({
      baseUrl: "https://example.invalid",
      tokenProvider: new StaticTokenProvider("test"),
      fetch: async () => Response.json({ items: [row], revision: 4 }),
    });
    const { items } = await client.listKeys("W");
    assert.deepEqual(items, [row]);
    assert.equal("lineageId" in items[0], false);
  });
  it("preserves revisions, grants, scoped requests and one-time issue and handover", async () => {
    const calls = [];
    const admin = new CorgiAdminClient({
      baseUrl: "https://example.invalid/service",
      tokenProvider: new StaticTokenProvider("test"),
      fetch: async (url, init) => {
        calls.push([
          init.method,
          url.slice("https://example.invalid/service/v1/admin/workspaces/W/".length),
          init.body && JSON.parse(init.body),
        ]);
        assert.ok(url.startsWith("https://example.invalid/service/v1/admin/workspaces/W/"));
        if (url.endsWith("/approve")) return Response.json({ id: "R", revision: 5 });
        if (url.endsWith("/issue"))
          return Response.json({ key: { lineageId: "L" }, token: "once" }, { status: 201 });
        if (url.endsWith("/claim")) return Response.json({ owner: "next", handoverState: "none" });
        return Response.json({ items: [], revision: 4 });
      },
    });
    const projectId = "prj_019b4a2e-7c12-7000-8000-123456789ab0";
    const grants = [projectId, projectId.slice(0, -1) + "1"].map((projectId) => ({
      projectId,
      enabled: true,
      actions: ["invoke"],
      targets: ["x"],
      createSubproject: false,
    }));
    const input = {
      name: "demo",
      environment: "non_prod",
      owner: "demo",
      owningTeam: "team",
      grants,
      revision: 4,
    };
    const action = { reason: "review", revision: 4 };
    const production = { ...input, environment: "prod" };
    const update = { enabled: false, revision: 4 };
    assert.equal((await admin.listKeys("W", "a/b")).revision, 4);
    await admin.createKey("W", input);
    await admin.getKey("W", "L");
    await admin.updateKey("W", "L", { revision: 4, grants });
    await admin.updateKey("W", "L", { revision: 4, description: null });
    await admin.rotateKey("W", "L", { revision: 4, overlapDays: 2 });
    await admin.suspendKey("W", "L", action);
    await admin.resumeKey("W", "L", action);
    await admin.revokeKey("W", "L", action);
    await admin.createKeyRequest("W", production);
    await admin.listKeyRequests("W", { status: "pending" });
    const approval = await admin.approveKeyRequest("W", "R", { revision: 4 });
    const issued = await admin.issueKeyRequest("W", approval.id, { revision: approval.revision });
    assert.equal(issued.token, "once");
    const claimed = await admin.claimKey("W", issued.key.lineageId, { revision: 6, owningTeam: "ops" });
    assert.deepEqual(claimed, { owner: "next", handoverState: "none" });
    await admin.rejectKeyRequest("W", "R2", action);
    await admin.getProjectAvailability("W", projectId);
    await admin.setProjectAvailability("W", projectId, update);
    await admin.getPublicationAvailability("W", projectId, "g");
    await admin.setPublicationAvailability("W", projectId, "g", update);
    await assert.rejects(
      admin.updateKey("W", "L", { revision: 4, grants: [...grants, grants[0]] }),
      /grants/,
    );
    await assert.rejects(admin.updateKey("W", "L", {}), /revision/);
    assert.deepEqual(calls, [
      ["GET", "api-keys?cursor=a%2Fb", undefined],
      ["POST", "api-keys", input],
      ["GET", "api-keys/L", undefined],
      ["PATCH", "api-keys/L", { revision: 4, grants }],
      ["PATCH", "api-keys/L", { revision: 4, description: null }],
      ["POST", "api-keys/L/rotate", { revision: 4, overlapDays: 2 }],
      ["POST", "api-keys/L/suspend", action],
      ["POST", "api-keys/L/resume", action],
      ["POST", "api-keys/L/revoke", action],
      ["POST", "key-requests", production],
      ["GET", "key-requests?status=pending", undefined],
      ["POST", "key-requests/R/approve", { revision: 4 }],
      ["POST", "key-requests/R/issue", { revision: 5 }],
      ["POST", "api-keys/L/claim", { revision: 6, owningTeam: "ops" }],
      ["POST", "key-requests/R2/reject", action],
      ["GET", `projects/${projectId}/availability`, undefined],
      ["PUT", `projects/${projectId}/availability`, update],
      ["GET", `projects/${projectId}/publications/g/availability`, undefined],
      ["PUT", `projects/${projectId}/publications/g/availability`, update],
    ]);
  });
  it("never retries a conflict or an uncertain claim", async () => {
    let count = 0;
    const admin = new CorgiAdminClient({
      baseUrl: "https://example.invalid",
      tokenProvider: new StaticTokenProvider("test"),
      fetch: async () => new Response(null, { status: ++count === 1 ? 409 : 503 }),
    });
    await assert.rejects(admin.updateKey("W", "L", { revision: 2 }), { statusCode: 409 });
    await assert.rejects(admin.claimKey("W", "L", { revision: 3 }), { statusCode: 503 });
    await assert.rejects(admin.issueKeyRequest("W", "R", { revision: 4 }), { statusCode: 503 });
    assert.equal(count, 3);
  });
});

it("CR11 manages Access Clients and shares identity only on explicit selection", async () => {
  const accessClient = "ac_reader";
  const actions = ["requestAgent", "registerSkill", "registerHarness"];
  const grants = [{ projectId: "P", enabled: true, actions, targets: [], createSubproject: false }];
  const item = { accessClient, name: "reader", enabled: true, grants };
  const calls = [];
  const admin = new CorgiAdminClient({
    baseUrl: "https://example.invalid/service",
    tokenProvider: new StaticTokenProvider("test"),
    fetch: async (url, init) => {
      const prefix = "https://example.invalid/service/v1/admin/workspaces/W%20A/";
      assert.ok(url.startsWith(prefix));
      const path = url.slice(prefix.length);
      const body = init.body && JSON.parse(init.body);
      calls.push([init.method, path, body]);
      if (path === "access-clients") return Response.json({ items: [item], revision: 4 });
      if (path === "access-clients/ac_reader") {
        if (body.revision !== 4) return new Response(null, { status: 409 });
        return Response.json({ ...body, accessClient, revision: 5 });
      }
      if (path === "api-keys") return Response.json({ key: { ...body, accessClient: body.accessClient ?? "ac_new" } });
      if (path === "api-keys/L") return Response.json({ accessClient });
      return Response.json(body);
    },
  });
  const ws = "W A";
  assert.deepEqual(await admin.listAccessClients(ws), { items: [item], revision: 4 });
  const config = { name: "reader", enabled: true, grants, revision: 4 };
  assert.deepEqual(await admin.putAccessClient(ws, accessClient, config), { ...item, revision: 5 });
  await assert.rejects(admin.putAccessClient(ws, accessClient, { ...config, revision: -1 }), /revision/);
  await assert.rejects(admin.putAccessClient(ws, accessClient, { ...config, grants: grants.concat(grants) }), /grants/);
  const stale = { ...config, revision: 3 };
  await assert.rejects(admin.putAccessClient(ws, accessClient, stale), { statusCode: 409 });
  const key = { name: "reader", owner: "demo", owningTeam: "team", environment: "non_prod", revision: 5, grants };
  assert.equal((await admin.createKey(ws, key)).key.accessClient, "ac_new");
  const shared = { ...key, revision: 6, accessClient };
  assert.equal((await admin.createKey(ws, shared)).key.accessClient, accessClient);
  assert.equal((await admin.getKey(ws, "L")).accessClient, accessClient);
  const request = { ...shared, revision: 7, environment: "prod" };
  assert.equal((await admin.createKeyRequest(ws, request)).accessClient, accessClient);
  const oauth = { accessClient, enabled: true, actions, targets: [], client_id: "reader" };
  assert.deepEqual(await admin.putConsumer(ws, "P", "reader", oauth), oauth);
  assert.deepEqual(calls, [
    ["GET", "access-clients", undefined],
    ["PUT", "access-clients/ac_reader", config],
    ["PUT", "access-clients/ac_reader", stale],
    ["POST", "api-keys", key],
    ["POST", "api-keys", shared],
    ["GET", "api-keys/L", undefined],
    ["POST", "key-requests", request],
    ["PUT", "projects/P/consumers/reader", oauth],
  ]);
});
