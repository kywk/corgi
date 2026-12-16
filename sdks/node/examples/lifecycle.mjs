import { Corgi, CorgiApiError } from "@whippet/corgi-sdk";

const [, , manifest, name, next] = process.argv;
if (!manifest || !name) {
  console.error("node examples/lifecycle.mjs <manifest> <agent> [next-manifest]");
  process.exitCode = 2;
} else {
  let client;
  const abort = new AbortController();
  const cancel = () => abort.abort();
  process.once("SIGINT", cancel);
  try {
    client = Corgi.connect({
      endpoint: process.env.CORGI_ENDPOINT,
      apiKey: process.env.CORGI_API_KEY,
      manifest, registration: "verify-only", profile: "standard",
    });
    const agent = client.agent(name);
    const off = agent.on("statusChanged", ({ current }) => {
      console.log(current.name, current.online, current.available, current.ready, current.reason);
    });
    try {
      await client.refresh(abort.signal);
      if (next) {
        const diff = await client.reloadManifest(next, "when-approved", abort.signal);
        console.log("待審", diff.pending);
      }
      if (!await agent.waitUntilReady({ timeout: 60000, signal: abort.signal })) {
        console.error("等待逾時", agent.status().reason);
        process.exitCode = 1;
      }
      const { activeRevision, desiredRevision, pendingApproval } = agent.info();
      console.log({ activeRevision, desiredRevision, pendingApproval });
    } finally {
      off();
    }
  } catch (err) {
    if (err instanceof CorgiApiError) console.error(err.category, err.code, err.traceId);
    else console.error(err.name === "AbortError" ? "已取消" : "無法同步");
    process.exitCode = 1;
  } finally {
    process.off("SIGINT", cancel);
    await client?.close();
  }
}
