import assert from "node:assert/strict";
import { Corgi, AgentUnavailableError } from "./dist/esm/index.js";

const [endpoint, manifest] = process.argv.slice(2);
const client = Corgi.connect({
  endpoint, apiKey: "synthetic", allowInsecureHttp: true,
  profile: "background", appName: "interop", appVersion: "1",
  projects: [{ ref: "demo-a" }, { manifest, registration: "verify-only" }],
});
try {
  const a = client.project("demo-a");
  const b = client.project("demo-b");
  const x = a.agent("review");
  assert(await x.waitUntilReady({ timeout: 5000 }));
  assert(await b.agent("review").waitUntilReady({ timeout: 5000 }));
  assert(b.agent("read").isReady() && b.agent("check").isReady() && !b.agent("report").isAvailable());
  await a.refresh();
  assert(x.isOnline() && x.isAvailable() && !x.isReady());
  await a.refresh();
  assert(x.isOnline() && x.isAvailable() && !x.isReady());
  await a.refresh();
  assert(!x.isAvailable() && b.agent("review").isReady());
  await assert.rejects(x.send("blocked"), AgentUnavailableError);
  await b.refresh();
  assert(b.agent("report").isReady());
  await b.agent("review").send("peer");
  await a.refresh();
  assert(x.isReady());
  await x.send("restored");
} finally {
  await client.close();
}
