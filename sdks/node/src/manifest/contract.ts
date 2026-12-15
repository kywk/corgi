import { Ajv2020 } from "ajv/dist/2020.js";
import formats from "ajv-formats";
import schema from "./schema.cjs";
import { check, Decimal, ManifestError } from "./json.js";

const ajv = new Ajv2020({ strict: false, ownProperties: true });
(formats as unknown as typeof import("ajv-formats").default)(ajv);
// Exact range and scale are checked by the decimal parser. Binary multipleOf
// would reject valid decimals. Keep Ajv for the structural checks.
for (const variant of schema.$defs!.JsonValue!.anyOf) delete variant.multipleOf;
// Object lists are checked by logical name (including across skill lists).
// Avoid quadratic deep equality on potentially large untrusted documents.
for (const owner of [schema, schema.$defs!.Agent!, schema.$defs!.Resource!]) {
  for (const field of Object.values(owner.properties) as {items?: { $ref?: string }; uniqueItems?: boolean }[]) {
    if (field.items?.$ref) delete field.uniqueItems;
  }
}
const validate = ajv.compile(schema);

export function structure(data: unknown) {
  if (!validate(data)) {
    const error = validate.errors?.[0];
    if (error?.keyword === "maxItems" || error?.keyword === "maxLength")
      throw new ManifestError("Manifest limit exceeded", "payload_too_large");
    if (error?.instancePath === "/manifestVersion")
      throw new ManifestError("Unsupported manifest version", "unsupported_version");
    throw new ManifestError("Invalid manifest structure (" + error?.keyword + ")");
  }
}

type Schema = Record<string, unknown>;
const single = new Set(["items", "contains", "additionalProperties", "propertyNames", "not",
  "if", "then", "else", "unevaluatedItems", "unevaluatedProperties", "contentSchema"]);
const lists = new Set(["allOf", "anyOf", "oneOf", "prefixItems"]);
const maps = new Set(["$defs", "definitions", "properties", "patternProperties", "dependentSchemas"]);

// Validate data against the meta-schema only. Do not compile user schemas or
// fetch references. Annotation values such as examples are ordinary JSON.
export function contract(root: Schema) {
  const anchors = new Set<string>();
  const visited = new Set<object>();
  const refs: string[] = [];
  function visit(node: unknown) {
    if (typeof node === "boolean") return;
    check(node && typeof node === "object" && !(node instanceof Decimal));
    if (visited.has(node)) return;
    visited.add(node);
    for (const [key, value] of Object.entries(node)) {
      if (key === "$schema") check(value === "https://json-schema.org/draft/2020-12/schema");
      if (key === "$anchor" || key === "$dynamicAnchor") {
        check(typeof value === "string" && !anchors.has(value));
        anchors.add(value);
      }
      if (key === "$ref" || key === "$dynamicRef" || key === "$recursiveRef") {
        check(typeof value === "string" && value.startsWith("#"), "External schema reference");
        refs.push(decodeURIComponent(value.slice(1)));
      }
      if (single.has(key)) visit(value);
      if (lists.has(key)) (value as unknown[]).forEach(visit);
      if (maps.has(key)) Object.values(value as Schema).forEach(visit);
      if (key === "patternProperties") for (const k of Object.keys(value as Schema)) new RegExp(k, "u");
      if (key === "pattern") new RegExp(value as string, "u");
      if (/^(?:min|max)(?:Items|Contains|Length|Properties)$/.test(key)) check(!(value instanceof Decimal));
    }
  }
  visit(root);
  // A number marker must remain a number for the type checks in the meta-schema.
  function numeric(value: unknown): unknown {
    if (value instanceof Decimal) return Number(value.text);
    if (Array.isArray(value)) return value.map(numeric);
    if (value && typeof value === "object")
      return Object.fromEntries(Object.entries(value).map(([k,v]) => [k, numeric(v)]));
    return value;
  }
  check(ajv.validateSchema(numeric(root) as Schema), "Invalid JSON Schema");
  for (const ref of refs) {
    if (!ref || anchors.has(ref)) continue;
    check(ref.startsWith("/"), "Unknown schema anchor");
    let target: unknown = root;
    for (const part of ref.slice(1).split("/")) {
      check(!/~(?![01])/.test(part));
      const name = part.replace(/~1/g, "/").replace(/~0/g, "~");
      check(target && typeof target === "object" && Object.hasOwn(target, name), "Unknown schema reference");
      target = (target as Schema)[name];
    }
    if (typeof target !== "boolean") {
      check(target && typeof target === "object" && !Array.isArray(target));
      if (!visited.has(target)) {
        visit(target);
        check(ajv.validateSchema(numeric(target) as Schema), "Invalid referenced schema");
      }
    }
  }
}
