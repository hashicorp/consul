# Scenario: services

A small Connect graph for the services pages, topology, routing and instance tabs:

```
frontend ──> api   (2 instances: api-1 v1, api-2 v2) ──> db
   ├───────> cache (critical)
   └───────> db    (denied by an intention)
```

| Service | Tags | Meta | Health |
|---|---|---|---|
| `frontend` | `public`, `web` | `owner=web-team`, `env=prod` | passing |
| `api-1` | `v1`, `internal` | `owner=api-team`, `version=v1` | passing |
| `api-2` | `v2`, `canary`, `internal` | `owner=api-team`, `version=v2` | passing |
| `db` | `postgres` | `owner=data-team` | passing |
| `cache` | `redis` | `owner=data-team` | **critical** |

Each service has an explicit `connect-proxy` registration (`<id>-sidecar-proxy`)
with a TTL check we set. The auto-created sidecar (`Connect.SidecarService`)
carries a TCP check on a port nothing listens on, since there's no Envoy, which
would make every service Critical.

**Routing** (`api`): service-defaults `http` for `frontend` and `api`; a
service-resolver with subsets `v1` and `v2` (filtered on `Meta.version`) and
default subset `v1`; a 90/10 service-splitter over those subsets; and a
service-router sending the `/v2` prefix to subset `v2`.

**Intentions**: `frontend` → `api` allow, `api` → `db` allow, `frontend` → `db`
deny. ACLs are off, so everything else is allowed by default (the Topology tab
says so).

The constants specs share (`API_INSTANCES`) are exported from [`seed.ts`](seed.ts).
`seed.ts` ends by checking that every proxy is a `connect-proxy` and that the
`api` discovery chain has a router, splitter and resolver.

Plus Consul's own `consul` service, which the list shows.

- UI: `http://localhost:4200/ui/dc1/services`
- Tests: [`tests/services/`](../../tests/services/).
