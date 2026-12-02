/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/consul-scenario.ts';

test.use({ scenario: 'terminating-gateway' });

/**
 * Scenario: terminating-gateway
 * Route: /ui/dc1/services/api-gateway/services (dc.services.show.services)
 *
 * The "Linked Services" tab (`app/templates/dc/services/show/services.hbs`)
 * only renders when `item.Service.Kind === 'terminating-gateway'`. It lists the
 * gateway's linked services with `Consul::Service::Table`, one
 * `<tr data-test-tabular-row>` per service. Per row:
 *   - the name (`[data-test-service-name]`) and, when tagged, a tags toggle
 *     (`[data-test-service-tags]`)
 *   - the aggregated health, `<td data-test-service-health={{MeshStatus}}>`
 *   - an instance count, and a "Registered via X" badge
 *     (`[data-test-external-source=X]`) for services registered by an
 *     external source
 *
 * See `scenarios/terminating-gateway/{README.md,seed.ts}` for the seeded data:
 * 25 services `backend-01`..`backend-25`, instance count cycling 1/2/3, health
 * cycling passing/passing/passing/warning/critical, external sources on
 * 01/06/11/16/21, and 03/17 untagged.
 */
const GATEWAY = '/ui/dc1/services/api-gateway';
const LINKED = `${GATEWAY}/services`;

// `backend-NN` names are fixed width, so none is a substring of another.
function row(page: Page, name: string) {
  return page.locator('[data-test-tabular-row]').filter({ hasText: name });
}

// The table is paginated (10 per page) and sorted by health, so a given
// service isn't reliably on the first page. Search narrows it to that service.
// The box filters on keystroke events, not a plain `input` event, so type it
// out and press Enter.
async function search(page: Page, text: string) {
  const box = page.getByRole('searchbox', { name: 'Search', exact: true });
  await box.pressSequentially(text);
  await box.press('Enter');
}

async function showAllRows(page: Page) {
  await page.getByRole('combobox', { name: 'Items per page' }).selectOption('50');
}

test.describe('Terminating gateway — Linked Services tab', () => {
  test('is reachable from the gateway page and lists all 25 linked services', async ({ page }) => {
    await page.goto(GATEWAY);
    await page.locator('[data-test-tab="tab_linked-services"]').click();
    await expect(page).toHaveURL(/\/services\/api-gateway\/services$/);

    await showAllRows(page);
    await expect(page.locator('[data-test-service-name]')).toHaveCount(25);
    await expect(row(page, 'backend-01').locator('[data-test-service-name]')).toHaveText('backend-01');
    await expect(row(page, 'backend-25').locator('[data-test-service-name]')).toHaveText('backend-25');
  });

  test('the tab is not shown on a service that is not a terminating gateway', async ({ page }) => {
    await page.goto('/ui/dc1/services/backend-01');

    await expect(page.locator('[data-test-tab="tab_instances"]')).toBeVisible();
    await expect(page.locator('[data-test-tab="tab_linked-services"]')).toHaveCount(0);
  });

  test('each row shows its aggregated health status', async ({ page }) => {
    await page.goto(LINKED);
    await showAllRows(page);

    // Health cycles passing x3, warning, critical; only the last instance of
    // a multi-instance service carries the non-passing status.
    for (const [name, status] of [
      ['backend-01', 'passing'],
      ['backend-02', 'passing'],
      ['backend-03', 'passing'],
      ['backend-04', 'warning'],
      ['backend-05', 'critical'],
    ]) {
      await expect(row(page, name).locator('[data-test-service-health]')).toHaveAttribute(
        'data-test-service-health',
        status,
      );
    }
  });

  test('instance counts vary across 1, 2 and 3 instances', async ({ page }) => {
    await page.goto(LINKED);
    await showAllRows(page);

    await expect(row(page, 'backend-01')).toContainText('1 instance');
    await expect(row(page, 'backend-02')).toContainText('2 instances');
    await expect(row(page, 'backend-03')).toContainText('3 instances');
  });

  test('only the 5 externally-registered services show a "Registered via" badge', async ({ page }) => {
    await page.goto(LINKED);
    await showAllRows(page);

    await expect(page.locator('[data-test-external-source]')).toHaveCount(5);
    for (const [name, source] of [
      ['backend-01', 'vault'],
      ['backend-06', 'kubernetes'],
      ['backend-11', 'terraform'],
      ['backend-16', 'consul-api-gateway'],
      ['backend-21', 'nomad'],
    ]) {
      await expect(row(page, name).locator(`[data-test-external-source="${source}"]`)).toBeVisible();
    }
    await expect(row(page, 'backend-02').locator('[data-test-external-source]')).toHaveCount(0);
  });

  test('tagged services show a tags toggle and untagged ones do not', async ({ page }) => {
    await page.goto(LINKED);
    await showAllRows(page);

    await expect(row(page, 'backend-01').locator('[data-test-service-tags]')).toBeVisible();
    await expect(row(page, 'backend-03').locator('[data-test-service-tags]')).toHaveCount(0);
    await expect(row(page, 'backend-17').locator('[data-test-service-tags]')).toHaveCount(0);
  });

  test('searching narrows the table to the matching service', async ({ page }) => {
    await page.goto(LINKED);

    await search(page, 'backend-07');

    await expect(page.locator('[data-test-service-name]')).toHaveCount(1);
    await expect(page.locator('[data-test-service-name]')).toHaveText('backend-07');
  });
});
