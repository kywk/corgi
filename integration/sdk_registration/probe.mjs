import { Corgi } from "../../sdks/node/dist/esm/index.js";

if (process.env.CR_TEST_ENDPOINT) {
  const options = {
    endpoint: process.env.CR_TEST_ENDPOINT,
    apiKey: process.env.CR_TEST_KEY,
    manifest: process.argv[2],
  };
  const pin = process.env.CR_TEST_BINDING;
  if (pin) {
    const { projects } = await Corgi.plan(options);
    if (projects.length !== 1 || projects[0].agents.length !== 1 ||
        projects[0].agents[0].bindingId !== pin || projects[0].missing.length)
      throw new Error("unexpected export plan");
  } else {
    const result = await Corgi.register(options);
    if (result.projects.length !== 1 || result.projects[0].registration?.items.length !== 9)
      throw new Error("missing registration items");
  }
} else for (const path of process.argv.slice(2)) {
  const manifest = Corgi.validate(path);
  console.log(`[${manifest.handshake()},${manifest.register(manifest.resources)}]`);
}
