# Single-task outbound host

English | [繁體中文](README.zh-TW.md)

The host takes one task through a local `corgi-bridge mcp`. Each run uses its own account scope, temporary directory and process. After it exits, a supervisor reclaims the whole process tree and directory. Do not reuse a process until isolation has been verified.

Both entry points need a Bridge of the same version on PATH, CORGI_AGENT_TOKEN provided by a secret manager, and CORGI_GATEWAY_URL pointing to a trusted HTTPS Gateway. The Bridge child process receives only PATH and its own credential. Do not print the environment or put credentials in the Card, arguments or model context. Use a controlled directory and a read-only, approved version. The single slot only limits this executor. The server still enforces project policy.

## Fixed classification

`python3 -B worker.py` uses topic-v1 and takes one text Part at a time. The host calls the compatible Chat Completions HTTPS endpoint in MODEL_ENDPOINT directly with MODEL_KEY. MODEL_VERSION is the version the reply must match exactly. Do not use a floating alias. Set MODEL_OUTPUT to schema or text according to what the deployment has been verified to support. The first sends a native JSON Schema, and the second uses text instructions only. Both reject extra fields, duplicate keys, tool calls, refusals, truncation and version mismatches. The mode is never changed for an automatic retry. Skills and Harnesses mounted by the Gateway follow the fixed instructions in order and count toward the request limit.

REQUEST_BYTES defaults to 16384 with a maximum of 32768. It covers the serialized instructions, schema and user input, and is a limit in bytes. stderr records only the version, mode, request size, external call time and any available token counts. Missing values are null. The external call time includes transfer, so do not treat it as the provider's inference time.

## Product entry point

`python3 -B dispatch.py` also needs AGENT_CARD, HOST_MODULE, EXPECTED_WORKSPACE_ID, EXPECTED_PROJECT_ID, EXPECTED_AGENT_ID and EXPECTED_ALIAS. Use a separate outbound Worker Card. HOST_MODULE accepts only an absolute Python file path approved at deployment, and the Bridge credential is isolated before it is loaded. The deployment fixes package versions and model routing. Install each package's dependencies before use.

After taking a task, it compares the four scope fields one by one and passes the data to `outbound(task, running)` only if they match. `task["resources"]` holds the Skills and Harnesses mounted by the Gateway, and the host decides how to apply them. running checks the work by reporting progress for the same generation. The host returns a JSON object, and exceptions deliver only a fixed failure code. If the response is lost, the final state is not resent. For the verification process, see [executor verification](../../integration/performance/README.md).
