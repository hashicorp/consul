/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import type { Locator } from '@playwright/test';
import { test, expect } from '../../fixtures/consul-scenario.ts';

test.use({ scenario: 'nodes' });

/**
 * Scenario: nodes
 * Route: /ui/dc1/nodes
 *
 * Live updates: the UI keeps catalog data current with blocking queries, so a
 * change made through the API shows up on a page that's already open, with no
 * reload. Each test registers or changes a node (`live-*`) while the list is
 * open, and removes it afterwards so the seeded nodes other specs count stay exact.
 */
const NODE = 'live-node';
const TIMEOUT = 30_000;

function row(page: import('@playwright/test').Page, node: string): Locator {
  return page.getByRole('row').filter({ has: page.locator('[data-test-node]', { hasText: node }) });
}

test.describe('Live updates', () => {
  test.afterEach(async ({ consul }) => {
    await consul.deregisterCatalogNode(NODE);
  });

  test('a node registered while the list is open appears without a reload', async ({ page, consul }) => {
    await page.goto('/ui/dc1/nodes');
    await expect(row(page, 'app-01')).toBeVisible();
    await expect(row(page, NODE)).toHaveCount(0);

    await consul.registerCatalogNode({ Node: NODE, Address: '172.16.254.50' });

    await expect(row(page, NODE)).toBeVisible({ timeout: TIMEOUT });
  });

  test('a node deregistered while the list is open disappears', async ({ page, consul }) => {
    await consul.registerCatalogNode({ Node: NODE, Address: '172.16.254.50' });
    await page.goto('/ui/dc1/nodes');
    await expect(row(page, NODE)).toBeVisible();

    await consul.deregisterCatalogNode(NODE);

    await expect(row(page, NODE)).toHaveCount(0, { timeout: TIMEOUT });
  });

  test('a health check changing status updates the row', async ({ page, consul }) => {
    const check = (Status: 'passing' | 'critical') => ({
      Node: NODE,
      Address: '172.16.254.50',
      Check: { Node: NODE, CheckID: 'serfHealth', Name: 'Serf Health Status', Status },
    });
    await consul.registerCatalogNode(check('passing'));
    await page.goto('/ui/dc1/nodes');
    await expect(row(page, NODE).locator('[data-test-status="passing"]').first()).toBeVisible();

    await consul.registerCatalogNode(check('critical'));

    await expect(row(page, NODE).locator('[data-test-status="critical"]').first()).toBeVisible({ timeout: TIMEOUT });
    await expect(row(page, NODE).locator('[data-test-status="passing"]')).toHaveCount(0);
  });

  test('a service registered on a node updates its services count', async ({ page, consul }) => {
    await consul.registerCatalogNode({ Node: NODE, Address: '172.16.254.50' });
    await page.goto('/ui/dc1/nodes');
    await expect(row(page, NODE).locator('[data-test-node-services]')).toHaveText('0');

    await consul.registerCatalogNode({
      Node: NODE,
      Address: '172.16.254.50',
      Service: { Service: 'live-service', ID: 'live-service-1', Port: 9000 },
    });

    await expect(row(page, NODE).locator('[data-test-node-services]')).toHaveText('1', { timeout: TIMEOUT });
  });
});
