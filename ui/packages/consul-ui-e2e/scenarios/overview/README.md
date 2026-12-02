# Scenario: overview

A **three-server cluster**: `node-primary` (HTTP on the fixed `:8500`),
`server-2` and `server-3`. There's no catalog data to seed; the scenario is
the cluster itself.

- **Overview > Server status** (`app/templates/dc/show/serverstatus.hbs`)
  lists all three servers as healthy active voters, and autopilot reports an
  Immediate fault tolerance of 1. The Optimistic card and the **License** tab
  only render on Enterprise.
- **Node > Round trip time** (`app/templates/dc/nodes/show/rtt.hbs`) needs a
  node with network coordinates and another node to measure against. Three
  real servers gossip with each other, so each has coordinates. The values
  aren't deterministic, so tests check the tab and its statistics, not numbers.

`-dev` is always a single server, so these are real servers with their own
data directories and the UI turned on (`-ui`). A 1s autopilot
`server_stabilization_time` promotes new servers to voters quickly. Which
server wins the leader election isn't fixed.

`seed.ts` registers nothing; it waits until autopilot reports 3 healthy voters
with a fault tolerance of 1 and all 3 servers have coordinates, so a cluster
that never settles fails before Playwright starts.

Runtimes:

- `docker-compose.yml`: three containers on the compose network; only
  `node-primary` publishes `:8500`.
- `local.sh`: three agents on loopback. `server-2` and `server-3` use HTTP
  ports `:8510` and `:8520`, with server and serf ports offset by 10 and 20.

- UI: `http://localhost:4200/ui/dc1/overview/server-status`
- Tests: [`tests/overview/`](../../tests/overview/) and
  [`tests/nodes/round-trip-time.spec.ts`](../../tests/nodes/round-trip-time.spec.ts).
