# fore-cast

Books real golf tee times through a club's API: a Go API and cron jobs, a Next.js UI, Postgres.

- `cmd/`: entry points (`web`, `scheduler`, `cleanup`, `createuser`)
- `internal/`: `booker` (club client and dry-run mock), `runner` (retry loop), `preset`, `handlers`, `deps` (config)
- `ui/`: Next.js app, unit tests in `src/`, Playwright tests in `e2e/`
- `migrations/`, `railway/` (plus `ui/railway.toml`)

## Before running anything that can reach the club

Real bookings cost the user. Without the owner's approval, do not run a command marked **real** or use a UI pointed at a live (not dry-run, not mock) API.

In `make` targets a variable comes from the `make` command line first, then `.env.development` (the Makefile includes it), then the shell. So `BOOKER_DRY_RUN=true make web` is **real** if the file says `false` or `0` (both mean off).

| Command | Club API |
|---|---|
| `make scheduler` | **real** unless `BOOKER_DRY_RUN` is true in the order above |
| `go run ./cmd/web`, `go run ./cmd/scheduler`, built binaries | **real** unless `BOOKER_DRY_RUN=true`; here the shell wins over the file |
| `make web` | dry run, but **real** if the file or, failing that, the shell says `false` or `0` |
| `make BOOKER_DRY_RUN=true web` | mock |
| `make scheduler-dry` | mock (the recipe sets it, overriding all three) |
| `make ui-mock`, `make ui-mock-admin` | no Go server |
| `make ui` | **real** if the API it points at is (`NEXT_PUBLIC_API_BASE_URL`, default local `:8080`) |

- A dry run mocks only the club. It still reads and writes the database in `DATABASE_URL` (run status, history, skip flags, overrides) and sends real push notifications. Use a local database.
- Binaries load `.env.development` only when `APP_ENV=development` is set.

## Commands

| | Go | UI (from the repo root) |
|---|---|---|
| Setup | `make db-up`, `make db-migrate` | `make ui-install` (CI: `cd ui && npm ci`) |
| Run | `make BOOKER_DRY_RUN=true web` | `make ui` or `make ui-mock` |
| Format | `make fmt` | `cd ui && npx prettier --write <changed files>` (not in CI) |
| Lint | `make lint` (CI) | `make ui-lint` (CI) |
| Test | `make test` (CI; needs Docker) | `cd ui && npm run test` (CI) |
| Build | `make build-all` (not in CI) | `make ui-build` (CI) |
| E2E | | `make e2e-install` once, `make e2e` (CI; mocked API) |

`make check` runs format, lint and Go tests. `make generate` regenerates mocks. Format and lint before pushing. `npm run format` rewrites many unrelated files; `make ui-install` can rewrite `package-lock.json`.

## Rules

- One club account has one session: each login invalidates the previous token. A local real-API run can break a production run in progress. Share a token across workers (`sharedRefresh` in `cmd/scheduler/main.go`), and keep `BlockDuringRun` on member routes that call the club.
- Club usernames are case-insensitive: compare them that way (`dedupeClubAccounts`, `Upsert` in `internal/credentials`).
- Try courses one after another, never in parallel: they share one account's rate limit.
- Keep the check-to-book wait: the club rejects a book sent too soon after the check (`DefaultCheckToBookDelay`, `internal/booker/delay.go`).
- Keep the minimum run timeout: a shorter run cannot get through the wait and rate-limit backoffs to book (`MinTimeoutDuration`, `internal/preset/preset.go`; backoffs in `DefaultWaits`, `internal/runner/runner.go`).
- Bookings open at 22:00 Malaysia time. Tests and dry runs cannot prove a scheduler change; only a real nightly run does. Say so in the pull request.

## Deployment

- Merging to `master` deploys each Railway service whose watch paths match. Pending migrations run when a Go service starts.
- Do not deploy or start the production scheduler without the owner's approval.
- Railway stops reading `railway/*.toml` on 2027-01-01. The same settings are saved on the services, so from that date editing a toml file does not change production; the owner must change the service setting.
