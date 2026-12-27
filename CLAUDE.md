# CLAUDE.md

**go-kit** — Go packages shared by Grupa's Go services. Module `github.com/grupa-repo/go-kit` (lowercase; the repository is `grupa-repo/Go-kit`). A library: nothing here runs or deploys on its own.

## Commands

- `go vet ./...` · `go test -race ./...` · `gofmt -l .` (must print nothing)
- CI (`.github/workflows/ci.yml`) runs those plus staticcheck on every push and pull request.

## Packages

- `apperr/` — errors whose message is safe for an API caller; `Message(err)` extracts it, `""` otherwise.
- `problem/` — the `application/problem+json` error body.
- `requestid/` — `X-Request-ID` middleware and `FromContext`. Rejects inbound values that are unsafe to log.
- `httpsonly/` — `New(errorCode)` middleware keyed on `X-Forwarded-Proto`: plain-HTTP `GET`/`HEAD` → 308 to https, any other plain-HTTP request (WebSocket upgrades too) → 403 problem body, HTTPS → `Strict-Transport-Security`. The last value of the header wins (the proxy's own). No header passes through, which is what keeps local runs and tests working. The error code is the caller's, since each service keeps its own style.
- `ratelimit/` — `New(Rate{Burst, Every})` token buckets per key; `Middleware(l, key, errorCode)` answers 429 with `Retry-After` (whole seconds, at least 1), and an empty key is not counted; `Refuse` for a handler that checks a `Limiter` itself; `ClientIP` takes the last `X-Forwarded-For` entry, the same rule as auth-service. In memory, per process: right for one dyno, wrong once a service scales out. Tests set the clock through `export_test.go`.
- `httpjson/` — `Write` and `Decode` (1 MiB cap, `ErrNoBody`, `ErrTooLarge`). `LimitBodies(max, errorCode)` middleware: 413 for a declared length over `max`, `http.MaxBytesReader` on anything else.
- `apidocs/` — `Register(router, enabled, title, spec)`; disabled means not registered, so the paths 404. `Router` is a one-method interface chi satisfies.
- `sqlpool/` — `Open(ctx, driver, dsn, Limits)`; `MaxOpen` is required. Tests use a fake `database/sql` driver, no database.
- `appenv/` — `IsDeployed` (deny-list of local names) and `DocsEnabled` (allow-list). The opposite shapes are deliberate; do not unify them.
- `secret/` — `Fingerprint`. Its output is compared across services and tools, so the algorithm must never change; the test pins known values.
- `httpserver/` — `Server.Run(ctx)` drains in-flight requests on cancel; `SignalContext` cancels on SIGINT/SIGTERM. Tests use `Serve` on a `127.0.0.1:0` listener. Default timeouts: read 30 s, write 35 s (just past Heroku's 30 s first-byte limit, so the router's H12 fires first), idle 120 s (must stay over the router's 90 s, or the server races it closing idle connections). They stop at a WebSocket upgrade: net/http clears deadlines on Hijack.
- `applog/` — `New(Options)` returns an independent `*Logger` each call (no singleton). `ParseLevel` maps unknown names to info. `Ctx(ctx)` stamps `request_id` (`FieldRequestID`, shared by every service); `WithReqID` is deprecated. Takes `Hooks`; it must not import sentry-go.
- `appsentry/` — `Init(Options)` and `Hook()`. The hook is a no-op until `Init` enables a client, and flushes on a fatal event because the process exits before a deferred flush runs. Tests swap the transport through `export_test.go`; nothing is sent.

## Rules

- **Only what more than one service needs.** Code one service uses belongs in that service.
- **Standard library only** unless asked. Every dependency added here lands in every consumer. zerolog and sentry-go are the two that were asked for; keep them inside `applog` and `appsentry`.
- **Nothing service-specific:** no hostnames, app names, error codes, configuration or credentials. Write every file as if the repository were public.
- **An exported name is contract.** Changing or removing one breaks consumers at their next version bump: add, do not rename, and call out any breaking change so the tag gets a major (or, before v1, a minor) bump.
- **JSON field names in `problem` are API contract** with clients. Never change them.
- **A change is not live until it is tagged and each consumer bumps its `go.mod`.** Say so when finishing work here.
- **Never move or reuse a tag.** Go's checksum database pins each version's contents.
- Every package has tests; a new exported function comes with one.
- Commit to `main`. Do not create a branch unless asked.
