import { execFileSync } from "node:child_process";
import { existsSync, readFileSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const rootDir = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const contracts = process.env.CORGI_CONTRACTS_DIR || resolve(rootDir, "../../contracts");
const checkOnly = process.argv.includes("--check");

function findTsc() {
  const candidates = [
    resolve(rootDir, "node_modules/.bin/tsc"),
    resolve(rootDir, "../../ui/node_modules/.bin/tsc"),
  ];
  for (const candidate of candidates) {
    if (existsSync(candidate)) {
      return candidate;
    }
  }
  return "tsc";
}

function runTsc(args) {
  const tsc = findTsc();
  execFileSync(tsc, args, { cwd: rootDir, stdio: "inherit" });
}

if (checkOnly) {
  runTsc(["-p", "tsconfig.esm.json", "--noEmit"]);
  runTsc(["-p", "tsconfig.cjs.json", "--noEmit"]);
} else {
  rmSync(resolve(rootDir, "dist"), { recursive: true, force: true });
  runTsc(["-p", "tsconfig.esm.json"]);
  runTsc(["-p", "tsconfig.cjs.json"]);

  mkdirSync(resolve(rootDir, "dist/esm"), { recursive: true });
  mkdirSync(resolve(rootDir, "dist/cjs"), { recursive: true });
  writeFileSync(
    resolve(rootDir, "dist/esm/package.json"),
    JSON.stringify({ type: "module" }, null, 2) + "\n",
  );
  writeFileSync(
    resolve(rootDir, "dist/cjs/package.json"),
    JSON.stringify({ type: "commonjs" }, null, 2) + "\n",
  );
}

// Ship the frozen contract in both packages without a runtime repository dependency.
if (!checkOnly) {
  const schema = JSON.parse(readFileSync(resolve(rootDir, "../../contracts/consumer-manifest.schema.json"), "utf8"));
  for (const format of ["esm", "cjs"]) {
    writeFileSync(resolve(rootDir, "dist", format, "manifest/schema.cjs"),
      "module.exports = " + JSON.stringify(schema) + ";\n");
  }
}

// Include only consumer schemas and their transitive dependencies.
if (!checkOnly) {
  const { components } = JSON.parse(readFileSync(resolve(contracts,
    "openapi-consumer-registration.json"), "utf8"));
  const v1 = JSON.parse(readFileSync(resolve(contracts, "openapi-v1.json"), "utf8"));
  const schemas = {};
  function include(name, source = components.schemas) {
    if (schemas[name]) return;
    schemas[name] = source[name];
    if (!schemas[name]) throw Error("Missing OpenAPI schema: " + name);
    for (const [, dependency] of JSON.stringify(schemas[name]).matchAll(/#\/components\/schemas\/(\w+)/g))
      include(dependency, source);
  }
  include("HandshakeResult");
  include("Registration");
  include("Snapshot");
  include("Message");
  include("Task");
  for (const name of ["CreateSubprojectRequest", "SubprojectDetail", "SubprojectPage",
    "SubprojectStatusResult", "SubprojectRenameRequest", "SubprojectArchiveRequest"])
    include(name, v1.components.schemas);
  for (const format of ["esm", "cjs"])
    writeFileSync(resolve(rootDir, "dist", format, "responses.cjs"),
      "module.exports = " + JSON.stringify({ components: { schemas } }) + ";\n");
}
