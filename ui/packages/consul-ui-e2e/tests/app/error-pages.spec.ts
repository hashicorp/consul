/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import { test, expect } from '../../fixtures/consul-scenario.ts';

test.use({ scenario: 'nodes' });

/**
 * Scenario: nodes
 * Routes: any that doesn't exist
 *
 * Not-found and error pages (`AppError`): an `<h1>` reading "Error <status>" and
 * a message. The nodes scenario provides a datacenter with known nodes, so a
 * missing node and a missing datacenter are distinct from a missing page.
 */
test.describe('Not-found and error pages', () => {
  test('an unknown page shows Error 404 and says so', async ({ page }) => {
    await page.goto('/ui/dc1/this-page-does-not-exist');

    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Error 404');
    await expect(page.getByText('Unable to find that page')).toBeVisible();
  });

  test('an unknown node shows Error 404', async ({ page }) => {
    await page.goto('/ui/dc1/nodes/no-such-node/health-checks');

    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Error 404');
  });

  test('an unknown service shows Error 404', async ({ page }) => {
    await page.goto('/ui/dc1/services/no-such-service');

    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Error 404');
  });

  test('an unknown datacenter shows an error rather than an empty page', async ({ page }) => {
    await page.goto('/ui/dc9/nodes');

    await expect(page.getByRole('heading', { level: 1 })).toContainText('Error');
  });

  test('the Consul logo leads back into the app from an error page', async ({ page }) => {
    await page.goto('/ui/dc1/this-page-does-not-exist');

    await page.getByRole('link', { name: 'Consul', exact: true }).click();

    await expect(page.getByRole('heading', { level: 1 })).not.toHaveText('Error 404');
  });
});
