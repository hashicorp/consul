# Scenario: auth-methods-enterprise

Enterprise-only: auth methods and their **Namespace rules** tab
(`/ui/dc1/acls/auth-methods/:name/nspace-rules`, gated by `can 'use nspaces'`).
Unlike [`auth-methods`](../auth-methods/README.md) it needs no identity
provider and no Docker sidecar: the methods are `jwt` type and validate
against a static public key that `seed.ts` generates on each run.

| Auth method | Namespace | Namespace rules | Covers |
|---|---|---|---|
| `ns-rules-jwt` | `default` | `value.team == "billing"` → `billing`, then a catch-all → `engineering` | The rules table, in order (the first match wins). |
| `no-rules-jwt` | `default` | *(none)* | The empty state with its documentation link. |
| `eng-jwt` | `engineering` | *(not allowed)* | A namespace-scoped method: Consul only accepts namespace rules on methods in the default namespace. It shows up only once `engineering` is selected. |

Also seeds the `billing` and `engineering` namespaces.

## ACLs

`/ui/dc1/acls/*` is ACL-gated, so the agent starts with a fixed management
token, `1234` (`MANAGEMENT_TOKEN` in `seed.ts`, `local.sh` and
`docker-compose.yml`). Specs sign in with `loginAs(page, consul, '1234')`. It
is a dev fixture on an in-memory agent, not a secret.

## Requires a licensed Enterprise agent

Set `CONSUL_BIN` (an absolute path to an Enterprise binary) and
`CONSUL_LICENSE_PATH`, then:

```bash
EDITION=ent RUNTIME=local pnpm sc up auth-methods-enterprise
```

The specs are in [`tests/auth-methods-enterprise/`](../../tests/auth-methods-enterprise).
