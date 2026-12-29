# bookworm-api

Backend for [Bookworm](https://github.com/dragunovartem99/bookworm), an opening trainer built from Lichess
studies. It gives users cross-device sync without ever storing study PGNs or move trees on the server.

Frontend: https://dragunovartem99.github.io/bookworm. API: https://bookworm.dragunov.dev.

## What it stores (and deliberately doesn't)

In one SQLite file (`modernc.org/sqlite`, pure Go, no CGO):

- `users`: Lichess `id` and `username`, the Lichess OAuth token encrypted at rest (AES-256-GCM, key
  derived from `SESSION_SECRET`), and a per-user monotonic sync counter `seq`.
- `user_studies`: study id, title, legacy color/chapter columns, a `deleted` tombstone flag, `updatedAt`
  (client LWW timestamp) and `seq`. No PGNs, no move trees.
- `card_progress`: `cardKey` → `dueAt`, `interval`, `reviews`, `lapses`, `reviewedAt` (Unix milliseconds
  for times), `deleted` (reset tombstone) and `seq`. Only reviewed or tombstoned cards exist.
- `user_stats`: optional one row per user with gamification counters — `totalPoints`, `streakDays`, `lastDay`
  and `updatedAt` (last writer wins by `updatedAt`), plus `seq`. Synced through the `stats` field of `/sync`.

Schema changes are applied through versioned migrations (`PRAGMA user_version`); never edit `schemaV1`
retroactively, only append a new migration slice.

Signing in does not require a password or an allow-list: any Lichess account can sign in and sees only its
own rows. Sessions are stateless HMAC-SHA256 tokens (`SESSION_SECRET`), valid for 90 days, so no session
table or shared session store is needed.

## Lichess traffic stays on the client

The server never proxies study PGNs. Browsers fetch study lists and PGNs **directly from `lichess.org`**
using their own IP and rate-limit budget:

1. Browser runs Lichess OAuth PKCE (`study:read`) and posts the access token to `POST /auth/lichess`.
2. Server verifies it against `https://lichess.org/api/account`, stores it encrypted and returns its own
   session token.
3. On another device or tab, the browser can fetch that Lichess token via `GET /auth/lichess/token`
   (Bearer session auth) so private studies open immediately without another Lichess redirect. Or the
   user can simply do the one-click Lichess PKCE redirect again.
4. Browser pulls `GET /sync?since=0`, then fetches each study's PGN straight from Lichess and merges it
   locally. Study sync afterwards only happens on explicit user action, keeping browser IndexedDB authoritative
   offline.

`LICHESS_URL` (optional, default `https://lichess.org`) overrides the Lichess base URL.

## API

Contract in [`openapi.yaml`](openapi.yaml). Every failure answers with `{ "error": string }`.

| Endpoint | Auth | What it does |
| --- | --- | --- |
| `GET /health` | none | Liveness check |
| `POST /auth/lichess` | none (rate limited 10/10 min per IP) | `{accessToken}` → `{token, expiresAt, user}` |
| `GET /me` | Bearer session | `{id, username}` of the caller |
| `GET /auth/lichess/token` | Bearer session | Returns the stored Lichess `accessToken`, or 404 |
| `DELETE /auth/lichess/token` | Bearer session | Removes the stored Lichess token (keeps progress) |
| `GET /sync?since=N` | Bearer session | Rows with `seq > N` plus the current `seq` (`since=0` = full state) |
| `POST /sync` | Bearer session | Applies `{since, studies, progress}` and returns rows with `seq > since` plus new `seq` |

### Sync semantics

- **Per-card last-write-wins by `reviewedAt`**: `ON CONFLICT ... DO UPDATE ... WHERE excluded.reviewed_at >=
  card_progress.reviewed_at` runs inside a single `BEGIN IMMEDIATE` transaction. `deleted: true` rows are
  tombstones for card/chapter/study resets (`reviewedAt` = deletion time). Deleting a study also marks its
  progress rows as deleted tombstones and bumps their `reviewed_at` to at least the study tombstone's
  `updatedAt`, so stale concurrent non-deleted card writes cannot revive them. Study tombstones travel
  in both delta and full syncs so clients never resurrect deleted studies.
- **Study list last writer wins by `updatedAt`**, including `deleted: true` tombstones. Legacy clients
  sending `updatedAt: 0` get server current time.
- **Stats last writer wins by `updatedAt`**: `GET /sync` returns `stats` only when its row is newer than
  `since`; `POST /sync` always includes current `stats` (when present), so losing stats pushes also get
  the winning value back immediately.
- **Every pushed key gets a winner back**: losing study/card writes keep their old `seq`, and the server
  explicitly includes their current winning rows in the same response.
- **Sequence cursor**: a non-empty `POST /sync` batch increments `users.seq` by one and stamps written rows
  with the new batch `seq`. Empty batches are read-only and leave `seq` unchanged. If a client sends a
  cursor ahead of the server's (e.g. after a database restore), it is clamped safely.
- **Database epoch**: every `/sync` response carries `epoch`, a random ID stored in `app_meta` on first
  database creation. Deleting the SQLite file creates a new `epoch`; clients that see their stored
  `epoch` change discard local card progress and gamification stats to match the fresh server.

## Configuration

See [`.env.example`](.env.example). `PORT`, `DB_PATH`, `ALLOWED_ORIGIN` (comma-separated origins, or `*` for
local experiments) and `SESSION_SECRET` (32+ characters, `openssl rand -hex 32`) are required; the process
refuses to start and names all missing variables at once. `SESSION_SECRET` signs session tokens and derives
the token-encryption key: rotating it signs everyone out and makes old stored Lichess tokens undecryptable
(users then just reconnect Lichess once).

## Local development

Requires Go 1.26+.

```sh
cp .env.example .env.development   # fill SESSION_SECRET
make run
```

`make` runs `fmt-check`, `lint` (golangci-lint pinned in `tools/go.mod`), `vet` and race-enabled tests.

## Deployment

Deploy `bookworm-api` before the frontend when rolling out sync protocol fields: the API
is backward-compatible with older clients (`updatedAt: 0` defaults to server time, omitted
`deleted` is optional), while newer clients send fields older API builds reject.

Pull requests run `make fmt-check`, `lint`, `vet` and `test` through [pipes](https://github.com/dragunovartem99/pipes)
`ci-checks`. Pushes to `main` run the same checks first, then pipes `deploy-vps` (strategy `checkout`) builds a
static linux/amd64 binary on the runner, rsyncs it to `bin/bookworm-api` on the VPS, resets the checkout and
runs [`deploy.sh`](deploy.sh). `deploy.sh` builds a distroless nonroot image from that binary, keeps the
SQLite database on the `bookworm-api_bookworm-data` Docker volume and installs the Caddy site.

Caddy serves `bookworm.dragunov.dev` and proxies to `127.0.0.1:50008`; the container port is published on
loopback only. The repo is listed in `dragunovartem99/infra` `projects.yaml`, so `infra/apply.sh` manages its
VPS secrets, deploy key, `/www/bookworm-api` checkout and initial deploy. Nightly infra backups include
`/www/bookworm-api/.env` and the Docker volume.

One-time DNS and `.env` on the VPS:
- DNS: an A record for `bookworm.dragunov.dev` pointing at the VPS IP (`5.129.224.36`); Caddy issues TLS
  automatically once it resolves.
- `/www/bookworm-api/.env`: `ALLOWED_ORIGIN=https://dragunovartem99.github.io` and a 32+ character
  `SESSION_SECRET` (`PORT` and `DB_PATH` are set by `docker-compose.yaml`).
