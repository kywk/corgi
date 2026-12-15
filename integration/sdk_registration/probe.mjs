import { Corgi } from "../../sdks/node/dist/esm/index.js";

if (process.env.CR_TEST_ENDPOINT) {
  const result = await Corgi.register({
    endpoint: process.env.CR_TEST_ENDPOINT,
    apiKey: process.env.CR_TEST_KEY,
    manifest: process.argv[2],
  });
  if (result.projects.length !== 1 || result.projects[0].registration?.items.length !== 9)
    throw new Error("missing registration items");
} else for (const path of process.argv.slice(2)) {
  const manifest = Corgi.validate(path);
  console.log(`[${manifest.handshake()},${manifest.register(manifest.resources)}]`);
}
