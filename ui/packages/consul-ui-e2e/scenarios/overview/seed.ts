/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import type { ConsulClient } from '../../lib/consul-client.ts';

/**
 * Nothing to register: the data is the cluster itself. The seeder waits until
 * it has settled, so specs can assert exact values:
 *
 * - autopilot reports all 3 servers as healthy voters, giving a fault
 *   tolerance of 1 (Overview > Server status);
 * - all 3 servers have network coordinates, so each server's node page shows
 *   the Round trip time tab.
 */
const SERVERS = ['node-primary', 'server-2', 'server-3'];
const TIMEOUT_MS = 60_000;

async function waitFor(what: string, check: () => Promise<string | true>): Promise<void> {
  const deadline = Date.now() + TIMEOUT_MS;
  let last = '';
  while (Date.now() < deadline) {
    const result = await check().catch((err: Error) => err.message);
    if (result === true) return;
    last = result;
    await new Promise((resolve) => setTimeout(resolve, 1000));
  }
  throw new Error(`timed out waiting for ${what}: ${last}`);
}

export async function seed(consul: ConsulClient): Promise<void> {
  await waitFor('3 healthy voters with a fault tolerance of 1', async () => {
    const state = await consul.autopilotState();
    const names = Object.values(state.Servers).map((s) => s.Name).sort();
    if (
      state.Healthy &&
      state.Voters.length === 3 &&
      state.FailureTolerance === 1 &&
      JSON.stringify(names) === JSON.stringify([...SERVERS].sort())
    ) {
      return true;
    }
    return `servers=${names.join(',')} voters=${state.Voters.length} healthy=${state.Healthy} tolerance=${state.FailureTolerance}`;
  });

  await waitFor('network coordinates for all 3 servers', async () => {
    const nodes = (await consul.coordinateNodes()).map((c) => c.Node);
    return SERVERS.every((s) => nodes.includes(s)) || `coordinates for ${nodes.join(',') || 'none'}`;
  });
}
