# Personal NeoChat on Vercel

Import the repository root in Vercel. Use the **Other** preset, Node.js 24 and the build settings in `vercel.json`. Leave the output directory override off. The build writes the [Build Output API](https://vercel.com/docs/build-output-api/v3/primitives) package. One streaming function handles the UI, API and events. Its private Go process binds only to loopback. The Node.js launcher runs the Vercel Sandbox SDK. No SSH or separate app host is required.

## Set up once

Connect a dedicated Neon Postgres database and an Upstash Redis database through the Vercel Marketplace. Pick a region close to the function. These are separately metered managed services connected to the project. Sandbox snapshots are not the chat database. Keep production credentials out of preview deployments and protect older deployments.

| Production variable | Value |
|---|---|
| `DATABASE_URL` or `NEON_DATABASE_URL` | Neon pooled PostgreSQL connection string with TLS. Migrations run automatically on cold start with a transaction-scoped lock. |
| `REDIS_URL` | TLS Redis connection string beginning with `rediss://`. Use the TCP endpoint, not the REST URL. Enable persistence and disable eviction in the dashboard. Managed endpoints don't expose the local CONFIG checks. |
| `NEOCHAT_OWNER_KEY` | Unique sign-in secret, at least 32 characters. Generate once with `openssl rand -hex 32` or a password manager. Store it as sensitive and keep a copy for login. |

Enable [Vercel OIDC](https://vercel.com/docs/oidc) and Sandbox access for the project. The launcher obtains the deployment identity at request time. Never paste an account access token into the chat. Set `TERMINAL_ENABLED=false` to disable the cloud terminal. Vercel deployments have no local command fallback.

Deploy and sign in with the owner key. Under **Settings → Account**, enter your Polza API key. Under **Settings → General → Web search**, choose **Polza · Google**, **Perplexity Sonar Pro** or **Perplexity Sonar**. Search starts off until the first choice, which enables Auto. The composer can turn search On or Off independently. See [search and tools](polza.md).

## Behavior and limits

- PostgreSQL stores chats, files, settings and sessions. Redis coordinates request leases, budget counters, approvals and Stop across instances. Changing the owner secret and redeploying invalidates old sessions on the new deployment. Keep the same database to retain chats.
- The browser uploads large files in 3 MiB slices. The database assembles the file before normal validation. A later sliced upload purges abandoned slices over one hour old. Upstream model and file limits still apply.
- The function has a 300-second deadline. Chat generation uses 285 seconds per segment including tool calls and approval waits. Live notifications reconnect periodically. Unfinished stream replay and device connections are process-local. A cold restart, network loss or another instance may interrupt live updates. Reopen the conversation to fetch saved messages. Keep the tab connected during long jobs. For saved text chats the browser can continue an interrupted reply up to three times. Each continuation is a new billed model call. Private chats and media generation are excluded.
- The model requests the workspace instructions only on demand. A command or file operation creates or resumes a [Vercel Sandbox](https://vercel.com/docs/sandbox/sdk/javascript). A chat uses a stable sandbox name. Private answers use separate nonpersistent sessions. The default session lasts five minutes and may be extended for a command. Commands default to 60 seconds with a 180-second ceiling.
- For normal chats the SDK retains one recent automatic snapshot subject to Vercel expiration and storage billing. A deleted chat does not delete its sandbox. Manage snapshots separately in Vercel. Download important files or have the model send them into the chat. Do not rely on running processes surviving suspension.
- The production function has no host terminal. The optional desktop client requires a long-lived connection and is not part of this deployment path.

## Verify

Run `npm ci`, `npm run build` and `node --test scripts/*.test.cjs deploy/*.test.mjs` on Linux. For backend tests see [local setup](running-locally.md). After deployment verify sign-in, a saved chat after reload, search with each selected engine and a small calculation. Confirm the first command shows **Allocating cloud sandbox**, then **Running a command**. Repeating while warm should skip allocation. Model calls, search, sandbox compute and storage may incur charges.
