import assert from "node:assert/strict";
import http from "node:http";
import { describe, it } from "node:test";
import {
  CorgiAdminClient,
  CorgiApiError,
  StaticTokenProvider,
} from "../dist/esm/admin/index.js";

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
          res.end(JSON.stringify({ error: { code: "unauthenticated", message: "Missing cookie" } }));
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

  it("manages consumers, project keys, and key requests over Bearer auth", async () => {
    const calls = [];

    const sampleKey = {
      id: "key-1",
      workspace_id: "ws-notes",
      project_id: "pr-notes",
      name: "qa-key",
      created_at: "2026-01-01T00:00:00Z",
      expires_at: "2026-01-31T00:00:00Z",
      revoked_at: null,
      last_used_at: null,
      lineage_id: "key-1",
      supersedes_key_id: null,
      revoke_after: null,
      environment: "non_prod",
      owner_actor_id: "ldap:alice",
      owning_team: "notes",
      description: "QA backend",
      status: "active",
      suspended_reason: null,
      handover_state: "none",
      rate_limit_rps: 10,
      max_concurrency: 2,
    };

    const sampleKeyReq = {
      id: "req-1",
      workspace_id: "ws-notes",
      project_id: "pr-notes",
      name: "prod-key",
      environment: "prod",
      owner_actor_id: "ldap:alice",
      owning_team: "notes",
      description: "Prod backend",
      expires_at: null,
      replaces_lineage_id: null,
      status: "pending",
      requested_by: "ldap:alice",
      decided_by: null,
      decided_at: null,
      reason: null,
      request_expires_at: "2026-01-08T00:00:00Z",
      key_id: null,
    };

    const mock = await startMockServer(async (req, res) => {
      assert.equal(req.headers.authorization, "Bearer admin-bearer");
      const rawBody = await readBody(req);
      const body = rawBody ? JSON.parse(rawBody) : undefined;
      calls.push({ method: req.method, url: req.url, body });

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

      // Keys
      if (req.method === "GET" && req.url === `${P}/keys`) {
        return json(200, { keys: [sampleKey] });
      }
      if (req.method === "POST" && req.url === `${P}/keys`) {
        return json(201, { key: sampleKey, token: "gw_project_secret_1" });
      }
      if (req.method === "PATCH" && req.url === `${P}/keys/key-1`) {
        return json(200, { ...sampleKey, ...body });
      }
      if (req.method === "POST" && req.url === `${P}/keys/key-1/rotate`) {
        return json(201, {
          key: { ...sampleKey, id: "key-2", supersedes_key_id: "key-1" },
          token: "gw_project_secret_2",
        });
      }
      if (req.method === "POST" && req.url === `${P}/keys/key-1/suspend`) {
        return json(200, { ...sampleKey, status: "suspended", suspended_reason: body.reason });
      }
      if (req.method === "POST" && req.url === `${P}/keys/key-1/resume`) {
        return json(200, { ...sampleKey, status: "active", suspended_reason: null });
      }
      if (req.method === "POST" && req.url === `${P}/keys/key-1/claim`) {
        return json(200, { ...sampleKey, owning_team: body.owning_team ?? sampleKey.owning_team });
      }
      if (req.method === "DELETE" && req.url === `${P}/keys/key-1`) {
        res.writeHead(204);
        res.end();
        return;
      }

      // Key Requests
      if (req.method === "POST" && req.url === `${P}/key-requests`) {
        return json(201, sampleKeyReq);
      }
      if (req.method === "GET" && req.url.startsWith("/v1/admin/key-requests?")) {
        return json(200, { requests: [sampleKeyReq] });
      }
      if (req.method === "POST" && req.url === `${P}/key-requests/req-1/approve`) {
        return json(200, { ...sampleKeyReq, status: "approved", decided_by: "ldap:bob" });
      }
      if (req.method === "POST" && req.url === `${P}/key-requests/req-1/reject`) {
        return json(200, { ...sampleKeyReq, status: "rejected", reason: body.reason });
      }
      if (req.method === "POST" && req.url === `${P}/key-requests/req-1/issue`) {
        return json(201, {
          key: { ...sampleKey, id: "prod-key-1", environment: "prod" },
          token: "gw_project_prod_secret",
        });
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

      // Keys
      const keys = await admin.listKeys("ws-notes", "pr-notes");
      assert.equal(keys.length, 1);
      const created = await admin.createKey("ws-notes", "pr-notes", {
        name: "qa-key",
        environment: "non_prod",
        owner_actor_id: "ldap:alice",
        owning_team: "notes",
      });
      assert.equal(created.token, "gw_project_secret_1");
      const patched = await admin.updateKey("ws-notes", "pr-notes", "key-1", {
        rate_limit_rps: 25,
      });
      assert.equal(patched.rate_limit_rps, 25);
      const rotated = await admin.rotateKey("ws-notes", "pr-notes", "key-1", { overlap_days: 7 });
      assert.equal(rotated.key.id, "key-2");
      assert.equal(rotated.token, "gw_project_secret_2");
      const suspended = await admin.suspendKey("ws-notes", "pr-notes", "key-1", "incident");
      assert.equal(suspended.status, "suspended");
      assert.equal(suspended.suspended_reason, "incident");
      const resumed = await admin.resumeKey("ws-notes", "pr-notes", "key-1", "resolved");
      assert.equal(resumed.status, "active");
      const claimed = await admin.claimKey("ws-notes", "pr-notes", "key-1", {
        owning_team: "platform",
      });
      assert.equal(claimed.owning_team, "platform");
      await admin.deleteKey("ws-notes", "pr-notes", "key-1");

      // Key Requests
      const createdReq = await admin.createKeyRequest("ws-notes", "pr-notes", {
        name: "prod-key",
        environment: "prod",
        owner_actor_id: "ldap:alice",
        owning_team: "notes",
      });
      assert.equal(createdReq.id, "req-1");

      const listedReqs = await admin.listKeyRequests({
        workspaceId: "ws-notes",
        projectId: "pr-notes",
        status: "pending",
      });
      assert.equal(listedReqs.length, 1);
      assert.ok(
        calls.some(
          (c) =>
            c.url === "/v1/admin/key-requests?workspace_id=ws-notes&project_id=pr-notes&status=pending",
        ),
      );

      const approved = await admin.approveKeyRequest("ws-notes", "pr-notes", "req-1", "LGTM");
      assert.equal(approved.status, "approved");

      const rejected = await admin.rejectKeyRequest("ws-notes", "pr-notes", "req-1", "wrong scope");
      assert.equal(rejected.status, "rejected");

      const issued = await admin.issueKeyRequest("ws-notes", "pr-notes", "req-1");
      assert.equal(issued.key.environment, "prod");
      assert.equal(issued.token, "gw_project_prod_secret");
    } finally {
      await mock.close();
    }
  });
});
