import assert from "node:assert/strict";
import http from "node:http";
import { describe, it } from "node:test";
import {
  CorgiApiError,
  CorgiClient,
  OAuthClientCredentialsProvider,
  StaticTokenProvider,
  parseApiError,
} from "../dist/esm/index.js";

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

describe("CorgiClient & AgentClient (Execution Plane)", () => {
  it("lists agents with pagination and deployment prefix", async () => {
    const requests = [];
    const mock = await startMockServer((req, res) => {
      requests.push({ url: req.url, auth: req.headers.authorization, accept: req.headers.accept });
      const parsed = new URL(req.url, "http://127.0.0.1");
      if (parsed.pathname === "/corgi/v1/agents") {
        const cursor = parsed.searchParams.get("cursor");
        res.writeHead(200, { "Content-Type": "application/json" });
        if (!cursor) {
          res.end(
            JSON.stringify({
              items: [
                {
                  alias: "summary",
                  card_url: `${mock.baseUrl}/corgi/agents/summary/.well-known/agent-card.json`,
                },
              ],
              next_cursor: "page-2",
            }),
          );
        } else {
          res.end(
            JSON.stringify({
              items: [
                {
                  alias: "translator",
                  card_url: `${mock.baseUrl}/corgi/agents/translator/.well-known/agent-card.json`,
                },
              ],
            }),
          );
        }
        return;
      }
      res.writeHead(404);
      res.end();
    });

    try {
      const client = new CorgiClient({
        baseUrl: `${mock.baseUrl}/corgi`,
        tokenProvider: new StaticTokenProvider("svc-token-1"),
        allowInsecureHttp: true,
      });

      const page1 = await client.listAgents();
      assert.equal(page1.items.length, 1);
      assert.equal(page1.items[0].alias, "summary");
      assert.equal(
        page1.items[0].cardUrl,
        `${mock.baseUrl}/corgi/agents/summary/.well-known/agent-card.json`,
      );
      assert.equal(page1.nextCursor, "page-2");

      const page2 = await client.listAgents(page1.nextCursor);
      assert.equal(page2.items.length, 1);
      assert.equal(page2.items[0].alias, "translator");
      assert.equal(page2.nextCursor, undefined);

      assert.equal(requests[0].auth, "Bearer svc-token-1");
      assert.equal(requests[0].accept, "application/json");
      assert.equal(requests[1].url, "/corgi/v1/agents?cursor=page-2");
    } finally {
      await mock.close();
    }
  });

  it("discovers Agent Card without A2A-Version and enforces same-origin & HTTPS", async () => {
    let cardHeaders;
    const mock = await startMockServer((req, res) => {
      if (req.url === "/agents/good/.well-known/agent-card.json") {
        cardHeaders = req.headers;
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end(
          JSON.stringify({
            name: "good",
            version: "1.0.0",
            supportedInterfaces: [
              {
                url: `${mock.baseUrl}/agents/good/a2a`,
                protocolBinding: "JSONRPC",
                protocolVersion: "1.0",
              },
              {
                url: `${mock.baseUrl}/agents/good/http`,
                protocolBinding: "HTTP+JSON",
                protocolVersion: "1.0",
              },
            ],
          }),
        );
        return;
      }
      if (req.url === "/agents/evil/.well-known/agent-card.json") {
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end(
          JSON.stringify({
            name: "evil",
            version: "1.0.0",
            supportedInterfaces: [
              {
                url: "http://evil.example.invalid/agents/evil/http",
                protocolBinding: "HTTP+JSON",
                protocolVersion: "1.0",
              },
            ],
          }),
        );
        return;
      }
      if (req.url === "/agents/userinfo/.well-known/agent-card.json") {
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end(
          JSON.stringify({
            name: "userinfo",
            version: "1.0.0",
            supportedInterfaces: [
              {
                url: mock.baseUrl.replace("http://", "http://user:pass@") + "/agents/userinfo/http",
                protocolBinding: "HTTP+JSON",
                protocolVersion: "1.0",
              },
            ],
          }),
        );
        return;
      }
      res.writeHead(404);
      res.end();
    });

    try {
      // HTTPS enforced by default
      assert.throws(
        () =>
          new CorgiClient({
            baseUrl: mock.baseUrl,
            tokenProvider: new StaticTokenProvider("t"),
          }),
        (err) => err instanceof CorgiApiError && err.code === "insecure_url",
      );

      // Works without baseUrl via fromCardUrl
      const client = new CorgiClient({
        tokenProvider: new StaticTokenProvider("card-token"),
        allowInsecureHttp: true,
      });

      const goodAgent = client.fromCardUrl(
        `${mock.baseUrl}/agents/good/.well-known/agent-card.json`,
      );
      const card = await goodAgent.discoverCard();
      assert.equal(card.name, "good");
      assert.equal(goodAgent.httpBaseUrl, `${mock.baseUrl}/agents/good/http`);
      assert.equal(cardHeaders.authorization, "Bearer card-token");
      assert.equal(cardHeaders.accept, "application/json");
      assert.equal(cardHeaders["a2a-version"], undefined);

      // Cross-origin interface URL rejected
      const evilAgent = client.fromCardUrl(
        `${mock.baseUrl}/agents/evil/.well-known/agent-card.json`,
      );
      await assert.rejects(
        () => evilAgent.discoverCard(),
        (err) => err instanceof CorgiApiError && err.code === "origin_mismatch",
      );

      // Userinfo in interface URL rejected
      const userinfoAgent = client.fromCardUrl(
        `${mock.baseUrl}/agents/userinfo/.well-known/agent-card.json`,
      );
      await assert.rejects(
        () => userinfoAgent.discoverCard(),
        (err) => err instanceof CorgiApiError && err.code === "invalid_url",
      );
    } finally {
      await mock.close();
    }
  });

  it("reuses auto-generated messageId across 429 Retry-After & 503 retries and never retries 4xx/-32602", async () => {
    const receivedMessageIds = [];
    let attempt = 0;
    let nonRetryCalls = 0;

    const mock = await startMockServer(async (req, res) => {
      const body = await readBody(req);
      if (req.url === "/agents/retry/http/message:send") {
        attempt++;
        const parsed = JSON.parse(body);
        receivedMessageIds.push(parsed.message.messageId);
        assert.equal(req.headers["a2a-version"], "1.0");
        assert.equal(req.headers["content-type"], "application/a2a+json");
        assert.equal(req.headers["accept"], "application/a2a+json");

        if (attempt === 1) {
          res.writeHead(429, {
            "Content-Type": "application/json",
            "Retry-After": "1",
          });
          res.end(JSON.stringify({ error: { code: "rate_limited", message: "Slow down" } }));
          return;
        }
        if (attempt === 2) {
          res.writeHead(503, { "Content-Type": "application/json" });
          res.end(JSON.stringify({ error: { code: "unavailable", message: "Temporary" } }));
          return;
        }
        res.writeHead(200, { "Content-Type": "application/a2a+json" });
        res.end(
          JSON.stringify({
            task: {
              id: "task-1",
              contextId: "ctx-1",
              status: { state: "TASK_STATE_SUBMITTED" },
            },
          }),
        );
        return;
      }

      if (req.url === "/agents/bad/http/message:send") {
        nonRetryCalls++;
        res.writeHead(400, { "Content-Type": "application/a2a+json" });
        res.end(JSON.stringify({ code: -32602, message: "Duplicate messageId with different input" }));
        return;
      }

      if (req.url === "/agents/conflict/http/message:send") {
        nonRetryCalls++;
        res.writeHead(409, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ error: { code: "invalid_state", message: "Conflict" } }));
        return;
      }

      res.writeHead(404);
      res.end();
    });

    try {
      const client = new CorgiClient({
        baseUrl: mock.baseUrl,
        tokenProvider: new StaticTokenProvider("svc-key"),
        allowInsecureHttp: true,
        retryPolicy: { maxRetries: 3, initialBackoffMs: 20, maxBackoffMs: 100, jitter: false },
      });

      const start = Date.now();
      const sent = await client.agent("retry").sendMessage({
        message: { parts: [{ data: { text: "hello" } }] },
        configuration: { returnImmediately: true },
      });
      const elapsed = Date.now() - start;

      assert.equal(sent.task?.id, "task-1");
      assert.equal(receivedMessageIds.length, 3);
      // Must be valid UUID v4 and identical across all retries
      assert.match(
        receivedMessageIds[0],
        /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i,
      );
      assert.equal(receivedMessageIds[1], receivedMessageIds[0]);
      assert.equal(receivedMessageIds[2], receivedMessageIds[0]);
      // Respects Retry-After: 1 (>= 900ms tolerance)
      assert.ok(elapsed >= 900, `Expected Retry-After delay >= 900ms, got ${elapsed}ms`);

      // Never retries A2A -32602
      nonRetryCalls = 0;
      await assert.rejects(
        () =>
          client.agent("bad").sendMessage({
            message: { messageId: "fixed-1", parts: [{ data: { text: "bad" } }] },
          }),
        (err) =>
          err instanceof CorgiApiError &&
          err.statusCode === 400 &&
          err.code === "-32602" &&
          err.rpcCode === -32602 &&
          err.retryable === false,
      );
      assert.equal(nonRetryCalls, 1);

      // Never retries 409
      nonRetryCalls = 0;
      await assert.rejects(
        () =>
          client.agent("conflict").sendMessage({
            message: { messageId: "fixed-2", parts: [{ data: { text: "conflict" } }] },
          }),
        (err) =>
          err instanceof CorgiApiError &&
          err.statusCode === 409 &&
          err.code === "invalid_state" &&
          err.retryable === false,
      );
      assert.equal(nonRetryCalls, 1);
    } finally {
      await mock.close();
    }
  });

  it("supports sendAndWait, resumeInput, listTasks, cancelTask, and per-request delegated token", async () => {
    let pollCount = 0;
    let resumedBody;
    let listUrl;
    let cancelBody;
    const authHeaders = [];

    const mock = await startMockServer(async (req, res) => {
      authHeaders.push({ path: req.url, auth: req.headers.authorization });
      const body = await readBody(req);

      if (req.method === "POST" && req.url === "/agents/notes/http/message:send") {
        const parsed = JSON.parse(body);
        if (parsed.message.taskId === "task-42") {
          resumedBody = parsed;
          res.writeHead(200, { "Content-Type": "application/a2a+json" });
          res.end(
            JSON.stringify({
              task: {
                id: "task-42",
                contextId: "ctx-42",
                status: { state: "TASK_STATE_COMPLETED" },
                artifacts: [
                  { artifactId: "answer", parts: [{ data: { summary: "done" } }] },
                ],
              },
            }),
          );
          return;
        }
        res.writeHead(200, { "Content-Type": "application/a2a+json" });
        res.end(
          JSON.stringify({
            task: {
              id: "task-42",
              contextId: "ctx-42",
              status: { state: "TASK_STATE_SUBMITTED" },
            },
          }),
        );
        return;
      }

      if (req.method === "GET" && req.url === "/agents/notes/http/tasks/task-42") {
        pollCount++;
        const state =
          pollCount === 1 ? "TASK_STATE_WORKING" : "TASK_STATE_INPUT_REQUIRED";
        res.writeHead(200, { "Content-Type": "application/a2a+json" });
        res.end(
          JSON.stringify({
            id: "task-42",
            contextId: "ctx-42",
            status: { state },
          }),
        );
        return;
      }

      if (req.method === "GET" && req.url.startsWith("/agents/notes/http/tasks?")) {
        listUrl = req.url;
        res.writeHead(200, { "Content-Type": "application/a2a+json" });
        res.end(
          JSON.stringify({
            tasks: [
              { id: "task-42", contextId: "ctx-42", status: { state: "TASK_STATE_COMPLETED" } },
            ],
            nextPageToken: "next-tok",
            pageSize: 10,
            totalSize: 1,
          }),
        );
        return;
      }

      if (req.method === "POST" && req.url === "/agents/notes/http/tasks/task-42:cancel") {
        cancelBody = body;
        res.writeHead(200, { "Content-Type": "application/a2a+json" });
        res.end(
          JSON.stringify({
            id: "task-42",
            contextId: "ctx-42",
            status: { state: "TASK_STATE_CANCELED" },
          }),
        );
        return;
      }

      res.writeHead(404);
      res.end();
    });

    try {
      const client = new CorgiClient({
        tokenProvider: new StaticTokenProvider("default-svc-token"),
        allowInsecureHttp: true,
        pollIntervalMs: 15,
      });

      const agent = client.fromHttpBaseUrl(`${mock.baseUrl}/agents/notes/http`);

      // sendAndWait stops at INPUT_REQUIRED using delegated user token
      const waitingTask = await agent.sendAndWait(
        {
          message: { messageId: "orig-msg-1", parts: [{ data: { text: "draft" } }] },
          configuration: { returnImmediately: true },
        },
        { token: "delegated-user-jwt" },
      );
      assert.equal(waitingTask.status.state, "TASK_STATE_INPUT_REQUIRED");
      assert.equal(pollCount, 2);

      // resumeInput keeps taskId & contextId and generates new messageId
      const resumed = await agent.resumeInput(
        waitingTask.id,
        waitingTask.contextId,
        { text: "extra context" },
        { tokenProvider: new StaticTokenProvider("delegated-user-jwt-2") },
      );
      assert.equal(resumed.task?.status.state, "TASK_STATE_COMPLETED");
      assert.equal(resumedBody.message.taskId, "task-42");
      assert.equal(resumedBody.message.contextId, "ctx-42");
      assert.notEqual(resumedBody.message.messageId, "orig-msg-1");
      assert.deepEqual(resumedBody.message.parts, [{ data: { text: "extra context" } }]);

      // listTasks
      const listed = await agent.listTasks({
        contextId: "ctx-42",
        status: "TASK_STATE_COMPLETED",
        pageSize: 10,
        includeArtifacts: true,
      });
      assert.equal(listed.tasks.length, 1);
      assert.equal(listed.nextPageToken, "next-tok");
      assert.ok(listUrl.includes("contextId=ctx-42"));
      assert.ok(listUrl.includes("status=TASK_STATE_COMPLETED"));
      assert.ok(listUrl.includes("includeArtifacts=true"));

      // cancelTask
      const canceled = await agent.cancelTask("task-42");
      assert.equal(canceled.status.state, "TASK_STATE_CANCELED");
      assert.equal(cancelBody, "{}");

      // Verify per-request token overrides worked
      assert.equal(authHeaders[0].auth, "Bearer delegated-user-jwt");
      assert.equal(authHeaders[3].auth, "Bearer delegated-user-jwt-2");
      assert.equal(authHeaders[4].auth, "Bearer default-svc-token");
    } finally {
      await mock.close();
    }
  });

  it("streams SSE events for streamMessage and subscribeTask and does not retry streamMessage", async () => {
    let failStreamCalls = 0;

    const mock = await startMockServer(async (req, res) => {
      await readBody(req);
      if (req.url === "/agents/stream/http/message:stream") {
        assert.equal(req.headers.accept, "text/event-stream");
        assert.equal(req.headers["a2a-version"], "1.0");
        res.writeHead(200, { "Content-Type": "text/event-stream; charset=utf-8" });
        res.write(": keepalive comment\r\n\r\n");
        res.write(
          `data: ${JSON.stringify({
            task: { id: "t-stream", contextId: "c-1", status: { state: "TASK_STATE_WORKING" } },
          })}\r\n\r\n`,
        );
        res.write(
          `data: ${JSON.stringify({
            artifactUpdate: {
              taskId: "t-stream",
              contextId: "c-1",
              artifact: { artifactId: "a-1", parts: [{ data: { summary: "你好" } }] },
              lastChunk: true,
            },
          })}\n\n`,
        );
        res.write(
          `data: ${JSON.stringify({
            statusUpdate: {
              taskId: "t-stream",
              contextId: "c-1",
              status: { state: "TASK_STATE_COMPLETED" },
            },
          })}\n\n`,
        );
        res.end();
        return;
      }

      if (req.url === "/agents/stream/http/tasks/t-stream:subscribe") {
        assert.equal(req.headers.accept, "text/event-stream");
        res.writeHead(200, { "Content-Type": "text/event-stream" });
        res.write(
          `data: ${JSON.stringify({
            statusUpdate: {
              taskId: "t-stream",
              contextId: "c-1",
              status: { state: "TASK_STATE_COMPLETED" },
            },
          })}\n\n`,
        );
        res.end();
        return;
      }

      if (req.url === "/agents/stream-fail/http/message:stream") {
        failStreamCalls++;
        res.writeHead(503, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ error: { code: "unavailable", message: "Stream down" } }));
        return;
      }

      res.writeHead(404);
      res.end();
    });

    try {
      const client = new CorgiClient({
        baseUrl: mock.baseUrl,
        tokenProvider: new StaticTokenProvider("stream-tok"),
        allowInsecureHttp: true,
        retryPolicy: { maxRetries: 3, initialBackoffMs: 10 },
      });

      const events = [];
      for await (const ev of client.agent("stream").streamMessage({
        message: { parts: [{ data: { text: "go" } }] },
      })) {
        events.push(ev);
      }

      assert.equal(events.length, 3);
      assert.equal(events[0].kind, "task");
      assert.equal(events[0].task.id, "t-stream");
      assert.equal(events[1].kind, "artifactUpdate");
      assert.equal(events[1].artifactUpdate.artifact.parts[0].data.summary, "你好");
      assert.equal(events[2].kind, "statusUpdate");
      assert.equal(events[2].statusUpdate.status.state, "TASK_STATE_COMPLETED");

      // subscribeTask
      const subEvents = [];
      for await (const ev of client.agent("stream").subscribeTask("t-stream")) {
        subEvents.push(ev);
      }
      assert.equal(subEvents.length, 1);
      assert.equal(subEvents[0].kind, "statusUpdate");

      // Never auto-retries streamMessage
      await assert.rejects(async () => {
        for await (const _ev of client.agent("stream-fail").streamMessage({
          message: { parts: [{ data: { text: "go" } }] },
        })) {
          // no-op
        }
      });
      assert.equal(failStreamCalls, 1);
    } finally {
      await mock.close();
    }
  });

  it("downloads artifacts with same-origin check, preserved signature query, and redirect rejection", async () => {
    let downloadReq;
    const mock = await startMockServer((req, res) => {
      if (req.url.startsWith("/artifacts/download?")) {
        downloadReq = { url: req.url, headers: req.headers };
        res.writeHead(200, {
          "Content-Type": "application/pdf",
          "Content-Disposition": 'attachment; filename="report.pdf"',
        });
        res.end(Buffer.from("PDF-BYTES-123"));
        return;
      }
      if (req.url.startsWith("/artifacts/redirect")) {
        res.writeHead(302, { Location: "https://evil.example.invalid/steal" });
        res.end();
        return;
      }
      res.writeHead(404);
      res.end();
    });

    try {
      const client = new CorgiClient({
        baseUrl: mock.baseUrl,
        tokenProvider: new StaticTokenProvider("dl-token"),
        allowInsecureHttp: true,
      });
      const agent = client.agent("notes");

      const signedUrl = `${mock.baseUrl}/artifacts/download?id=art-1&exp=1700000000&sig=abc%2B123%3D`;
      const result = await agent.downloadArtifact(signedUrl);

      assert.equal(Buffer.from(result.data).toString("utf8"), "PDF-BYTES-123");
      assert.equal(result.contentType, "application/pdf");
      assert.equal(result.contentDisposition, 'attachment; filename="report.pdf"');
      assert.equal(downloadReq.url, "/artifacts/download?id=art-1&exp=1700000000&sig=abc%2B123%3D");
      assert.equal(downloadReq.headers.authorization, "Bearer dl-token");
      assert.equal(downloadReq.headers["a2a-version"], undefined);

      // Cross-origin rejected before network call
      await assert.rejects(
        () => agent.downloadArtifact("http://other.example.invalid/artifacts/download?sig=1"),
        (err) => err instanceof CorgiApiError && err.code === "origin_mismatch",
      );

      // 3xx redirect rejected immediately
      await assert.rejects(
        () => agent.downloadArtifact(`${mock.baseUrl}/artifacts/redirect`),
        (err) => err instanceof CorgiApiError && err.statusCode === 302 && err.code === "redirect_not_allowed",
      );
    } finally {
      await mock.close();
    }
  });

  it("caches, single-flights, and proactively refreshes OAuth client_credentials tokens", async () => {
    let tokenCalls = 0;
    let lastFormBody = "";
    const mock = await startMockServer(async (req, res) => {
      if (req.url === "/oauth/token" && req.method === "POST") {
        tokenCalls++;
        lastFormBody = await readBody(req);
        assert.equal(req.headers["content-type"], "application/x-www-form-urlencoded");
        // Small delay to ensure concurrent callers coalesce
        await new Promise((r) => setTimeout(r, 30));
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end(
          JSON.stringify({
            access_token: `access-tok-${tokenCalls}`,
            token_type: "Bearer",
            expires_in: 120,
          }),
        );
        return;
      }
      res.writeHead(404);
      res.end();
    });

    try {
      let currentTimeMs = 1_000_000;
      const provider = new OAuthClientCredentialsProvider({
        tokenUrl: `${mock.baseUrl}/oauth/token`,
        clientId: "notes-web",
        clientSecret: "super-secret",
        scope: ["discover", "invoke", "read"],
        audience: "agent-gateway",
        allowInsecureHttp: true,
        now: () => currentTimeMs,
      });

      // Concurrent calls share one in-flight request
      const [t1, t2, t3] = await Promise.all([
        provider.getToken(),
        provider.getToken(),
        provider.getToken(),
      ]);
      assert.equal(tokenCalls, 1);
      assert.equal(t1, "access-tok-1");
      assert.equal(t2, "access-tok-1");
      assert.equal(t3, "access-tok-1");

      const form = new URLSearchParams(lastFormBody);
      assert.equal(form.get("grant_type"), "client_credentials");
      assert.equal(form.get("client_id"), "notes-web");
      assert.equal(form.get("client_secret"), "super-secret");
      assert.equal(form.get("scope"), "discover invoke read");
      assert.equal(form.get("audience"), "agent-gateway");

      // Advance 89s (still > 30s remaining): returns cached
      currentTimeMs += 89_000;
      assert.equal(await provider.getToken(), "access-tok-1");
      assert.equal(tokenCalls, 1);

      // Advance 2s more (91s elapsed, < 30s remaining): triggers refresh
      currentTimeMs += 2_000;
      assert.equal(await provider.getToken(), "access-tok-2");
      assert.equal(tokenCalls, 2);
    } finally {
      await mock.close();
    }
  });

  it("parses both Corgi REST errors and A2A error payloads accurately", () => {
    const corgiErr = parseApiError(
      401,
      JSON.stringify({ error: { code: "credential_suspended", message: "Key is suspended" } }),
    );
    assert.equal(corgiErr.statusCode, 401);
    assert.equal(corgiErr.code, "credential_suspended");
    assert.equal(corgiErr.message, "Key is suspended");
    assert.equal(corgiErr.retryable, false);

    const a2aRpcErr = parseApiError(
      400,
      JSON.stringify({ error: { code: -32602, message: "Invalid params" } }),
    );
    assert.equal(a2aRpcErr.code, "-32602");
    assert.equal(a2aRpcErr.rpcCode, -32602);
    assert.equal(a2aRpcErr.retryable, false);

    const rateLimitErr = parseApiError(
      429,
      JSON.stringify({ error: { code: "rate_limited", message: "Too many requests" } }),
      "5",
    );
    assert.equal(rateLimitErr.statusCode, 429);
    assert.equal(rateLimitErr.retryAfterSeconds, 5);
    assert.equal(rateLimitErr.retryable, true);
  });

  it("retries transient network errors on GET/sendMessage and honors AbortSignal", async () => {
    let attempts = 0;
    const fakeFetch = async (_url, init) => {
      attempts++;
      if (init?.signal?.aborted) {
        throw init.signal.reason ?? new DOMException("Aborted", "AbortError");
      }
      if (attempts < 3) {
        throw new TypeError("fetch failed: ECONNRESET");
      }
      return new Response(
        JSON.stringify({
          id: "t-net",
          contextId: "c-net",
          status: { state: "TASK_STATE_COMPLETED" },
        }),
        { status: 200, headers: { "Content-Type": "application/a2a+json" } },
      );
    };

    const client = new CorgiClient({
      baseUrl: "https://gateway.example.invalid",
      tokenProvider: new StaticTokenProvider("tok"),
      fetch: fakeFetch,
      retryPolicy: { maxRetries: 3, initialBackoffMs: 10, maxBackoffMs: 20, jitter: false },
    });

    const task = await client.agent("notes").getTask("t-net");
    assert.equal(task.id, "t-net");
    assert.equal(attempts, 3);

    // Pre-aborted signal fails immediately without retrying
    const controller = new AbortController();
    controller.abort(new DOMException("Cancelled by caller", "AbortError"));
    attempts = 0;
    await assert.rejects(
      () => client.agent("notes").getTask("t-net", { signal: controller.signal }),
      (err) => err?.name === "AbortError",
    );
    assert.equal(attempts, 0);
  });
});
