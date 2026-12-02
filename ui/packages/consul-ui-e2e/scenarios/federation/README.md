# Scenario: federation

Two single-server datacenters joined over the WAN:

| Datacenter | Node | HTTP | Registered service |
|---|---|---|---|
| `dc1` (primary, local) | `node-primary` | `:8500` | `dc1-web` |
| `dc2` | `node-dc2` | `:8510` | `dc2-api` |

With more than one datacenter the side navigation shows a datacenter menu
(`Consul::Datacenter::Selector`) instead of a fixed label, and each datacenter
serves its own catalog, so the service on screen shows which one the UI reads.
dc1 is the agent Playwright and the UI talk to; dc2 is reached through it over
the WAN, and directly on `:8510` only by `seed.ts`.

`seed.ts` registers the two services and waits until dc1 lists dc2 and can read
dc2's catalog, so a WAN join that never completes fails before Playwright starts.

Runtimes:

- `local.sh`: two dev agents on loopback; dc2 uses offset ports and
  `-retry-join-wan=127.0.0.1:8302`.
- `docker-compose.yml`: two containers on a static-subnet network, each pinned
  to an IP with `-bind 0.0.0.0 -advertise=<ip>`. `-dev` binds the cluster ports
  to loopback unless `-bind` is set, so without this the agents couldn't reach
  each other (the same setup as `scenarios/peering`).

- UI: `http://localhost:4200/ui/dc1/services` (switch to `dc2` from the menu)
- Tests: [`tests/app/datacenters.spec.ts`](../../tests/app/datacenters.spec.ts).
