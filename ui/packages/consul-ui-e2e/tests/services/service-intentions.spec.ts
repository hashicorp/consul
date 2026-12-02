/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/consul-scenario.ts';
import { pickDefaultNamespaces, pickService } from '../intentions/form.ts';

test.use({ scenario: 'services' });

/**
 * Scenario: services
 * Routes: /ui/dc1/services/:name/intentions, .../intentions/create, .../intentions/:id
 *
 * A service's Intentions tab lists the intentions it is the source or the
 * destination of. The seeded ones are frontend -> api (allow), api -> db (allow)
 * and frontend -> db (deny). What a test creates uses source `cache` and is
 * removed in `afterEach`.
 */
function intention(page: Page, source: string, destination: string) {
  return page.getByRole('row').filter({
    has: page.locator(`[data-test-intention-source="${source}"]`),
  }).filter({ has: page.locator(`[data-test-intention-destination="${destination}"]`) });
}

test.describe('Service intentions tab', () => {
  test.afterEach(async ({ consul }) => {
    await consul.deleteIntention({ SourceName: 'cache', DestinationName: 'api' });
  });

  test('lists the intentions the service is part of, with their action', async ({ page }) => {
    await page.goto('/ui/dc1/services/api/intentions');

    await expect(page.locator('[data-test-intention]')).toHaveCount(2);
    await expect(intention(page, 'frontend', 'api').locator('[data-test-intention-action="allow"]')).toBeVisible();
    await expect(intention(page, 'api', 'db').locator('[data-test-intention-action="allow"]')).toBeVisible();
  });

  test('shows a deny intention on the destination service', async ({ page }) => {
    await page.goto('/ui/dc1/services/db/intentions');

    await expect(intention(page, 'frontend', 'db').locator('[data-test-intention-action="deny"]')).toBeVisible();
    await expect(intention(page, 'api', 'db').locator('[data-test-intention-action="allow"]')).toBeVisible();
  });

  test('the Deny filter narrows the list to denied intentions', async ({ page }) => {
    await page.goto('/ui/dc1/services/db/intentions');

    await page.locator('[data-test-access-filter]').getByText('Deny', { exact: true }).click();

    await expect(page.locator('[data-test-intention]')).toHaveCount(1);
    await expect(intention(page, 'frontend', 'db')).toBeVisible();
  });

  test('creates an intention for the service from its tab', async ({ page, consul }) => {
    await page.goto('/ui/dc1/services/api/intentions');
    await page.locator('[data-test-create]').click();
    await expect(page).toHaveURL(/\/services\/api\/intentions\/create$/);

    await pickService(page, '[data-test-source-element]', 'cache');
    await pickDefaultNamespaces(page);
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(/\/services\/api\/intentions$/);
    await expect(intention(page, 'cache', 'api').locator('[data-test-intention-action="allow"]')).toBeVisible();
    const created = (await consul.intentions()).find((i) => i.SourceName === 'cache' && i.DestinationName === 'api');
    expect(created?.Action).toBe('allow');
  });

  test('edits an intention from the tab, switching it to Deny', async ({ page, consul }) => {
    await consul.registerIntention({ SourceName: 'cache', DestinationName: 'api', Action: 'allow' });
    await page.goto('/ui/dc1/services/api/intentions');

    await intention(page, 'cache', 'api').locator('[data-test-intention-source]').click();
    await expect(page).toHaveURL(/\/services\/api\/intentions\/.+/);
    await page.getByRole('radio', { name: /Deny/ }).click();
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(/\/services\/api\/intentions$/);
    await expect(intention(page, 'cache', 'api').locator('[data-test-intention-action="deny"]')).toBeVisible();
    const updated = (await consul.intentions()).find((i) => i.SourceName === 'cache' && i.DestinationName === 'api');
    expect(updated?.Action).toBe('deny');
  });
});
