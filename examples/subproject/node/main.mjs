import { randomUUID } from "node:crypto";
import { Corgi } from "../../../sdks/node/dist/esm/index.js";

async function main() {
  const { CORGI_ENDPOINT: endpoint, CORGI_API_KEY: apiKey, CORGI_PARENT: ref,
    CORGI_EXTERNAL_ID: externalProjectId } = process.env;
  if (!endpoint || !apiKey || !ref || !externalProjectId) throw Error();
  const { hostname } = new URL(endpoint);
  const client = Corgi.connect({ endpoint, apiKey, ref,
    allowInsecureHttp: ["localhost", "[::1]"].includes(hostname) || /^127\./.test(hostname) && /^\d+(\.\d+){3}$/.test(hostname) });
  try {
    const parent = client.project(ref);
    const input = { externalProjectId, name: "結帳流程測試" };
    const options = { idempotencyKey: randomUUID() };
    const first = await parent.createSubproject(input, options);
    const replay = await parent.createSubproject(input, options);
    const found = await parent.subproject(externalProjectId);
    const detail = await parent.getSubproject(first.id);
    for (const row of [first, replay, found, detail]) {
      if (!row || row.id !== first.id || row.externalProjectId !== externalProjectId ||
          row.status !== "PENDING_CONFIGURATION") throw Error();
    }
    console.log(first.id);
  } finally {
    await client.close();
  }
}

main().catch(() => {
  console.error("子專案驗證失敗，請檢查環境變數、母案權限與子案狀態。");
  process.exitCode = 1;
});
