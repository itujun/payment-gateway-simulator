# PayWaySim

[![CI](https://github.com/itujun/payment-gateway-simulator/actions/workflows/ci.yml/badge.svg)](https://github.com/itujun/payment-gateway-simulator/actions/workflows/ci.yml)

English | [Bahasa Indonesia](README.id.md)

A payment gateway and e-wallet simulator. Users hold wallets and send money to each other, while merchants accept payments through an API and receive signed webhooks. Top-ups run through the Midtrans Sandbox.

> **Status:** early development. Phase 0 (project scaffolding, CI, initial database schema) is done. Features arrive in Phase 1 onward, see [docs/tasks-paywaysim.md](docs/tasks-paywaysim.md).

## Tech Stack

| Part | Technology |
|---|---|
| Backend | Go 1.27, Gin, pgx, go-redis, zap |
| Database | PostgreSQL 18, golang-migrate |
| Cache and idempotency | Redis 8 |
| Frontend | React 19, TypeScript 7, Vite 8, Tailwind CSS v4, shadcn/ui |
| Tooling | Docker Compose, GitHub Actions, golangci-lint, oxlint, Prettier |

## Repository Layout

```
backend/    Go API (Clean Architecture: handler -> usecase -> domain <- repository)
frontend/   React app
docs/       PRD, architecture, database design, task list (in Indonesian)
```

## Prerequisites

- [Docker](https://docs.docker.com/get-docker/) with Docker Compose v2

Only for development outside Docker:

- Go 1.27.3 (the `go` directive in `backend/go.mod` downloads it automatically when your Go is older)
- Node.js 24, see `frontend/.nvmrc` (with nvm: `nvm use` inside `frontend/`)
- [`migrate`](https://github.com/golang-migrate/migrate) CLI v4.19.1, to run migrations from the host
- [`golangci-lint`](https://golangci-lint.run/) v2.15.0, to run the backend linter

## Quick Start (Docker)

Run every backend service in containers:

```bash
git clone https://github.com/itujun/payment-gateway-simulator.git
cd payment-gateway-simulator
docker compose up -d --build
```

Compose starts PostgreSQL and Redis, runs the migrations once, then starts the API on `http://localhost:8080`. Check it:

```bash
curl http://localhost:8080/api/v1/health   # {"status":"OK"}, the process is running
curl http://localhost:8080/api/v1/ready    # {"status":"OK"}, PostgreSQL and Redis are reachable
```

The interactive API docs (Swagger UI) are at <http://localhost:8080/api/docs/>. Log in through `POST /auth/login`, then paste `Bearer <access_token>` into **Authorize** to try routes that need a login. To give a new wallet some balance, log in as a `user` and call `POST /wallet/topup/simulated` with an `Idempotency-Key` header and a body such as `{"amount":"50000"}` (needs `ENABLE_SIMULATED_TOPUP=true`). To top up through a real Midtrans payment page instead, see the next section.

To see the frontend, start the dev server (it proxies `/api` to port 8080):

```bash
cd frontend
npm install
npm run dev
```

Open `http://localhost:5173`, register a user, and log in. The **Top-up** page (`/user/topup`) offers the simulated top-up and, when `MIDTRANS_SERVER_KEY` is set, the Midtrans one. To try a transfer, register a second user, copy its wallet number from its dashboard, and send money from the **Transfer** page (`/user/transfer`); the summary step is shown before anything is sent, and a retry after a lost response reuses the same `Idempotency-Key`, so the money never moves twice. To try a merchant payment, register a merchant (the **Register** page has a merchant tab). Its dashboard (`/merchant`) shows the merchant balance, the API key prefix with a rotate button (the new key is shown once), the default callback URL and the webhook secret, and the payment requests and refunds in two tabs. Create an invoice from **Create invoice** (`/merchant/payments/new`: amount, optional description, expiry, and a callback URL when no default is set; sent with an `Idempotency-Key`, so a retry never creates a second invoice), copy the payment link, open it (`http://localhost:5173/pay/<id>`) as a user, and press **Pay**. A merchant's server does the same through the Payment API, `POST /payments` with the API key. A user who is not logged in is sent back to the invoice after logging in. Back on the merchant dashboard, the paid invoice has a **Refund** button: confirm it with an optional reason, and the full amount goes back to the payer's wallet. A refund the merchant balance cannot cover is recorded as failed, no money moves, and the invoice stays paid.

Stop everything with `docker compose down`. Add `-v` to also delete the database volume.

## Midtrans Sandbox Top-ups (Optional)

Real top-ups go through Midtrans Sandbox: no real money moves, but the payment page, the notification, and its signature are Midtrans' own. The balance changes only after PayWaySim receives the notification, checks its signature, and asks Midtrans for the payment status again.

1. Create a free [Midtrans](https://dashboard.sandbox.midtrans.com) Sandbox account and put the server key (`SB-Mid-server-...`) in `.env` as `MIDTRANS_SERVER_KEY`.
2. Midtrans must be able to reach your machine. Start a tunnel to the API port, for example with an ngrok static domain:

   ```bash
   ngrok http --url=<your-domain>.ngrok-free.dev 8080
   ```

3. Set `MIDTRANS_NOTIFICATION_URL=https://<your-domain>.ngrok-free.dev/api/v1/webhooks/midtrans` in `.env`, then run `docker compose up -d` so the API restarts with the new values.
4. Log in as a `user` and call `POST /wallet/topup` with a body such as `{"amount":"50000"}` (whole rupiah, Rp10,000 to Rp10,000,000, no `Idempotency-Key`). The response is a `pending` top-up with a `redirect_url`; the balance has not changed yet. The frontend **Top-up** page does the same and opens `redirect_url` for you.
5. Open `redirect_url`, pick a method such as BCA Virtual Account, and pay it in the [Midtrans Sandbox simulator](https://simulator.sandbox.midtrans.com).
6. Midtrans sends the notification to `POST /api/v1/webhooks/midtrans`. `GET /wallet/topups/{topup_id}` now reports `paid` with a `paid_at`, `GET /wallet` shows the new balance, and `GET /wallet/transactions` shows a `topup` entry. A repeated notification never adds the balance twice. After you finish in Snap, the browser returns to the frontend **Top-up Status** page (`/user/topups/finish`, from `MIDTRANS_FINISH_URL`), which checks the status every 3 seconds for up to 2 minutes and shows the result.

The payment link expires after 60 minutes; an expired or cancelled payment marks the top-up `expired` or `failed` without touching the balance. Without `MIDTRANS_SERVER_KEY`, both Midtrans routes return 404 and the simulated top-up above stays available.

## Development Without Docker for the API

Run only PostgreSQL and Redis in Docker, and the API with `go run`, so code changes apply on restart without rebuilding an image.

```bash
cp .env.example .env                 # once, from the repo root
docker compose up -d postgres redis

cd backend
make migrate-up                      # needs the migrate CLI
set -a; source ../.env; set +a       # load .env into the shell
go run ./cmd/api/main.go
```

Use either this setup or the `api` container, not both: they listen on the same port. Run `docker compose stop api` first if it is running.

## Creating an Admin Account

There is no public sign-up endpoint for admins: an admin account is created by whoever has access to the server and the database. The password is read from standard input, so it never shows up in the shell history or the process list, and it follows the same rules as a regular sign-up.

Locally (from `backend/`, with `.env` loaded as above):

```bash
read -rs ADMIN_PASSWORD              # type the password; it is not echoed
printf '%s\n' "$ADMIN_PASSWORD" | go run ./cmd/admin -email admin@paywaysim.id
unset ADMIN_PASSWORD
```

With the Docker stack, the image ships the same command as `/admin` (from the repo root):

```bash
read -rs ADMIN_PASSWORD
printf '%s\n' "$ADMIN_PASSWORD" | docker compose exec -T api /admin -email admin@paywaysim.id
unset ADMIN_PASSWORD
```

The command needs only `DATABASE_URL`. Then log in on the frontend login page (or through `POST /api/v1/auth/login`); the access token carries the `admin` role. The admin panel (`/admin`) lists every account with a role filter and email search, and deactivates or reactivates user and merchant accounts (deactivating also revokes all their sessions); admin accounts cannot be changed from the panel. **Transactions** (`/admin/transactions`) shows the whole ledger, filtered by type, owner (click an email, or **View transactions** on an account), and WIB date range. **Webhooks** (`/admin/webhooks`) is the delivery log for every merchant (status, attempts, last HTTP status and error), filtered by status or merchant, with a **Resend** button for events that failed after all retries.

## Logs

The API writes one structured log line per request (zap; JSON when `APP_ENV=production`, readable text in development) with `request_id` (also returned in the `X-Request-ID` header), `method`, `route` (the route pattern, such as `/api/v1/payments/:id`), `path` (never the query string), `status`, `latency`, `client_ip`, and, after login, `user_id` (plus `merchant_id` for API key calls). Every other log line of that request carries the same `request_id`, and `user_id` once the login has been checked. Level follows the outcome: `info` for 2xx/3xx, `warn` for 4xx, `error` for 5xx. A request the client abandoned (closed tab, dropped connection) is logged as `info` with `client_canceled: true`, so `error` lines are only real server problems. Redis client warnings go through the same logger (`component: go-redis`). In production, filter with `jq`, for example `docker compose logs --no-log-prefix api | jq 'select(.level=="error")'` or `jq 'select(.user_id=="<id>")'`.

## Common Commands

Backend (from `backend/`):

| Command | Purpose |
|---|---|
| `make test` | Unit tests with the race detector, same as CI |
| `make test-integration` | Unit tests plus integration tests against a real PostgreSQL started by testcontainers-go (needs Docker running), same as CI |
| `make lint` | golangci-lint, same as CI |
| `make docs` | Regenerate the API docs (OpenAPI 2.0) in `internal/apidocs` from the swag annotations; CI fails if they are stale |
| `make migrate-up` | Apply all pending migrations (`n=2` for only two) |
| `make migrate-down` | Roll back one migration (`n=2` for two) |
| `make migrate-version` | Show the current schema version |
| `make migrate-create name=create_xxx` | Create a new migration pair |

Load and concurrency test: `go test -race -tags=integration -count=1 -run TestLoad_ -v ./internal/handler/http/` sends up to 158 money requests at once (transfers, refunds, a rate-limited burst) through the full router with the real rate limiter, idempotency, PostgreSQL, and Redis, then proves no money was created or lost. Method, results, and mutation checks: [docs/load-test.md](docs/load-test.md) (in Indonesian).

Frontend (from `frontend/`):

| Command | Purpose |
|---|---|
| `npm run dev` | Dev server on `localhost:5173` |
| `npm run build` | Type check and production build into `dist/` |
| `npm run lint` | oxlint, warnings fail the run |
| `npm run format` | Format with Prettier |

## Configuration

The API reads its configuration from environment variables and refuses to start when one is missing or a dependency is unreachable. Local values live in [.env.example](.env.example):

| Variable | Description |
|---|---|
| `APP_ENV` | `development` (readable logs, debug level) or `production` (JSON logs) |
| `PORT` | HTTP port of the API |
| `DATABASE_URL` | PostgreSQL connection string |
| `REDIS_URL` | Redis connection string |
| `WEBHOOK_SECRET_ENCRYPTION_KEY` | AES-256 key (base64 of 32 bytes) that encrypts merchant webhook secrets. Generate a new one for production with `openssl rand -base64 32` |
| `JWT_SECRET` | HMAC key (base64 of 32 bytes) that signs login access tokens. Must differ from `WEBHOOK_SECRET_ENCRYPTION_KEY`; generate a new one for production the same way |
| `TRUSTED_PROXIES` | Optional. Comma-separated IPs or CIDRs of reverse proxies (e.g. Caddy) allowed to pass the real client IP via `X-Forwarded-For`. Empty means none: the client IP comes from the connection, so it cannot be spoofed with a header. `/0` is rejected |
| `ENABLE_API_DOCS` | Optional, `true` or `false` (default). Serves Swagger UI at `/api/docs/`. On in `.env.example` and compose for local work; keep it off in production unless the docs should be public |
| `ENABLE_SIMULATED_TOPUP` | Optional, `true` or `false` (default). Adds `POST /wallet/topup/simulated`, which adds balance to the caller's wallet without any payment (whole rupiah, Rp10,000 to Rp10,000,000, 10 per minute per user). A demo fallback for when Midtrans Sandbox is unavailable; when off, the route does not exist (404), and the public `GET /config` reports it as `simulated_topup`. On in `.env.example` and compose for local work |
| `PUBLIC_APP_URL` | Optional. Frontend origin without a path, e.g. `https://paywaysim.example`, used to build each invoice's `checkout_url` (`<PUBLIC_APP_URL>/pay/<payment_id>`). Empty makes `checkout_url` null. `http://localhost:5173` (Vite) in `.env.example` and compose |
| `MIDTRANS_SERVER_KEY` | Midtrans server key (Dashboard → Settings → Access Keys; sandbox keys start with `SB-Mid-`). Secret: used for Snap API Basic Auth and webhook signatures. Optional in development, where empty turns Midtrans top-ups off so the stack runs without a Midtrans account (`GET /config` reports it as `midtrans_topup`); required when `APP_ENV=production` |
| `MIDTRANS_ENV` | `sandbox` (default) or `production`. Separate from `APP_ENV`: a deployed PayWaySim still uses the sandbox, so no real money moves. A sandbox key with `production` is rejected at startup |
| `MIDTRANS_NOTIFICATION_URL` | Optional. Absolute `https://` URL that Midtrans calls after a payment, sent per transaction (`X-Override-Notification`); its path is `/api/v1/webhooks/midtrans`. For local work, use a tunnel such as ngrok. Empty uses the Notification URL in the Midtrans dashboard |
| `MIDTRANS_FINISH_URL` | Optional. Absolute `http://` or `https://` frontend page the browser returns to after Snap. Empty uses the Finish URL in the Midtrans dashboard |
| `MIDTRANS_TIMEOUT` | Optional, default `8s`. Time limit for one Midtrans API call, above 0 and at most `15s` |
| `PAYMENT_EXPIRY_INTERVAL` | Optional, default `1m`. How often the background scanner marks overdue pending invoices as `expired`, from `1s` to `1h`. Checkout checks the deadline itself, so this only affects how soon invoice lists show `expired` |
| `PAYMENT_EXPIRY_BATCH_SIZE` | Optional, default `500`. Maximum invoices marked in one database update, from `1` to `10000`; the scanner repeats batches until none are left |
| `WEBHOOK_ALLOW_PRIVATE_TARGETS` | Optional, `true` or `false` (default). SSRF protection for merchant webhooks: when off, a `callback_url` pointing at `localhost` or a private, loopback, or link-local IP (e.g. `169.254.169.254`) is rejected with 400. `true` allows such targets for a webhook receiver on your own machine; on in `.env.example` and compose, and the server refuses to start with `true` when `APP_ENV=production` |
| `WEBHOOK_TIMEOUT` | Optional, default `10s`. Time limit for one webhook attempt to a merchant (connect to response body), from `1s` to `30s`. A merchant that is slower is recorded as failed and retried. A claimed event is hidden from other workers for this value plus 15 seconds |
| `WEBHOOK_WORKERS` | Optional, default `5`. Webhooks sent at the same time, and events taken per round, from `1` to `50` |
| `WEBHOOK_POLL_INTERVAL` | Optional, default `5s`. How often the webhook worker looks for due events, from `1s` to `1m`. A successful payment wakes the worker right away, so this mostly paces retries |
| `WEBHOOK_MAX_ATTEMPTS` | Optional, default `5`. Delivery attempts before a webhook gives up as `failed`, from `1` to `20` |
| `WEBHOOK_RETRY_BASE` | Optional, default `30s`. Wait after the first failed attempt, from `1s` to `1h`; it doubles after each failure and is shifted randomly by up to ±20% (default: about 30s, 1m, 2m, 4m). Use `2s` for a quick retry demo |

## Troubleshooting

- **`bind: address already in use` on port 8080:** the `api` container and `go run` are both running. Stop one of them.
- **The API still uses old values after editing `.env`:** the shell keeps the variables it loaded earlier. Run `set -a; source ../.env; set +a` again.
- **`WEBHOOK_SECRET_ENCRYPTION_KEY is required` or `JWT_SECRET is required` at startup:** your `.env` was copied before this variable existed. Copy the line from `.env.example`, then load `.env` again.
- **`/ready` returns 503:** PostgreSQL or Redis is down. The response hides which one; the API log names it (`docker compose logs api` when running in Docker). Start them with `docker compose up -d postgres redis`.
