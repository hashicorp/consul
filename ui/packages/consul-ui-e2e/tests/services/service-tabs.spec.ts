/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/consul-scenario.ts';
import { API_INSTANCES } from '../../scenarios/services/seed.ts';
import { serviceRow, tab } from './helpers.ts';

test.use({ scenario: 'services' });

/**
 * Scenario: services
 * Routes: /ui/dc1/services/:name/{topology,instances,tags}
 *
 * A service page (`dc/services/show.hbs`) shows tabs according to what the
 * service is. Topology cards (`[data-test-topology-metrics-card]`) are one per
 * upstream or downstream; a card's `data-permission` is its intention verdict.
 */
function card(page: Page, name: string) {
  return page.locator('[data-test-topology-metrics-card]').filter({ hasText: new RegExp(`^\\s*${name}\\b`) });
}

test.describe('Service tabs', () => {
  test('a mesh service has Topology, Instances, Intentions, Routing and Tags', async ({ page }) => {
    await page.goto('/ui/dc1/services/frontend/instances');

    for (const slug of ['topology', 'instances', 'intentions', 'routing', 'tags']) {
      await expect(tab(page, slug)).toBeVisible();
    }
  });
});

test.describe('Instances tab', () => {
  test('lists each instance of a service with its address', async ({ page }) => {
    await page.goto('/ui/dc1/services/api/instances');

    for (const { id, port } of API_INSTANCES) {
      const row = serviceRow(page, id);
      await expect(row).toBeVisible();
      await expect(row.locator('[data-test-address]')).toHaveText(new RegExp(`127\\.0\\.0\\.1:${port}`));
      await expect(row.locator('[data-test-node-name]')).toHaveText('node-primary');
    }
    await expect(page.locator('[data-test-service-name]')).toHaveCount(API_INSTANCES.length);
  });

  test('opening an instance goes to its page', async ({ page }) => {
    await page.goto('/ui/dc1/services/api/instances');

    await page.locator('[data-test-service-name]', { hasText: /^\s*api-2\s*$/ }).click();

    await expect(page).toHaveURL(/\/services\/api\/instances\/node-primary\/api-2\//);
  });
});

test.describe('Tags tab', () => {
  test('shows the tags of all the service instances', async ({ page }) => {
    await page.goto('/ui/dc1/services/api/tags');

    const tags = page.locator('[data-test-tags]');
    for (const tag of ['v1', 'v2', 'internal', 'canary']) {
      await expect(tags).toContainText(tag);
    }
  });
});

test.describe('Topology tab', () => {
  test('frontend lists its three upstreams from the proxy registration', async ({ page }) => {
    await page.goto('/ui/dc1/services/frontend/topology');

    await expect(page.locator('[data-test-topology-metrics-card]')).toHaveCount(3);
    for (const name of ['api', 'cache', 'db']) {
      await expect(card(page, name)).toBeVisible();
    }
    await expect(page.locator('[data-test-topology-metrics-source-type]').first()).toContainText(
      'Defined in proxy registration',
    );
  });

  test('each card shows whether an intention allows or denies the connection', async ({ page }) => {
    await page.goto('/ui/dc1/services/frontend/topology');

    await expect(card(page, 'api')).toHaveAttribute('data-permission', 'allow');
    await expect(card(page, 'db')).toHaveAttribute('data-permission', 'deny');
  });

  test('a card shows the health of the service behind it', async ({ page }) => {
    await page.goto('/ui/dc1/services/frontend/topology');

    await expect(card(page, 'api')).toContainText('Passing');
    await expect(card(page, 'api')).not.toContainText('Critical');
    await expect(card(page, 'cache')).toContainText('Critical');
  });

  test('api has frontend as a downstream and db as an upstream', async ({ page }) => {
    await page.goto('/ui/dc1/services/api/topology');

    await expect(page.locator('[data-test-topology-metrics-card]')).toHaveCount(2);
    await expect(card(page, 'frontend')).toBeVisible();
    await expect(card(page, 'db')).toBeVisible();
  });

  test('warns that the default ACL policy allows all services to connect', async ({ page }) => {
    await page.goto('/ui/dc1/services/api/topology');

    await expect(page.locator('[data-test-notice="default-allow"]')).toBeVisible();
  });

  test('a card opens the service it stands for', async ({ page }) => {
    await page.goto('/ui/dc1/services/frontend/topology');

    await card(page, 'api').click();

    await expect(page).toHaveURL(/\/ui\/dc1\/services\/api\//);
  });
});
