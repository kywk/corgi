![Corgi checks each request's permissions, sends the task to an authorized agent and returns an execution receipt.](docs/assets/brand/hero.png)

# Corgi

Corgi is a self-hosted agent gateway. Applications connect to one endpoint to use approved AI agents, while Corgi handles authorization, review, quotas and execution records.

English | [繁體中文](README.zh-TW.md)

[![CI](https://github.com/kywk/corgi/actions/workflows/ci.yml/badge.svg)](https://github.com/kywk/corgi/actions/workflows/ci.yml)

## Why

As agents multiply, every application ends up handling its own connections, credentials, permissions and records. It becomes hard to say who may use which agent, who approved it, and whether a result really came from a given run.

Corgi is for organizations that manage several teams and agents in their own environment. It does not proxy LLM requests or store LLM API keys. Agents connect directly to your existing LLM gateway.

## How it works

```text
Applications ── A2A 1.0 or MCP ──▶ Corgi ──▶ Direct agents (Corgi connects to them)
                                    │    ◀── Outbound agents (they connect out, even from behind a firewall)
                                    └─ authorization, review, quotas, scheduling, execution receipts
```

- **Project isolation**: an API key can only discover and call the projects and agents it is authorized for. Subprojects give each tenant its own tasks and quotas.
- **Two-person review**: publishing an agent or a new version needs approval from a second administrator.
- **Standard protocols**: delegate tasks over A2A 1.0 or call tools over MCP, with SDKs for Go, Java and Node.js.
- **Agents on private networks**: `corgi-bridge` connects out from inside, so no inbound port has to be opened.
- **Verifiable results**: completed tasks carry a signed receipt that you can check offline against the output.
- **Admin console**: manage projects, keys, agents and budgets, and follow live load and task history, in English or Traditional Chinese.

## Quick start

**See the admin console first.** You need Node.js 22.12 or later and Python 3. This builds the website and a demo with synthetic data on your machine, without a database.

```sh
npm ci --prefix ui
node scripts/build-site.mjs --out _site
python3 -m http.server 8000 --bind 127.0.0.1 -d _site
```

Open <http://127.0.0.1:8000/demo/>, choose a demo identity and sign in to see the overview, agents and task records.

**Start a Gateway.** You only need Docker Compose v2. This builds the image and starts one Gateway with PostgreSQL and Redis.

```sh
docker compose -f deploy/quickstart/docker-compose.yml up -d --build --wait
docker compose -f deploy/quickstart/docker-compose.yml exec gateway corgi-gateway create-admin --user admin --workspace main
docker compose -f deploy/quickstart/docker-compose.yml exec gateway cat /keys/admin-token
```

Open <http://localhost:8080/admin/> and sign in with the token printed by the last command. You will see an empty overview. Next, follow [Set up a new project](docs/en/guides/new-project.md) to connect your first agent.

This setup is for local trials only. See the [deployment guide](deploy/README.md) for stopping it, changing the port and production deployment.

## Documentation

| Goal | Document |
| --- | --- |
| Deploy, configure and update | [Deployment guide](deploy/README.md), [Gateway configuration](cmd/corgi-gateway/README.md) |
| Create the first project and key | [Set up a new project](docs/en/guides/new-project.md) |
| Call agents from an application | [Integration guide](docs/en/guides/consumer-integration.md), SDKs for [Go](sdks/go/README.md), [Java](sdks/java/README.md) and [Node.js](sdks/node/README.md) |
| Connect your own agent | [Upstream integration guide](docs/en/guides/upstream-agent-integration.md) |
| Understand the design and behavior | [System specification](docs/en/SPEC.md), [glossary](docs/en/GLOSSARY.md) |
| Other topics | [Documentation index](docs/README.md) |

## Status, contributing and license

`1.0.0-rc.1` has not been released yet. See the [changelog](CHANGELOG.md) (Chinese) for its contents. The Go SDK is released as v0.1.0. The v1 contract [is frozen](docs/adr/0021-freeze-v1-contract-at-rc1.md) (Chinese), and only compatible additions will follow.

Issues and pull requests are welcome. Read [Development and verification](docs/en/guides/development.md) before making changes, and include the tests you ran.

Licensed under the [Apache License 2.0](LICENSE). See [NOTICE](NOTICE) for the copyright notice.
