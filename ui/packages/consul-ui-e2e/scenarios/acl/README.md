# Scenario: acl

An agent with **ACLs enabled** (`default_policy = "allow"`, fixed
`initial_management` token `1234`) and a small set of ACL entries, for the
Access Controls pages and permission-driven UI.

`acl:read` and `acl:write` are never covered by `default_policy = "allow"`, so
every ACL page needs a token. Specs log in with the management token, or with
the read-only one below.

## Seeded entries

| Policy | Rules |
|---|---|
| `acl-reader` | `acl = "read"` |
| `kv-reader` | read on all keys |
| `service-writer` | write on all services |

| Role | Policies |
|---|---|
| `app-operators` | `service-writer`, `kv-reader` |
| `acl-auditors` | `acl-reader` |

| Token | Carries | Notes |
|---|---|---|
| Read-only ACL token | policy `acl-reader` | SecretID `5a1d0001-0000-4000-8000-000000000001`. Opens every ACL page; can't create, edit or delete. |
| Application operator token | role `app-operators` | Makes `app-operators` and its policies "in use". |

Plus what Consul creates itself: the built-in `global-management` policy, the
management token and the anonymous token. The constants specs use are exported
from [`seed.ts`](seed.ts) so they can't drift from the seed.

`seed.ts` ends by checking that everything landed and that the read-only token
really is denied a write.

## Notes

- Everything works on both editions. Enterprise lists use `ns=*`; CE rejects
  any `ns`, so the `ConsulClient` list helpers leave it out there.
- The Ember dev server starts with ACL features off, which hides every create,
  edit and delete control. The specs set the `CONSUL_ACLS_ENABLE` cookie
  (`tests/acls/helpers.ts`) so dev-server and built-binary runs see the same UI.

- UI: `http://localhost:4200/ui/dc1/acls/tokens` (log in with `1234`)
- Tests: [`tests/acls/`](../../tests/acls/).
