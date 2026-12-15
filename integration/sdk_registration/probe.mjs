import { Corgi } from "../../sdks/node/dist/esm/index.js";

for (const path of process.argv.slice(2)) {
  const manifest = Corgi.validate(path);
  console.log(`[${manifest.handshake()},${manifest.register(manifest.resources)}]`);
}
