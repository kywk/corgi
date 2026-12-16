import { Corgi, CorgiApiError } from "../../sdks/node/dist/esm/index.js";

async function run(mode, manifest, next) {
  if (!manifest || (next && mode !== "status") || process.argv.length > 5) throw new Error();
  if (mode === "validate") {
    console.log(Corgi.validate(manifest).manifestHash);
    return;
  }
  const options = { endpoint: process.env.CORGI_ENDPOINT, apiKey: process.env.CORGI_API_KEY, manifest };
  const signal = AbortSignal.timeout(60000);
  if (mode === "plan" || mode === "register") {
    const result = mode === "plan" ? await Corgi.plan(options, signal) : await Corgi.register(options, signal);
    for (const p of result.projects) {
      console.log(p.id, p.accessClient, p.missing.length);
      for (const a of p.agents) console.log(a.name, a.registration, a.reason);
      for (const item of p.registration?.items ?? []) console.log(item.name, item.status);
    }
    for (const error of result.errors) console.error(error.code);
    if (result.errors.length) process.exitCode = 1;
    return;
  }
  if (!["status", "send"].includes(mode)) throw new Error();
  const client = Corgi.connect({ ...options, registration: "verify-only" });
  try {
    const agent = client.agent("invoice-reviewer");
    const off = agent.on("statusChanged", ({ current }) => console.log(current.online, current.reason));
    try {
      await client.refresh(signal);
      const ok = await agent.waitUntilAvailable({ timeout: 60000 });
      const s = agent.status();
      console.log(s.enabled, s.online, s.available, s.ready, s.bindingRevision, s.reason);
      if (!ok) process.exitCode = 1;
      else if (next) {
        await client.reloadManifest(next, "when-approved", AbortSignal.timeout(60000));
        const info = agent.info();
        console.log(info.activeRevision, info.desiredRevision, info.pendingApproval);
      } else if (mode === "send") {
        const { task } = await agent.send({ invoice: "範例發票" }, { signal: AbortSignal.timeout(60000) });
        console.log(task.taskId, task.status);
      }
    } finally {
      off();
    }
  } finally {
    await client.close();
  }
}

run(...process.argv.slice(2)).catch(error => {
  console.error(error instanceof CorgiApiError ? error.code : "操作未完成");
  process.exitCode = 1;
});
