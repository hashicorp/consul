/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import type { Page } from '@playwright/test';
import { test, expect, isEnterprise } from '../../fixtures/consul-scenario.ts';

test.use({ scenario: 'overview' });

/**
 * Scenario: overview
 * Route: /ui/dc1/overview/server-status (dc.show.serverstatus)
 *
 * The scenario is a settled three-server cluster: node-primary, server-2 and
 * server-3, all healthy voters, so autopilot reports a fault tolerance of 1.
 * Which server is leader isn't fixed, so nothing here depends on it.
 *
 * Each server renders a `Consul::Server::Card` whose link is
 * `[data-test-server-link]` (to the server's node page); the fault tolerance
 * cards are role="group" regions labelled "Immediate/Optimistic Fault Tolerance".
 */
const SERVERS = ['node-primary', 'server-2', 'server-3'];

function server(page: Page, name: string) {
  return page.locator('[data-test-server-link]').filter({ hasText: name });
}

test.describe('Overview — Server status', () => {
  test('the Overview nav item opens Server status', async ({ page }) => {
    await page.goto('/ui/dc1/services');
    await page.locator('[data-test-main-nav-overview]').click();

    await expect(page).toHaveURL(/\/ui\/dc1\/overview\/server-status$/);
    await expect(page.locator('[data-test-server-info]')).toBeVisible();
  });

  test('lists all 3 servers as healthy active voters', async ({ page }) => {
    await page.goto('/ui/dc1/overview/server-status');

    await expect(page.locator('[data-test-server-link]')).toHaveCount(3);
    for (const name of SERVERS) {
      await expect(server(page, name)).toContainText('Active Voter');
      await expect(server(page, name)).toContainText('Healthy');
    }
  });

  test('shows the fault tolerance autopilot reports', async ({ page, consul }) => {
    const state = await consul.autopilotState();
    await page.goto('/ui/dc1/overview/server-status');

    await expect(page.getByRole('group', { name: 'Immediate Fault Tolerance', exact: true })).toHaveText(/1\s*$/);
    // Optimistic tolerance counts backup voters from redundancy zones, an Enterprise feature.
    const optimistic = page.getByRole('group', { name: 'Optimistic Fault Tolerance', exact: true });
    if (isEnterprise()) {
      await expect(optimistic).toHaveText(new RegExp(`${state.OptimisticFailureTolerance}\\s*$`));
    } else {
      await expect(optimistic).toHaveCount(0);
    }
  });

  test('a server opens its node page, and Overview leads back', async ({ page }) => {
    await page.goto('/ui/dc1/overview/server-status');

    await server(page, 'server-2').click();
    await expect(page).toHaveURL(/\/ui\/dc1\/nodes\/server-2\//);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('server-2');

    await page.locator('[data-test-main-nav-overview]').click();
    await expect(page).toHaveURL(/\/ui\/dc1\/overview\/server-status$/);

    await server(page, 'server-3').click();
    await expect(page).toHaveURL(/\/ui\/dc1\/nodes\/server-3\//);
  });
});

test.describe('Overview — License', { tag: '@ent' }, () => {
  test('the License tab shows the expiry and documentation links', async ({ page }) => {
    await page.goto('/ui/dc1/overview/server-status');
    await page.locator('[data-test-tab="tab_license"]').click();

    await expect(page).toHaveURL(/\/ui\/dc1\/overview\/license$/);
    await expect(page.getByRole('heading', { name: 'Expiry' })).toBeVisible();
    await expect(page.getByRole('link', { name: /license/i }).first()).toBeVisible();
  });
});
