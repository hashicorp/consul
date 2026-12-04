/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/consul-scenario.ts';
import { pickService } from '../intentions/form.ts';

test.use({ scenario: 'intentions-enterprise' });

/**
 * Scenario: intentions-enterprise
 * Routes: /ui/dc1/intentions, /ui/dc1/intentions/create
 *
 * Seeded: namespace `billing`, partition `finance`, and three intentions from
 * default/default `web` to `api` (allow), to `payments` in billing (deny) and
 * to `ledger` in finance (allow). Tests that create intentions use `ent-`
 * names and remove them in `afterEach`.
 */
const LIST = /\/ui\/dc1\/intentions(\?.*)?$/;

function rowFor(page: Page, destination: string) {
  return page.getByRole('row').filter({ has: page.locator(`[data-test-intention-destination="${destination}"]`) });
}

async function pick(page: Page, label: string, option: string) {
  await page.getByRole('combobox', { name: label }).click();
  await page.getByRole('option', { name: option, exact: true }).click();
}

test.describe('Enterprise intentions', { tag: '@ent' }, () => {
  test.afterEach(async ({ consul }) => {
    await consul.deleteIntention({ SourceName: 'web', DestinationName: 'ent-ns', DestinationNS: 'billing' });
    await consul.deleteIntention({ SourceName: 'web', DestinationName: 'ent-part', DestinationPartition: 'finance' });
  });

  test('the list shows the namespace and partition of each side', async ({ page }) => {
    await page.goto('/ui/dc1/intentions');

    await expect(rowFor(page, 'payments')).toContainText('default / billing');
    await expect(rowFor(page, 'ledger')).toContainText('finance / default');
    await expect(rowFor(page, 'payments').locator('[data-test-intention-action="deny"]')).toBeVisible();
    await expect(rowFor(page, 'ledger').locator('[data-test-intention-action="allow"]')).toBeVisible();
  });

  test('the create form has namespace and partition pickers on both sides', async ({ page }) => {
    await page.goto('/ui/dc1/intentions/create');

    for (const side of ['Source', 'Destination']) {
      await expect(page.locator(`[data-test-${side.toLowerCase()}-nspace]`)).toBeVisible();
      await expect(page.locator(`[data-test-${side.toLowerCase()}-partition]`)).toBeVisible();
      await expect(page.getByRole('combobox', { name: `${side} namespace` })).toContainText('All Namespaces');
      await expect(page.getByRole('combobox', { name: `${side} partition` })).toContainText('default');
    }
  });

  test('the namespace pickers offer default and billing', async ({ page }) => {
    await page.goto('/ui/dc1/intentions/create');

    for (const side of ['Source', 'Destination']) {
      await page.getByRole('combobox', { name: `${side} namespace` }).click();
      await expect(page.getByRole('option', { name: 'billing', exact: true })).toBeVisible();
      await expect(page.getByRole('option', { name: 'default', exact: true })).toBeVisible();
      await page.keyboard.press('Escape');
    }
  });

  test('the partition pickers offer default and finance', async ({ page }) => {
    await page.goto('/ui/dc1/intentions/create');

    for (const side of ['Source', 'Destination']) {
      await page.getByRole('combobox', { name: `${side} partition` }).click();
      await expect(page.getByRole('option', { name: 'finance', exact: true })).toBeVisible();
      await expect(page.getByRole('option', { name: 'default', exact: true })).toBeVisible();
      await page.keyboard.press('Escape');
    }
  });

  test('creates a cross-namespace intention', async ({ page, consul }) => {
    await page.goto('/ui/dc1/intentions/create');

    await pickService(page, '[data-test-source-element]', 'web');
    await pickService(page, '[data-test-destination-element]', 'ent-ns', { create: true });
    await pick(page, 'Source namespace', 'default');
    await pick(page, 'Destination namespace', 'billing');
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(LIST);
    await expect(rowFor(page, 'ent-ns')).toContainText('default / billing');
    const created = (await consul.intentions()).find((i) => i.DestinationName === 'ent-ns');
    expect(created?.SourceNS).toBe('default');
    expect(created?.DestinationNS).toBe('billing');
  });

  test('creates a cross-partition intention', async ({ page, consul }) => {
    await page.goto('/ui/dc1/intentions/create');

    await pickService(page, '[data-test-source-element]', 'web');
    await pickService(page, '[data-test-destination-element]', 'ent-part', { create: true });
    await pick(page, 'Source namespace', 'default');
    await pick(page, 'Destination namespace', 'default');
    await pick(page, 'Destination partition', 'finance');
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(LIST);
    await expect(rowFor(page, 'ent-part')).toContainText('finance / default');
    const created = (await consul.intentions()).find((i) => i.DestinationName === 'ent-part');
    expect(created?.SourcePartition).toBe('default');
    expect(created?.DestinationPartition).toBe('finance');
  });
});
