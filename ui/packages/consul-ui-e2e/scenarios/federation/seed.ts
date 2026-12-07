/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import { ConsulClient } from '../../lib/consul-client.ts';
import { waitFor } from '../../lib/wait.ts';

/**
 * Registers one service in each datacenter, then waits for the WAN join, so the
 * switcher has two datacenters and each one shows different data:
 *
 * - dc1 (the agent on :8500): `dc1-web`
 * - dc2 (the agent on :8510): `dc2-api`
 */
const DC2_ADDR = 'http://127.0.0.1:8510';

export async function seed(consul: ConsulClient): Promise<void> {
  const dc2 = new ConsulClient(DC2_ADDR);
  await dc2.waitReady();

  await consul.registerService({ Name: 'dc1-web', Port: 8080 });
  await dc2.registerService({ Name: 'dc2-api', Port: 8081 });

  // The WAN join is asynchronous: dc1 only lists dc2 once the pools have merged.
  await waitFor(async () => (await consul.datacenters()).includes('dc2'), {
    timeoutMs: 60_000,
    label: 'dc1 to list dc2 as a datacenter',
  });

  // Cross-DC reads are forwarded over the WAN; make sure that path works too.
  await waitFor(async () => Object.keys(await consul.services('dc2')).includes('dc2-api'), {
    timeoutMs: 30_000,
    label: 'dc2 services to be readable through dc1',
  });
}
