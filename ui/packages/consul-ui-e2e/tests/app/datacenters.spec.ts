/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/consul-scenario.ts';

test.use({ scenario: 'federation' });

/**
 * Scenario: federation
 * Routes: /ui/dc1/services, /ui/dc2/services
 *
 * With more than one datacenter the side navigation shows a datacenter menu
 * (`Consul::Datacenter::Selector`, `[data-test-datacenter-menu]`) whose items
 * (`[data-test-dc-item]`) link to the same page in each datacenter. Each
 * datacenter has its own service (`dc1-web`, `dc2-api`), so the data on screen
 * shows which one the UI is reading.
 */
async function openMenu(page: Page) {
  await page.locator('[data-test-datacenter-menu]').getByRole('button').first().click();
}

function dcItem(page: Page, name: string) {
  return page.locator('[data-test-dc-item]').filter({ hasText: name });
}

test.describe('Datacenter switcher', () => {
  test('lists both datacenters, with dc1 marked Primary and Local', async ({ page }) => {
    await page.goto('/ui/dc1/services');
    await openMenu(page);

    await expect(page.locator('[data-test-dc-item]')).toHaveCount(2);
    await expect(dcItem(page, 'dc1')).toContainText('Primary');
    await expect(dcItem(page, 'dc1')).toContainText('Local');
    await expect(dcItem(page, 'dc2')).toBeVisible();
    await expect(dcItem(page, 'dc2')).not.toContainText('Primary');
  });

  test('each datacenter shows its own services', async ({ page }) => {
    await page.goto('/ui/dc1/services');
    await expect(page.locator('[data-test-service-name]', { hasText: 'dc1-web' })).toBeVisible();
    await expect(page.locator('[data-test-service-name]', { hasText: 'dc2-api' })).toHaveCount(0);

    await page.goto('/ui/dc2/services');
    await expect(page.locator('[data-test-service-name]', { hasText: 'dc2-api' })).toBeVisible();
    await expect(page.locator('[data-test-service-name]', { hasText: 'dc1-web' })).toHaveCount(0);
  });

  test('choosing dc2 switches to it, and choosing dc1 switches back', async ({ page }) => {
    await page.goto('/ui/dc1/services');

    await openMenu(page);
    await dcItem(page, 'dc2').click();
    await expect(page).toHaveURL(/\/ui\/dc2\/services/);
    await expect(page.locator('[data-test-service-name]', { hasText: 'dc2-api' })).toBeVisible();

    await openMenu(page);
    await dcItem(page, 'dc1').click();
    await expect(page).toHaveURL(/\/ui\/dc1\/services/);
    await expect(page.locator('[data-test-service-name]', { hasText: 'dc1-web' })).toBeVisible();
  });

  test('switching keeps the current page', async ({ page }) => {
    await page.goto('/ui/dc1/nodes');
    await expect(page.locator('[data-test-node]', { hasText: 'node-primary' })).toBeVisible();

    await openMenu(page);
    await dcItem(page, 'dc2').click();

    await expect(page).toHaveURL(/\/ui\/dc2\/nodes$/);
    await expect(page.locator('[data-test-node]', { hasText: 'node-dc2' })).toBeVisible();
  });
});
