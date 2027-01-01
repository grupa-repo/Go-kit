# CLAUDE.md

**go-kit** — Go packages shared by Grupa's Go services. Module `github.com/grupa-repo/go-kit` (lowercase; the repository is `grupa-repo/Go-kit`). A library: nothing here runs or deploys on its own.

## Commands

- `go vet ./...` · `go test -race ./...` · `gofmt -l .` (must print nothing)
- CI (`.github/workflows/ci.yml`) runs those plus staticcheck on every push and pull request.

## Before changing a package

What each package does, and why, is in its package comment (`go doc ./httpserver`) and the README's table. Keep the reasons there, next to the code, and don't list packages here. These look like things to tidy up and are not:

- **`secret.Fingerprint` must never change.** Services and tools compare its output with each other, so a new algorithm makes identical secrets look different. The test pins known values.
- **`appenv.IsDeployed` and `DocsEnabled` have opposite shapes on purpose**, a deny-list and an allow-list. Do not unify them.
- **`httpserver`'s timeouts are sized around Heroku's router**: write just over its 30 s, idle over its 90 s. Lowering either breaks requests in ways no test here shows.
- **`ratelimit` counts in memory, per process.** That is right for one dyno and wrong once a service scales out.
- **`applog` must not import sentry-go.** It takes hooks, and `appsentry` supplies one.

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
