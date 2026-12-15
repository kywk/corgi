import assert from "node:assert/strict";
import { createInterface } from "node:readline";
import { setTimeout as delay } from "node:timers/promises";
import { Corgi, AgentUnavailableError, CorgiApiError } from "./dist/esm/index.js";

const { CORGI_ENDPOINT: endpoint, CORGI_API_KEY: apiKey, PA41_A: a, PA41_B: b, PA41_X: x, PA41_Y: y } = process.env;
const input = createInterface({ input: process.stdin });
const lines = input[Symbol.asyncIterator]();
const client = Corgi.connect({
  endpoint, apiKey, projects: [a, b], intervalMs: 250,
  allowInsecureHttp: endpoint.startsWith("http://"),
});

async function send(agent, label) {
  await agent.waitUntilReady({ timeout: 15000 });
  const task = await agent.sendAndWait(
    { message: { parts: [{ text: "pa41-" + label }] } },
    { timeoutMs: 20000, signal: AbortSignal.timeout(25000) },
  );
  assert.ok(task.id && task.status.state === "TASK_STATE_COMPLETED", label);
  return task.id;
}

try {
  const ax = client.project(a).agent(x);
  const ay = client.project(a).agent(y);
  const bx = client.project(b).agent(x);
  const first = await send(ax, "fast");
  await send(ay, "sibling");
  await send(bx, "slow");
  const revision = ax.status().revision;
  console.log("READY");
  const signal = (await lines.next()).value;
  if (signal === "STALE") {
    await assert.rejects(ax.send("pa41-stale"), e =>
      e instanceof CorgiApiError && e.statusCode === 403 && e.code === "target_disabled");
  } else assert.equal(signal, "DISABLED");

  const deadline = performance.now() + 15000;
  for (;;) {
    const s = ax.status();
    if (s.revision > revision && s.enabled === false && !ax.isAvailable() && s.reason === "target_disabled") break;
    assert.ok(performance.now() < deadline, "disabled snapshot");
    await delay(20);
  }
  await assert.rejects(ax.send("pa41-blocked"), e =>
    e instanceof AgentUnavailableError && e.status.reason === "target_disabled");
  await send(ay, "sibling");
  await send(bx, "peer");
  console.log("BLOCKED");
  assert.equal((await lines.next()).value, "ENABLED");
  assert.notEqual(await send(ax, "restored"), first);
  console.log("RESTORED");
} catch (error) {
  console.error("PA41 failed", error.name, error.statusCode ?? "");
  process.exitCode = 1;
} finally {
  input.close();
  await client.close();
}
