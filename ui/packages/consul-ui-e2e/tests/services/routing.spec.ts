/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import { test, expect } from '../../fixtures/consul-scenario.ts';

test.use({ scenario: 'services' });

/**
 * Scenario: services
 * Routes: /ui/dc1/services/:name/routing, /ui/dc1/routing-config/:name
 *
 * The Routing tab and `/routing-config/:name` render the same discovery chain
 * (`Consul::DiscoveryChain`; its section titles are upper-cased by CSS, so these
 * match case-insensitively): `api` has a service-router (a `/v2` prefix route to
 * subset v2, everything else to the default), a service-splitter and a
 * service-resolver with subsets v1 and v2. The panel has no test hooks, so these
 * assert on the text it renders.
 */
test.describe('Routing tab', () => {
  test('shows the router, splitter and resolver of the api chain', async ({ page }) => {
    await page.goto('/ui/dc1/services/api/routing');

    const panel = page.locator('[data-test-tab-panel="tab_routing"]');
    await expect(panel).toContainText(/router/i);
    await expect(panel).toContainText('/v2');
    await expect(panel).toContainText(/splitters/i);
    await expect(panel).toContainText(/resolvers/i);
    await expect(panel).toContainText('v1');
    await expect(panel).toContainText('v2');
  });

  test('a service with no routing config has no custom routes', async ({ page }) => {
    await page.goto('/ui/dc1/services/db/routing');

    const panel = page.locator('[data-test-tab-panel="tab_routing"]');
    await expect(panel).toContainText(/resolvers/i);
    await expect(panel).not.toContainText('/v2');
  });

  test('is reachable from the service page', async ({ page }) => {
    await page.goto('/ui/dc1/services/api/instances');
    await page.locator('[data-test-tab="tab_routing"]').click();

    await expect(page).toHaveURL(/\/services\/api\/routing$/);
  });
});

test.describe('Routing configuration page', () => {
  test('shows the same chain for api', async ({ page }) => {
    await page.goto('/ui/dc1/routing-config/api');

    await expect(page.getByRole('heading', { level: 1 })).toHaveText('api');
    const main = page.locator('main');
    await expect(main).toContainText(/router/i);
    await expect(main).toContainText('/v2');
    await expect(main).toContainText(/splitters/i);
    await expect(main).toContainText(/resolvers/i);
  });
});
