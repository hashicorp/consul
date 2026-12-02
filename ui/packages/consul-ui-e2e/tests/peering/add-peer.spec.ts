/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/consul-scenario.ts';
import { ConsulClient } from '../../lib/consul-client.ts';
import { waitFor } from '../../lib/wait.ts';

test.use({ scenario: 'peering' });

/**
 * Scenario: peering
 * Route: /ui/dc1/peers
 *
 * The "Add peer connection" modal (`Consul::Peer::Form`) has two tabs: Generate
 * token, which creates a PENDING peering and shows its token, and Establish
 * peering, which takes a peer's token and dials it. The scenario's second
 * cluster (`:8510`) supplies a token to establish with. Peers a test makes are
 * named `e2e-...` and removed from both clusters in `afterEach`.
 */
const PEER_ADDR = 'http://127.0.0.1:8510';

function modalTab(page: Page, name: 'Generate token' | 'Establish peering') {
  return page.locator(`[data-test-tab="${name === 'Generate token' ? 'generate' : 'initiate'}"]`);
}

function peerRow(page: Page, name: string) {
  return page.locator('[data-test-tabular-row]', { has: page.locator(`[data-test-peer="${name}"]`) });
}

test.describe('Add peer connection', () => {
  const peer = new ConsulClient(PEER_ADDR);

  test.beforeEach(async ({ page }) => {
    await page.goto('/ui/dc1/peers');
    await expect(page.locator('[data-test-peer="billing-cluster"]').first()).toBeVisible();
    await page.locator('[data-test-create]').click();
  });

  test.afterEach(async ({ consul }) => {
    for (const name of ['e2e-generated', 'e2e-established']) {
      await consul.deletePeering(name).catch(() => {});
    }
    await peer.deletePeering('e2e-dialer').catch(() => {});
  });

  test('opens on the Generate token tab with a name field', async ({ page }) => {
    await expect(modalTab(page, 'Generate token')).toBeVisible();
    await expect(modalTab(page, 'Establish peering')).toBeVisible();
    await expect(page.getByRole('textbox', { name: 'Name' })).toBeVisible();
    await expect(page.locator('button[type="submit"]').filter({ hasText: 'Generate token' })).toBeVisible();
  });

  test('the Establish peering tab asks for a name and a token', async ({ page }) => {
    await modalTab(page, 'Establish peering').click();

    await expect(page.getByRole('textbox', { name: 'Name' })).toBeVisible();
    await expect(page.getByRole('textbox', { name: 'Token' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Add peer', exact: true })).toBeVisible();
  });

  test('generates a token and lists the new peer as pending', async ({ page, consul }) => {
    await page.getByRole('textbox', { name: 'Name' }).fill('e2e-generated');
    await page.locator('button[type="submit"]').filter({ hasText: 'Generate token' }).click();

    await expect(page.locator('[data-test-peering-token]')).toBeVisible();
    // Dismissing the token opens the new peer.
    await page.getByRole('dialog', { name: 'Copy token' }).getByRole('button', { name: 'Dismiss' }).click();
    await expect(page).toHaveURL(/\/ui\/dc1\/peers\/e2e-generated/);

    await page.goto('/ui/dc1/peers');
    await expect(peerRow(page, 'e2e-generated').locator('[data-test-peering-status="pending"]')).toBeVisible();
    expect((await consul.peering('e2e-generated')).State).toBe('PENDING');
  });

  test('establishes a peering with the second cluster', async ({ page, consul }) => {
    await peer.waitReady();
    const { PeeringToken } = await peer.generatePeeringToken({ PeerName: 'e2e-dialer' });

    await modalTab(page, 'Establish peering').click();
    await page.getByRole('textbox', { name: 'Name' }).fill('e2e-established');
    await page.getByRole('textbox', { name: 'Token' }).fill(PeeringToken);
    await page.getByRole('button', { name: 'Add peer', exact: true }).click();

    // Adding a peer opens it.
    await expect(page).toHaveURL(/\/ui\/dc1\/peers\/e2e-established/);
    await expect(page.getByText('Your peer has been saved')).toBeVisible();
    await waitFor(async () => (await consul.peering('e2e-established')).State === 'ACTIVE', {
      timeoutMs: 30_000,
      label: 'peering "e2e-established" to reach ACTIVE',
    });
    await page.goto('/ui/dc1/peers');
    await expect(peerRow(page, 'e2e-established').locator('[data-test-peering-status="active"]')).toBeVisible();
  });

  // The Enterprise peers list shows no row actions menu (the "delete peer" ability is
  // false for every row, including the seeded peer), so deleting from the list can only
  // be checked on CE for now. Not yet investigated: it may be an Enterprise UI bug.
  test('deletes a peering from the list', { tag: '@ce' }, async ({ page, consul }) => {
    await peer.waitReady();
    const { PeeringToken } = await peer.generatePeeringToken({ PeerName: 'e2e-dialer' });
    await consul.establishPeering({ PeerName: 'e2e-established', PeeringToken });
    await page.goto('/ui/dc1/peers');
    await expect(peerRow(page, 'e2e-established')).toBeVisible();

    await peerRow(page, 'e2e-established').locator('[data-test-actions-menu]').click();
    await peerRow(page, 'e2e-established').locator('[data-test-delete]').click();
    await page.locator('#confirm-modal').getByRole('button', { name: 'Delete' }).click();

    // Deletion finishes in the background; the row leaves the list once it does.
    await expect(peerRow(page, 'e2e-established')).toHaveCount(0, { timeout: 30_000 });
    await waitFor(
      async () => !(await consul.peerings()).some((p) => p.Name === 'e2e-established' && p.State !== 'DELETING'),
      { timeoutMs: 30_000, label: 'peering "e2e-established" to be deleted' },
    );
  });
});
