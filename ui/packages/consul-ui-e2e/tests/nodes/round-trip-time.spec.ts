/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import { test, expect } from '../../fixtures/consul-scenario.ts';

test.use({ scenario: 'overview' });

/**
 * Scenario: overview
 * Route: /ui/dc1/nodes/:name/round-trip-time (dc.nodes.show.rtt)
 *
 * The tab only shows for a node with network coordinates and at least one
 * other node to measure against. The overview scenario's three servers have
 * real coordinates (the seeder waits for them), so the values aren't fixed:
 * these tests check the tab and its three statistics, not the numbers.
 */
test.describe('Node — Round trip time tab', () => {
  test('a server with coordinates shows minimum, median and maximum times', async ({ page }) => {
    await page.goto('/ui/dc1/nodes/node-primary');
    await page.locator('[data-test-tab="tab_round-trip-time"]').click();

    await expect(page).toHaveURL(/\/nodes\/node-primary\/round-trip-time$/);
    for (const stat of ['Minimum time', 'Median time', 'Maximum time']) {
      const value = page.getByRole('term').filter({ hasText: stat }).locator('xpath=following-sibling::dd[1]');
      await expect(value).toHaveText(/^\d+(\.\d+)?ms$/);
    }
  });
});
