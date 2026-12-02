/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import { test, expect } from '../../fixtures/consul-scenario.ts';
import { serviceRow } from './helpers.ts';

test.use({ scenario: 'services' });

/**
 * Scenario: services
 * Route: /ui/dc1/services
 *
 * The services list (`Consul::Service::Table` and `Consul::Service::Toolbar`).
 * The scenario's graph is frontend, api (2 instances), db and cache, plus
 * Consul's own `consul` service; sidecar proxies aren't listed. Only `cache` is
 * unhealthy (its TTL check is critical).
 */
const SERVICES = ['api', 'cache', 'consul', 'db', 'frontend'];

test.describe('Services list', () => {
  test.beforeEach(async ({ page }) => {
    await page.goto('/ui/dc1/services');
    await expect(page.locator('[data-test-service-name]').first()).toBeVisible();
  });

  test('lists the services, without their sidecar proxies', async ({ page }) => {
    await expect(page.locator('[data-test-service-name]')).toHaveCount(SERVICES.length);
    for (const name of SERVICES) {
      await expect(serviceRow(page, name)).toBeVisible();
    }
    await expect(page.getByText('-sidecar-proxy')).toHaveCount(0);
  });

  test('shows each service health, with only cache critical', async ({ page }) => {
    for (const name of SERVICES) {
      const status = name === 'cache' ? 'critical' : 'passing';
      await expect(serviceRow(page, name).locator('[data-test-service-health]')).toHaveAttribute(
        'data-test-service-health',
        status,
      );
    }
  });

  test('shows the instance count and marks services that are in the mesh', async ({ page }) => {
    await expect(serviceRow(page, 'api')).toContainText('2 instances');
    await expect(serviceRow(page, 'frontend')).toContainText('1 instance');

    await expect(page.locator('[data-test-mesh]')).toHaveCount(4);
    await expect(serviceRow(page, 'consul').locator('[data-test-mesh]')).toHaveCount(0);
  });

  test('a tags toggle appears on every tagged service', async ({ page }) => {
    for (const name of ['api', 'cache', 'db', 'frontend']) {
      await expect(serviceRow(page, name).locator('[data-test-service-tags]')).toBeVisible();
    }
    await expect(serviceRow(page, 'consul').locator('[data-test-service-tags]')).toHaveCount(0);
  });

  test('searching narrows the list to matching services', async ({ page }) => {
    // The box filters on keystroke events, not a plain `input` event.
    const search = page.getByRole('searchbox', { name: 'Search', exact: true });
    await search.pressSequentially('fro');
    await search.press('Enter');

    await expect(page.locator('[data-test-service-name]')).toHaveCount(1);
    await expect(serviceRow(page, 'frontend')).toBeVisible();
  });

  test('the Critical health filter shows only cache', async ({ page }) => {
    await page.locator('[data-test-health-filter]').getByText('Critical', { exact: true }).click();

    await expect(page.locator('[data-test-service-name]')).toHaveCount(1);
    await expect(serviceRow(page, 'cache')).toBeVisible();
  });

  test('opening a service goes to its page', async ({ page }) => {
    await page.locator('[data-test-service-name]', { hasText: /^\s*frontend\s*$/ }).click();

    await expect(page).toHaveURL(/\/ui\/dc1\/services\/frontend\//);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('frontend');
  });
});
