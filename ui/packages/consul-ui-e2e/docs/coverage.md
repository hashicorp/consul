# E2E coverage

Which Consul UI routes and flows have end-to-end coverage, in this package and
in the legacy suite at `ui/packages/consul-ui/e2e-tests/`, plus what has to be
ported before the legacy suite is removed.

Keep this file current: update it in the same change that adds, removes or
changes a spec or scenario.

Last full review: 2026-11-30.

## Inputs

- **This package**: 41 spec files, 219 tests (170 run on CE, 218 on Enterprise), 18 scenarios. Every scenario has specs.
- **Legacy `e2e-tests/`**: 18 spec files, 81 declared tests. 5 are TODO stubs
  with no body, 2 are skipped, and 3 files (ACL policies, roles, auth methods)
  are empty. It runs against the HashiCups environment from the private
  `hashicorp/consul-ui-testing` repo (two peered clusters, HashiCups services
  with sidecars, intentions, resolvers). That repo is a manual-testing
  environment, not a test suite; its CI jobs are disabled.
- **HDS migration**: every route below was changed by the Helios migration,
  either in its route template or in a component it renders, as was the app
  shell (AppFrame, side nav, selectors, tooltips, badges, tabs). Main PRs:
  #23911 and its regression fix #23924, with earlier component swaps in
  #22513, #22687, #23289, #23364, #23441, #23450 and #23461, and the tab panel
  change in #24013. So no route is exempt from re-coverage.

## Matrix

Legend: ✅ covered, ◐ partly covered (see notes), — not covered. Counts are
tests. Routes are relative to `/ui/:dc`.

### Overview

| Route | This package | Legacy | Edition | Notes |
|---|---|---|---|---|
| `/overview/server-status` | ✅ 4 | ✅ 5 | both | `overview` scenario (3 servers): nav, server list, fault tolerance, click through to nodes and back. Optimistic tolerance is Enterprise-only. |
| `/overview/catalog-health` | — | — | both | Not reachable: the tab is hard-disabled in `dc/show.hbs` and the route has no template. |
| `/overview/license` | ✅ 1 | ◐ 2 | ENT | Ember mode needs the `CONSUL_NSPACES_ENABLE` cookie to show Enterprise UI; agent mode with an Enterprise binary doesn't. |

### Services

| Route | This package | Legacy | Edition | Notes |
|---|---|---|---|---|
| `/services` | ✅ 7 | ◐ 1 | both | `services` scenario: listing without sidecars, health, instance counts, mesh marker, tags, search, health filter. Legacy asserts HashiCups service names only. |
| `/services/:name/instances` | ✅ 2 | ✅ | both | Instances with address and node, and opening one. |
| `/services/:name/intentions` (list, create, edit) | ✅ 5 | — | both | Lists intentions the service is part of, Deny filter, create and edit from the tab. |
| `/services/:name/topology` | ✅ 6 | ✅ | both | Upstream and downstream cards, allow/deny per card, health, default-allow notice. Proxies are registered explicitly, so no Envoy is needed. |
| `/services/:name/services` (linked services) | ✅ 7 | — | both | Tab visibility, 25 rows, health, instance counts, external-source badges, tags, search. |
| `/services/:name/upstreams` (ingress) | ✅ 5 | — | both | |
| `/services/:name/routing` | ✅ 3 | — | both | Router, splitter and resolver of the `api` chain. The panel has no test hooks, so these assert on text. |
| `/services/:name/tags` | ✅ 1 | — | both | Union of the instances' tags. |
| `/routing-config/:name` | ✅ 1 | — | both | Same chain as the Routing tab. |
| Instance `/health-checks` | ✅ 2 | ◐ | both | Service, proxy and node checks with status; a critical check. |
| Instance `/upstreams` | ✅ 3 | ◐ | both | Includes socket-path and cross-DC upstreams. |
| Instance `/exposed-paths` | ✅ 1 | — | both | |
| Instance `/addresses` | ✅ 2 | — | both | "(default)" marker test is `fixme`: the UI never renders it. |
| Instance `/metadata` | ✅ 2 | — | both | Tags and Meta key and values for two instances. |
| Proxy tab visibility, transparent proxy | ✅ 3 | — | both | |

### Nodes

| Route | This package | Legacy | Edition | Notes |
|---|---|---|---|---|
| `/nodes` | ✅ 4 | ◐ | both | |
| `/nodes/:name/health-checks` | ✅ 3 | ✅ | both | Default tab, tab set, check status, critical serf notice. |
| `/nodes/:name/service-instances` | ✅ 2 | ✅ | both | |
| `/nodes/:name/round-trip-time` | ✅ 1 | — | both | `overview` scenario: real coordinates, so only the tab and its statistics are checked. |
| `/nodes/:name/metadata` | ✅ 1 | ✅ | both | Includes the empty state. |
| `/nodes/:name/lock-sessions` | ✅ 3 | ◐ | both | |

### Peers

| Route | This package | Legacy | Edition | Notes |
|---|---|---|---|---|
| `/peers` | ✅ 4 | ✅ 3 | both | This package: Active and Pending badges, service counts. |
| Add peer connection (generate and establish token) | ✅ 5 | ◐ 3 | both | Modal tabs and fields, generate a token, establish a peering with the second cluster, and delete one from the list (the legacy version is skipped). The modal is HDS tabs now, so the legacy tab locators are stale. |
| `/peers/:name/imported-services` | ✅ | ✅ | both | |
| `/peers/:name/exported-services` | ✅ | ✅ | both | |
| `/peers/:name/addresses` | ✅ | — | both | |

### Intentions

| Route | This package | Legacy | Edition | Notes |
|---|---|---|---|---|
| `/intentions` | ✅ 5 | ✅ 2 | both | This package: action badges, wildcard source, permissions count, search. |
| `/intentions/create` | ✅ 7 | ✅ 7 | both | Defaults, Deny with a description, wildcard source and destination, cancel. A new intention defaults both sides to All Services, so there is no required-field error. |
| `/intentions/:id` (edit) | ✅ 4 | ✅ 4 | both | Disabled pickers, Allow → Deny, Deny → Allow, cancel. |
| Delete | ✅ 1 | ✅ 1 | both | |
| Layer 7 permissions | ✅ 3 | — | both | |
| Cross-namespace and cross-partition | ✅ 6 | — | ENT | `intentions-enterprise` scenario: namespace and partition pickers on both sides, create across a namespace and across a partition, and the list shows both. |

### Key/Value

| Route | This package | Legacy | Edition | Notes |
|---|---|---|---|---|
| `/kv`, folders, create, edit, delete | ✅ 16 | ✅ 16 | both | Browser (6): root listing, inline expand/collapse, 4- and 15-level nesting, empty folder, read a value. CRUD (10): validation, create key/empty/JSON/folder/nested, create in folder, edit, delete key and folder, cancel. |

### Access controls

| Route | This package | Legacy | Edition | Notes |
|---|---|---|---|---|
| `/acls/policies` (list, create, edit, delete) | ✅ 7 | ◐ 1 | both | `acl` scenario. Create with rules, validation, edit, delete, in-use warning, cancel. |
| `/acls/roles` (list, create, edit, delete) | ✅ 7 (1 `fixme`) | ◐ 1 | both | Create with an applied policy. The "Role in Use" delete warning is `fixme`: the role form lost its `@onItemsChange` wiring in #23928. |
| `/acls/tokens` (list, create, edit, delete) | ✅ 8 | ✅ 5 | both | Includes a token with an applied role. |
| Restricted token hides actions | ✅ 6 | ✅ 1 | both | Read-only token: no Create, View instead of Edit, no Save or Delete. Also using a token from the list, logging out and back in. |
| `/acls/auth-methods` | ✅ 3 | — | ENT | Sort and search. |
| `/acls/auth-methods/:id` (method, binding rules) | ✅ 3 | — | ENT | |
| `/acls/auth-methods/:id/nspace-rules` | ✅ 6 | — | ENT | `auth-methods-enterprise` scenario (JWT methods, no identity provider): rules in order, empty state, a namespace-scoped method, tab switching. |
| OIDC login (SSO) | ✅ 1 | — | ENT | Real Dex round trip. |

### Admin partitions and namespaces (Enterprise)

| Route | This package | Legacy | Edition | Notes |
|---|---|---|---|---|
| `/partitions` (list, create, edit, delete, search) | ✅ 14 | ✅ 10 | ENT | 54 seeded partitions, paged at 10. Search matches descriptions too. Deleting is asynchronous, so the delete test checks the API. |
| `/namespaces` (list, create, edit, delete) | ✅ 14 (1 `fixme`) | ✅ 12 | ENT | Includes create with a role and a policy. Saving a namespace that lacks a policy or a role default (`default`, `security`) fails with a `map` error in the adapter; that spec is `fixme`. |

### App-wide flows

| Flow | This package | Legacy | Edition | Notes |
|---|---|---|---|---|
| Token login and logout | ✅ 4 | ◐ | both | `acl` scenario: login prompt on ACL pages, log in, token shown in Settings, log out, invalid token. |
| Datacenter switcher | ✅ 4 | — | both | `federation` scenario (two WAN-joined datacenters): both listed, Primary and Local badges, each shows its own services, switching keeps the page. |
| Partition and namespace selectors | ✅ 2 | ✅ 2 | ENT | Each selector's footer link leads to its list. |
| `/settings` | ✅ 3 | — | both | Reached from the auth menu; Blocking Queries on by default. Turning it off and reloading is CE only: on the Enterprise binary the toggle throws a rendering error and isn't saved. |
| Not found and error pages | ✅ 5 | — | both | Unknown page, node, service and datacenter; the logo leads back. |
| Live updates (blocking queries) | ✅ 4 | — | both | `nodes` scenario: a node appearing, disappearing, changing health and gaining a service, without a reload. |
| Cross-datacenter views | ◐ | — | both | Cross-DC upstream only. Legacy tests are stubs. |

## Port before removing the legacy suite

Everything in the legacy suite that isn't a stub is ported, including the 12 namespace and 10 admin partition tests.

Don't port the 5 TODO stubs or the 3 empty files. ACL tokens, policies and roles, KV, node detail tabs,
Overview server status and license, the services pages, intention form cases and the add-peer modal are ported. Both skipped legacy
tests are covered now (server fault tolerance; establishing and deleting a peer through the UI).

## Gaps in both suites

- Overview: catalog health (hidden in the UI, see the matrix).
- Enterprise: the Settings Blocking Queries toggle throws `VM BUG: Target must be set
  before attempting to jump` and isn't saved (the persistence test is tagged `@ce`).
- Enterprise: editing a namespace without a policy and a role default (UI bug, `fixme`).
- App-wide: the unreachable-agent page, and live updates for pages other than
  the nodes list.

## Selectors

What the legacy suite shows, and what to use instead:

- Legacy specs lean on component CSS (`.consul-token-list__name a`,
  `.consul-intention-action-badge`, `.peerings-badge__text`,
  `.consul-node-table tbody tr`), element ids (`#confirm-modal`) and bare tags
  (`tr`, `dt`). The HDS migration renamed or removed most of these, and they
  break again on the next restyle.
- Use `data-test-*` attributes first. Tabs carry
  `data-test-tab="tab_<slug>"`. Production builds strip them, so CI builds the
  UI with `KEEP_TEST_SELECTORS=1`.
- When an element has no hook, use role and accessible name
  (`getByRole('button', { name: 'Save' })`). If neither is stable, add a
  `data-test-*` attribute in consul-ui in the same PR.
- Match text only for seeded values. Avoid `nth()` and `first()` unless the
  order is seeded, and avoid `networkidle` waits; wait for an element instead.

[adding-a-test.md](adding-a-test.md) has the full selector rules.
