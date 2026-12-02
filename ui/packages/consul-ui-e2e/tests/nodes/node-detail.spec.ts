/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import { test, expect } from '../../fixtures/consul-scenario.ts';

test.use({ scenario: 'nodes' });

/**
 * Scenario: nodes
 * Routes: /ui/dc1/nodes/:name/{health-checks,service-instances,metadata}
 *
 * Uses the seeded catalog nodes (see `scenarios/nodes/README.md`):
 * - app-01: passing serf check, services web/api/redis, metadata env/rack
 * - db-01: critical serf check
 * - edge-01: no services, no metadata
 *
 * Catalog-only nodes have no network coordinates, so the Round trip time tab
 * is hidden here; it's covered against real servers in `round-trip-time.spec.ts`.
 */
test.describe('Node detail tabs', () => {
  test('a node opens on Health checks and shows its tabs', async ({ page }) => {
    await page.goto('/ui/dc1/nodes');
    await page.locator('[data-test-node]', { hasText: 'app-01' }).click();

    await expect(page).toHaveURL(/\/ui\/dc1\/nodes\/app-01\/health-checks$/);
    for (const tab of ['health-checks', 'service-instances', 'lock-sessions', 'metadata']) {
      await expect(page.locator(`[data-test-tab="tab_${tab}"]`)).toBeVisible();
    }
    await expect(page.locator('[data-test-tab="tab_round-trip-time"]')).toHaveCount(0);
  });

  test('Health checks lists the node check with its status', async ({ page }) => {
    await page.goto('/ui/dc1/nodes/app-01/health-checks');

    const check = page.getByRole('listitem').filter({ hasText: 'Serf Health Status' });
    await expect(check.locator('[data-test-health-check-status]')).toHaveAttribute('data-test-health-check-status', 'passing');
    await expect(page.locator('[data-test-critical-serf-notice]')).toHaveCount(0);
  });

  test('a critical serf check shows the critical-node notice', async ({ page }) => {
    await page.goto('/ui/dc1/nodes/db-01/health-checks');

    await expect(page.locator('[data-test-critical-serf-notice]')).toBeVisible();
    await expect(page.locator('[data-test-health-check-status="critical"]')).toBeVisible();
  });

  test('Service instances lists the services registered on the node', async ({ page }) => {
    await page.goto('/ui/dc1/nodes/app-01/service-instances');

    const names = page.locator('[data-test-service-name]');
    await expect(names).toHaveCount(3);
    for (const id of ['web-app-01', 'api-app-01', 'redis-app-01']) {
      await expect(names.filter({ hasText: id })).toHaveCount(1);
    }
  });

  test('Service instances is empty for a node with no services', async ({ page }) => {
    await page.goto('/ui/dc1/nodes/edge-01/service-instances');

    await expect(page.locator('[data-test-service-name]')).toHaveCount(0);
  });

  test('Metadata lists the node metadata, or says there is none', async ({ page }) => {
    await page.goto('/ui/dc1/nodes/app-01/metadata');
    await expect(page.locator('[data-test-metadata-key]')).toHaveText(['env', 'rack']);
    await expect(page.locator('[data-test-metadata-value]')).toHaveText(['production', 'r1-a']);

    await page.goto('/ui/dc1/nodes/edge-01/metadata');
    await expect(page.getByText('This node has no metadata.')).toBeVisible();
  });
});
