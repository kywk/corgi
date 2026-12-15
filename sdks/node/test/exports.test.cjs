const assert = require("node:assert/strict");
const { describe, it } = require("node:test");

const sdk = require("../dist/cjs/index.js");
const adminSdk = require("../dist/cjs/admin/index.js");

describe("CJS dual-package exports", () => {
  it("exports execution-plane classes from main CJS entry", () => {
    assert.equal(typeof sdk.A2AClient, "function");
    assert.equal(typeof sdk.AgentClient, "function");
    assert.equal(typeof sdk.StaticTokenProvider, "function");
    assert.equal(typeof sdk.OAuthClientCredentialsProvider, "function");
    assert.equal(typeof sdk.CorgiApiError, "function");

    const client = new sdk.A2AClient({
      baseUrl: "https://gateway.example.invalid",
      tokenProvider: new sdk.StaticTokenProvider("tok"),
    });
    assert.equal(typeof sdk.Corgi.connect, "function");
    assert.equal(typeof sdk.Corgi.plan, "function");
    assert.equal(typeof sdk.Corgi.register, "function");
    const agent = client.fromHttpBaseUrl("https://gateway.example.invalid/agents/summary/http");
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

it("validates a manifest from the CJS entry without connecting", () => {
  const m = sdk.Corgi.validate({ manifestVersion: "1.0", project: "demo" });
  assert.equal(m.normalization, "cr-json-1");
  assert.equal(JSON.parse(m.handshake()).ref, "demo");
  assert.throws(() => m.register([]), sdk.ManifestError);
});
