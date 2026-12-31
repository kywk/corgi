# Corgi frontend

English | [繁體中文](README.zh-TW.md)

The frontend workspace needs Node.js 22.12 or later. The admin console and the standalone starter use the same version of `@agent-gateway/ui`.

## Admin console contract and verification

In the ui directory, run npm ci, then npm run generate:api, npm run build and npm test.
The [generator](admin/scripts/generate-api.mjs) builds three files from [OpenAPI v1](../contracts/openapi-v1.json): types, first-screen routes and form structure, all in admin/src/generated/. Routes include the monitoring endpoints and the operations referenced in the admin console source. After a contract change or a new operation in the console, regenerate them and commit the result. CI regenerates the three files and checks for differences.

Interface text is in `admin/locales/`. The build checks it with `npm run check:locales`, and the rules are in [interface language](../DESIGN.md#介面語言) (Chinese). The admin console and the website each have their own language packs. The standalone starter and `@agent-gateway/ui` are a single-language sample and components whose text comes from the host.

After signing in, choose a workspace and project from the top bar. Submit a publication request from the agent or group list, and have another administrator confirm it under **Dual review**. Skills are saved as drafts on the skills page and then published.

The build creates gzip and brotli versions of static files, and the Gateway returns whichever the browser supports.

[Layout and browser checks](../DESIGN.md#驗收與聯動) (Chinese) use the built admin console with synthetic data. Verify real permissions and sign-in with a Gateway.

## Install and start

Run in `corgi/ui`.

```sh
npm ci
npm run build
npm run dev:starter
```

The starter runs at `http://127.0.0.1:5175` with local sample data. Select a task in the list to see it queued, running or failed, or submit a sample task with "新增任務" (new task). The static output is in `starter/dist/` and can be deployed on its own.

With the [Gateway running](../deploy/README.md#start-a-single-gateway-from-source), start the admin console in another terminal.

```sh
GATEWAY_API_PROXY_TARGET=http://127.0.0.1:8080 npm run dev:admin
```

The admin console runs at `http://127.0.0.1:5174`. With LDAP configured, sign in with an enterprise account and password. When both methods are enabled, platform administrators can choose to sign in with an admin token, using the token set at deployment. Later admin requests use an HttpOnly session cookie. Consumer workspace API keys are held by the host backend and shown once in the admin console when issued or rotated.

In production, let the Gateway serve the admin console by setting `GATEWAY_ADMIN_DIR` to the absolute path of `admin/dist/`. The console reads its public address and sign-in methods from the relative path `./config.json`. You can also mount `admin/dist/` in an existing static site. Provide the same deployment settings and use a same-origin proxy to forward `/v1/` at the site root to `/v1/` on the Gateway. Behind an HTTPS proxy, set `GATEWAY_PUBLIC_URL` to the public address the browser uses. The Gateway takes the origin from it to check write requests, and issues Secure cookies.

## Use the UI package in a host

The package provides `ConsoleShell`, `AppFrame`, `PageHeader`, `Button`, `Field`, `DataTable`, `StatusBadge`, `EmptyState`, `Loading` and `Notice`. To use components on their own, add the `ag-ui` class to a shared container in the host. Override variables such as `--rail`, `--rail-ink`, `--blue` and `--ground` on that container to apply the host's brand.

```tsx
import { ConsoleShell, TaskMonitor } from '@agent-gateway/ui';
import '@agent-gateway/ui/styles.css';

<ConsoleShell brand={brandLink} navigation={hostLinks} identity={sessionUser.displayName}>
  <TaskMonitor client={hostTaskClient} taskId={routeTaskId} />
</ConsoleShell>
```

The host provides the brand, navigation links and current identity. Have `hostTaskClient.getTask(id, signal)` call the host's own authorized backend and return `{ id, status, reason?, attempt?, updatedAt? }`. Hosts that already poll or receive live data can render `TaskProgress` directly. See the [starter entry](starter/src/main.tsx) for an example.

### Build a versioned package

Create the package file from `corgi/ui`, then run `npm install` on the consumer side and commit its lockfile. When you change the version, update `packages/design-system/package.json`, the consumer's version and this workspace's lockfile together.

```sh
set -eu
# Run in ui/ of an isolated copy. CONSUMER_WEB points to an isolated copy of the consumer.
web="$(cd "${CONSUMER_WEB:?set the consumer frontend directory}" && pwd)" || exit 1
mkdir -p "$web/vendor"
npm pack --workspace @agent-gateway/ui --pack-destination "$web/vendor"
cd "$web"
npm install --save-exact ./vendor/agent-gateway-ui-0.1.0.tgz
npm run build
```

When building a container image, include the package file in the consumer's Docker build context. The host provides the React runtime.
