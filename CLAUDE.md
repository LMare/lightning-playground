# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

A personal playground: a Go + HTMX web app that drives LND (Lightning) nodes on a Bitcoin **simnet** (btcd), deployable via docker compose or Kubernetes (kind + Helm). Module path: `github.com/Lmare/lightning-playground` (Go 1.25). README/docs are partly in French.

Branch `refacto/hexagonal` migrates the backend from layered ("clean") architecture to hexagonal (ports & adapters). `master` still has the old layout (`backend/handler`, `backend/service`, ...); this file describes the hexagonal layout.

## Commands

```bash
go build ./... && go vet ./...          # CI compile + vet
go test ./...                           # all tests (unit + integration)
go test ./api/internal/integration -run TestName -v   # single test
go test -coverpkg=./... -coverprofile=cover.out ./... -count=1   # CI coverage run (Codecov; ignores *.pb.go and testsupport)

go run ./api/cmd          # run api locally (needs Postgres, see below; migrations are read from ./migrations); UI and API on :8080, ops on :9090

docker buildx bake                 # build all images (docker-bake.hcl)
docker compose up -d               # app (UI + API) on :3000 -> api :8080
make all                           # Kubernetes: bake, kind cluster, load images, postgres (helm), deploy, hosts, monitoring
make refresh-new-version           # bump version.txt (sed across yaml/env/bake files), rebuild app images, reload, redeploy
make check-deps                    # verify docker/kind/kubectl/buildx/helm
```

LND wallets must be created manually on first launch (`lncli --network=simnet create` in each lnd container/pod); see README.md.

## Architecture

Entrypoints: `api/cmd` (api binary: `main.go` + `migration.go`; it is the only web server: it serves the pages, the static assets, the HTMX fragments and the JSON), and `cmd/{sidecar-api,sidecar-btcd,sidecar-lnd}` (each its own image; sidecars live in `sidecar/` and handle file/Kubernetes concerns such as macaroon/cert sharing; `sidecar-btcd mine` is the periodic miner, see `sidecar/miner/`). There is no frontend service any more. `config.go` at the repo root is the shared env-driven `Config` (`.env`).

Two listeners in the api binary: the **app** port `API_PORT` (8080; pages, `/asset/`, `/node/panel`, and the API under `/api/v1/` (`/api/v1/lightning/*`, `/api/v1/users`, `/api/v1/stream-event`, `/api/v1/version`); the only one behind the ingress and published by compose) and the **ops** port `API_OPS_PORT` (9090; `/health`, `/ready`, `/metrics`; cluster-internal, not published, not exposed by the ingress; `/ready` answers 503 while the NATS connection is down, when `NATS_URL` is set). Both routers share one Prometheus registry; only the app router is instrumented.

The API (`api/internal/`) is hexagonal, split in `business/` and `infra/` (rule: `business` never imports `infra`, `bootstrap`, `testsupport`, the LND protobuf package or root config; enforced by `api/internal/archtest/architecture_test.go`):
- `business/<context>/` with `domain/`, `port/` (outbound interfaces), `application/` (use cases, depend only on ports). Two contexts, independent from each other:
  - `lightning` — domain: `NodeID` (validated), `NodeSummary` (with `WalletState`), `NodeInfo`, `PeerAddress`, `Channel` (with `ChannelPoint` `txid:index` and `ChannelStatus`: `active`/`inactive`/`pending_open`/`closing`/`force_closing`; `IsClosable`), `PaymentUpdate`, `WalletState` (`IsReady`: `rpc_active`/`server_active`), business errors (no json tags). Ports: `NodeRepository`, `NodeInspector` (`GetSummary`, `GetWalletState`, `GetInfo`, `UpdateAppearance`), `WalletGateway` (`Unlock`), `ChannelGateway` (`AddPeer`, `OpenChannel`, `ListChannels`, `CloseChannel(..., force bool)` returning the closing txid), `PaymentGateway`, `PaymentProgress`, `PaymentNotifier`. Services: `NodeService` (`ListNodes` keeps every node with its wallet state; `UnlockWallet`), `ChannelService` (`AddPeer`, `OpenChannel`, `ListChannels`, `CloseChannel`, which pre-checks the channel state before calling the gateway), plus invoices and payments.
  - `user` — demo user listing (`UserRepository.FindAll`).
- `infra/` adapters, one folder per technology:
  - `grpc/lnd` — `Gateway` implements the 4 LND ports; `GrpcClientFactory`/`ConnectionResolver` build the connection from config. LND protobuf types never leave this package.
  - `postgres` — `NewPostgresDB` + user repository. `filesystem` — node repository (lists node dirs under `NodeStorage`).
  - `sse` — `Hub` (SSE clients keyed by `(sid, tab)`, `Deliver` of a `Notification` to its `Audience`: `all`/`session`/`tab`), the `Bus` interface with `LocalBus` (in-process), `PaymentNotifier`. `Notification.Data` is plain text; `Notification.Level` is `sse.Level` (`LevelInfo`/`LevelSuccess`/`LevelError`, empty = info), set by the payment status (`SUCCEEDED` success, `FAILED` and stream errors error). `Notification.Code` (`sse.Code`, optional: `payment-succeeded`/`payment-failed`) is the machine-readable outcome a client can react to. The HTML is made in `http/common` (`RenderNotification`), not here.
  - `nats` — `Bus` over core NATS (`Connect(url, hub)`: subscribes `lp.notify.>`, publishes `lp.notify.{all|session.<sid>|tab.<sid>.<tab>}` as JSON, `Ready` for `/ready`). Used when `NATS_URL` is set (`Config.NATSURL`, default empty = `LocalBus`); the api fails to start if NATS is unreachable. k8s and compose set it; the api runs 2 replicas on k8s, so the bus must be shared. Manifests in `kubernetes/manifests/nats/`.
  - Session and tab: `http/common/audience.go` (`WithSession` on the app router sets the `lp_sid` cookie; `TabID(r)` reads `X-Tab-ID`); `web.RenderPage` gives a new tab id on full renders, and the layout sends it in `sse-connect` and `hx-headers`. The payment handler builds a `domain.Recipient`; the notifier targets the tab, or the session without a tab id. Details in `docs-schema/API_ARCHITECTURE.md`.
  - `http/{common,lightning,user,web}` — handlers, DTOs (`dto.go`, own the json tags) and HTMX templates. Each package embeds its own `templates/*.gohtml` with `go:embed` and parses them once; `common` holds the shared helpers (`Fail`, `HTMXResponse`, `JSONResponse`), probe/version/stream handlers, and the notification component: `RenderNotification(level, code, message)` renders `templates/notification.gohtml` (escaped, with `data-code` when the code is set). The success/error toasts (`HTMXMessageOk`, `HtmxMessageKo`) and the SSE stream handler both use it, so every notification goes to `#notifications` in the layout. Same handlers serve HTML when `HX-Request` is set and JSON otherwise (`Vary: HX-Request`). `web` owns every navigable page: `/`, `/hello`, `/person`, `/node`, `/node/panel` (`pages.go`, no service call), `render.go` (`Page`, typed `ActivePage` constants, `RenderPage`; the menu is sent out-of-band on fragment responses), `static.go` (`StaticHandler`, assets under `/asset/`) and the templates `layout`, `menu`, `hello`, `nodePage`, `nodePanel`, `personPage`. `lightning` and `user` are resources only (fragments/JSON, DTOs) and must not import `web`.
- Route prefix rule: a route is "API" if it exposes data or an action, whatever it returns (JSON or HTMX fragment). API routes are registered with `router.addAPI` (`bootstrap/router.go`, `apiPrefix = "/api/v1"`), so their path and metrics label carry `/api/v1`. Pages (`/`, `/hello`, `/person`, `/node`), `/node/panel`, `/asset/` and the ops routes keep their paths.
- `bootstrap/` — manual composition root (`InitApp`: DB → repos → factories → services → handlers → router). Takes repos/factories as inputs so tests inject mocks.
- `shared/exception` — app error types. `api/gRPC/` — vendored LND `.proto` + generated stubs (regenerate with `protoc --go_out=. --go-grpc_out=.`; don't hand-edit `.pb.go`).
- `testsupport/` + `integration/` — `NewTestHarness` assembles the real router and services with mock repos and a mock gRPC factory.

Errors: `exception.NewError(msg, cause)` returns an `*AppError` carrying file:line and the cause chain (works with `errors.Is/As`; `common.LogException` prints the chain). Business validation errors are plain sentinels in `domain` (`errors.Is`).

Testing: unit tests per layer (domain, application with mocked ports, `infra/grpc/lnd` with `testsupport.GrpcClientFactoryMock`) plus `integration/` tests through the real router (`NewTestHarness` exposes `MockUserRepo`, `MockNodeRepo`, `GrpcFactory.Lightning/Router` testify mocks of the LND clients, and `Bus`, a `LocalBus`). Prefer integration tests that cross the most layers (rules in `## Testing policy` below). `infra/nats` is tested against an embedded `nats-server`.

## Testing policy

- Test behaviour at the highest layer that can observe it: integration through `NewTestHarness` (real router, mock repos and mock gRPC factory) by default. Unit tests only for domain rules, application branching (mocked ports), adapter mapping and error mapping, pure helpers with edge cases, and behaviour the router cannot reach (e.g. template error -> 500).
- One behaviour, one test, one level. Do not re-assert an integration case in a unit test.
- JSON contracts: assert status, content type, JSON fields, and `Vary: HX-Request`.
- HTML contract: assert links resolve (link crawl), ids used by `hx-target`/`hx-include`/OOB/JS exist, SSE event names match the listened ones, rendered data values, state markers (selected, aria-current), and RGAA associations where a feature requires them.
- Accessibility: RGAA associations (labels, `scope`, headers) are tested when a feature states them; check the attribute on the element, not its position.
- Do not assert: attribute order, CSS classes other than state markers, wrapper/layout markup, exact copy (assert the ✅/❌ marker), element counts (unless the count is the behaviour), CDN versions, constants, config defaults, generated code.
- No absence checks for removed code or old URLs once the migration that removed them is done.
- JS/CSS/static: test serving only (content type, 404, no directory listing, path traversal). Keep JS minimal instead of testing its content.
- Security: always test security-relevant behaviour (secrets never echoed, id and amount validation on each route).
- Tests assert behaviour, not implementation. A test that forces a production choice for its own convenience is a test bug.
- A test that violates this policy is changed or deleted only when the design or the human names it; the tester reports each one in its handoff.
- The hexagonal archtest stays: `business` never imports `infra`, `bootstrap`, `testsupport`, the LND protobuf package or root config.

## Database (PostgreSQL)

Only the `users` table exists (demo data): `migrations/0001_create_user_table.{up,down}.sql` (pgcrypto, `id UUID` default `gen_random_uuid()`, `nom`, `prenom`, `age`, `email`, 3 seed rows). Migrations use golang-migrate and run **at api startup** (`api/cmd/migration.go`, source `file://migrations`, so the working dir must contain `migrations/`; the api Dockerfile copies it). Connection string: `POSTGRES_DSN` (default `postgres://user:password@localhost:5432/mydb?sslmode=disable`; `.env` points to the in-cluster Bitnami service `postgres-postgresql.lightning-playground.svc.cluster.local`, db `appdb`, user `appuser`). Postgres is deployed only on Kubernetes via `make deploy-postgres` (Helm); `docker-compose.yml` has its own `postgres` service (image `POSTGRES_TAG` from `.env`, same `appuser`/`apppassword`/`appdb` credentials, `POSTGRES_DSN` overridden on the api service).

## Docs

`docs-schema/` holds the human-written architecture docs: `API_ARCHITECTURE.md` (API hexagonal layout, routes, flows; up to date, keep it in sync with the code), ARCHITECTURE.md and DETAILED_FLOWS.md (system overview; api parts updated), KUBERNETES_ARCHITECTURE.md (not reviewed against the manifests), plus Mermaid sources. `HowTo.md` has misc setup notes (gRPC client generation, btcd image, lncli).

Other infra: `docker-compose.yml`, `docker-bake.hcl`, `kubernetes/` (manifests + Helm monitoring chart, Prometheus/Grafana). `docker/` is gitignored (ELT work lives on `feature/elt-pipeline`). Version is single-sourced in `version.txt`.
