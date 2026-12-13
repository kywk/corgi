const assert = require("node:assert/strict");
const { describe, it } = require("node:test");

const sdk = require("../dist/cjs/index.js");
const adminSdk = require("../dist/cjs/admin/index.js");

describe("CJS dual-package exports", () => {
  it("exports execution-plane classes from main CJS entry", () => {
    assert.equal(typeof sdk.CorgiClient, "function");
    assert.equal(typeof sdk.AgentClient, "function");
    assert.equal(typeof sdk.StaticTokenProvider, "function");
    assert.equal(typeof sdk.OAuthClientCredentialsProvider, "function");
    assert.equal(typeof sdk.CorgiApiError, "function");

    const client = new sdk.CorgiClient({
      baseUrl: "https://gateway.example.invalid",
      tokenProvider: new sdk.StaticTokenProvider("tok"),
    });
    const agent = client.agent("summary");
    assert.equal(
      agent.cardUrl,
      "https://gateway.example.invalid/agents/summary/.well-known/agent-card.json",
    );
    assert.equal(agent.httpBaseUrl, "https://gateway.example.invalid/agents/summary/http");
  });

  it("exports CorgiAdminClient from ./admin CJS entry", () => {
    assert.equal(typeof adminSdk.CorgiAdminClient, "function");
    assert.equal(typeof adminSdk.CorgiApiError, "function");

    const admin = new adminSdk.CorgiAdminClient({
      baseUrl: "https://gateway.example.invalid",
      tokenProvider: new adminSdk.StaticTokenProvider("boot-tok"),
    });
    assert.equal(admin.sessionCookie, undefined);
  });
});
