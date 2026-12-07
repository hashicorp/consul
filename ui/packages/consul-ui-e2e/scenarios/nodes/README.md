# Scenario: nodes

Registers several catalog nodes with deliberate variety across the columns the
Nodes-list HDS migration redesigns:

| Node | Health | Services | Metadata |
|---|---|---|---|
| app-01 | passing | 3 | `env=production`, `rack=r1-a` |
| app-02 | warning | 1 | — |
| db-01 | critical | 4 | — |
| edge-01 | passing | 0 | — |
| cache-01 | passing | 2 | — |

Plus the live agent node `node-primary` (agentful). Use it to eyeball / assert
the Health icon+text, Address copy button, and Services count badge. The node
detail tabs use app-01 (checks, services, metadata), db-01 (critical serf
notice) and edge-01 (empty services and metadata). These catalog-only nodes
have no network coordinates, so the Round trip time tab is covered by the
`overview` scenario instead.

- UI: `http://localhost:4200/ui/dc1/nodes`
- Related: `consul-ui/docs/nodes-hds-migration.md`.
- Tests: [`tests/nodes/`](../../tests/nodes/).
