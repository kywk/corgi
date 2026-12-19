"""Extract HTTP metadata and reachable request schemas from the v1 contract."""
import json
import re
from pathlib import Path

spec = json.loads(Path("../../contracts/openapi-v1.json").read_text())
definitions = {}


def schema(value):
    if isinstance(value, list):
        return [schema(item) for item in value]
    if not isinstance(value, dict):
        return value
    if "$ref" in value:
        key = value["$ref"].split("/")[-1]
        if key not in definitions:
            definitions[key] = {}
            definitions[key] = schema(spec["components"]["schemas"][key])
        return {"$ref": "#/$defs/" + key}
    if isinstance(value.get("pattern"), str):
        # Translate JSON Schema Unicode escapes for Go's regexp engine.
        value = dict(value, pattern=re.sub(r"\\u([0-9a-fA-F]{4})", lambda m: chr(int(m[1], 16)), value["pattern"]))
    return {k: schema(v) for k, v in value.items()
            if k not in ("description", "example", "examples", "title") or isinstance(v, dict)}


routes = {}
for path, methods in spec["paths"].items():
    for method, operation in methods.items():
        body = operation.get("requestBody", {})
        content = body.get("content", {})
        name = operation["operationId"]
        route = {"name": name, "status": next(int(c) for c in operation["responses"] if c.startswith("2"))}
        response = operation["responses"][str(route["status"])].get("content", {})
        if "application/json" in response:
            route["response"] = "response_" + name
            definitions[route["response"]] = schema(response["application/json"]["schema"])
        if content:
            route["required"] = body.get("required", False)
            route["media"] = next(iter(content))
            if route["media"] == "application/json":
                definitions[name] = schema(content[route["media"]]["schema"])
        for p in operation.get("parameters", []):
            if "$ref" in p:
                p = spec["components"]["parameters"][p["$ref"].split("/")[-1]]
            if p["in"] == "path" or p.get("required"):
                route.setdefault(p["in"], []).append(p["name"])
        if any("BootstrapBearer" in sec for sec in operation.get("security", [])):
            route["bootstrap"] = True
        routes[method.upper() + " " + path] = route

with open("contract.json", "w") as out:
    def entries(mapping):
        return ",\n".join(json.dumps(k) + ": " + json.dumps(v, ensure_ascii=False)
                          for k, v in mapping.items())

    out.write('{"routes": {\n' + entries(routes) + '\n}, "$defs": {\n' + entries(definitions) + '\n}}\n')
