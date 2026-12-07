/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import type { ConsulClient } from '../../lib/consul-client.ts';

/**
 * A small Connect graph. Each service gets an explicit `connect-proxy` registration
 * rather than `Connect.SidecarService`: the auto-created sidecar carries a TCP check
 * on a port nothing listens on (there is no Envoy), which would make every service
 * Critical. Here each proxy has a TTL check we set, so health is deterministic.
 *
 *   frontend --> api (2 instances: v1 and v2) --> db
 *   frontend --> cache
 *   frontend --> db   (denied by an intention)
 *
 * - Tags, instance `Meta` and a TTL health check per instance, with `cache`
 *   deliberately critical, for the list, Tags, Metadata and Health checks views.
 * - `api` has a service-router, service-splitter and service-resolver, so its
 *   Routing tab and `/routing-config/api` render a full discovery chain. Router
 *   and splitter need HTTP, hence the service-defaults.
 * - Intentions: frontend -> api and api -> db allowed, frontend -> db denied.
 *   (ACLs are off, so anything not listed is allowed by default.)
 *
 * Specs import the constants below so they never drift from what's seeded.
 */
export const API_INSTANCES = [
  { id: 'api-1', port: 8081, version: 'v1', tags: ['v1', 'internal'] },
  { id: 'api-2', port: 8082, version: 'v2', tags: ['v2', 'canary', 'internal'] },
];

interface ServiceSpec {
  name: string;
  id?: string;
  port: number;
  tags: string[];
  meta: Record<string, string>;
  status: 'passing' | 'critical';
  upstreams?: Array<{ DestinationName: string; LocalBindPort: number }>;
}

const SERVICES: ServiceSpec[] = [
  {
    name: 'frontend',
    port: 8080,
    tags: ['public', 'web'],
    meta: { owner: 'web-team', env: 'prod' },
    status: 'passing',
    upstreams: [
      { DestinationName: 'api', LocalBindPort: 9191 },
      { DestinationName: 'cache', LocalBindPort: 9192 },
      { DestinationName: 'db', LocalBindPort: 9194 },
    ],
  },
  ...API_INSTANCES.map(
    (i): ServiceSpec => ({
      name: 'api',
      id: i.id,
      port: i.port,
      tags: i.tags,
      meta: { version: i.version, owner: 'api-team' },
      status: 'passing',
      upstreams: [{ DestinationName: 'db', LocalBindPort: 9193 }],
    }),
  ),
  { name: 'db', port: 5432, tags: ['postgres'], meta: { owner: 'data-team' }, status: 'passing' },
  { name: 'cache', port: 6379, tags: ['redis'], meta: { owner: 'data-team' }, status: 'critical' },
];

export async function seed(consul: ConsulClient): Promise<void> {
  let proxyPort = 21000;
  for (const s of SERVICES) {
    const id = s.id ?? s.name;
    await consul.registerService({
      Name: s.name,
      ID: id,
      Port: s.port,
      Tags: s.tags,
      Meta: s.meta,
      Check: { CheckID: `${id}-ttl`, Name: `${s.name} health`, TTL: '1h', Status: s.status },
    });
    await consul.registerService({
      Kind: 'connect-proxy',
      Name: `${s.name}-sidecar-proxy`,
      ID: `${id}-sidecar-proxy`,
      Port: proxyPort++,
      Proxy: {
        DestinationServiceName: s.name,
        DestinationServiceID: id,
        LocalServiceAddress: '127.0.0.1',
        LocalServicePort: s.port,
        Upstreams: s.upstreams ?? [],
      },
      Check: { CheckID: `${id}-sidecar-ttl`, Name: `${s.name} proxy`, TTL: '1h', Status: 'passing' },
    });
  }

  for (const name of ['frontend', 'api']) {
    await consul.registerConfigEntry({ Kind: 'service-defaults', Name: name, Protocol: 'http' });
  }
  await consul.registerConfigEntry({
    Kind: 'service-resolver',
    Name: 'api',
    DefaultSubset: 'v1',
    Subsets: {
      v1: { Filter: 'Service.Meta.version == v1' },
      v2: { Filter: 'Service.Meta.version == v2' },
    },
  });
  await consul.registerConfigEntry({
    Kind: 'service-splitter',
    Name: 'api',
    Splits: [
      { Weight: 90, ServiceSubset: 'v1' },
      { Weight: 10, ServiceSubset: 'v2' },
    ],
  });
  await consul.registerConfigEntry({
    Kind: 'service-router',
    Name: 'api',
    Routes: [
      {
        Match: { HTTP: { PathPrefix: '/v2' } },
        Destination: { Service: 'api', ServiceSubset: 'v2' },
      },
    ],
  });

  await consul.registerIntention({ SourceName: 'frontend', DestinationName: 'api', Action: 'allow' });
  await consul.registerIntention({ SourceName: 'api', DestinationName: 'db', Action: 'allow' });
  await consul.registerIntention({ SourceName: 'frontend', DestinationName: 'db', Action: 'deny' });

  // Cheap assertions: every instance has a sidecar proxy (the Topology tab needs
  // one), and the api chain really has a router, splitter and resolvers.
  for (const s of SERVICES) {
    const sidecar = await consul.agentService(`${s.id ?? s.name}-sidecar-proxy`);
    if (sidecar.Kind !== 'connect-proxy') {
      throw new Error(`${s.id ?? s.name}-sidecar-proxy is not a connect-proxy: ${JSON.stringify(sidecar)}`);
    }
  }
  const chain = await consul.discoveryChain('api');
  const types = new Set(Object.values(chain.Chain.Nodes).map((n) => n.Type));
  for (const type of ['router', 'splitter', 'resolver']) {
    if (!types.has(type)) throw new Error(`api discovery chain has no ${type} node (has: ${[...types].join(', ')})`);
  }
}
