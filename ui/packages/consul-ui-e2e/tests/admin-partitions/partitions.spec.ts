/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/consul-scenario.ts';

test.use({ scenario: 'admin-partitions' });

/**
 * Scenario: admin-partitions
 * Routes: /ui/dc1/partitions, /ui/dc1/partitions/create, /ui/dc1/partitions/:name
 *
 * Seeded: billing, finance, security (no description) and team-01..team-50,
 * plus the built-in default (54 in total). Tests that change data use their
 * own `e2e-*` partitions and remove them in `afterEach`, so the seeded rows
 * stay exact.
 */
// Partition deletion is asynchronous, so each test gets its own name.
const TEMP = ['e2e-created', 'e2e-edit', 'e2e-cancel', 'e2e-delete'];
// The list keeps its search filter in the query string when you come back to it.
const LIST = /\/ui\/dc1\/partitions(\?.*)?$/;

function rowFor(page: Page, name: string) {
  return page.locator('[data-test-tabular-row]').filter({ has: page.locator(`[data-test-partition="${name}"]`) });
}

function search(page: Page) {
  return page.getByRole('searchbox', { name: 'Search', exact: true });
}

test.describe('Admin partitions', { tag: '@ent' }, () => {
  test.afterEach(async ({ consul }) => {
    for (const name of TEMP) await consul.deletePartition(name);
  });

  test('lists all 54 partitions sorted by name ascending', async ({ page }) => {
    await page.goto('/ui/dc1/partitions');

    // The list pages at 10 rows; the pager carries the total.
    await expect(page.getByText(/1–10 of 54/)).toBeVisible();
    const names = (await page.locator('[data-test-tabular-row] [data-test-partition]').allInnerTexts()).map((n) => n.trim());
    expect(names).toEqual(['billing', 'default', 'finance', 'security', ...Array.from({ length: 6 }, (_, i) => `team-0${i + 1}`)]);
  });

  test('shows descriptions, and none for security', async ({ page }) => {
    await page.goto('/ui/dc1/partitions');

    await expect(rowFor(page, 'billing')).toContainText('Billing and payments team workloads');
    await expect(rowFor(page, 'default')).toContainText('Builtin Default Partition');
    await expect(rowFor(page, 'security').locator('[data-test-description]')).toHaveText('');
  });

  test('search filters at scale and can be cleared', async ({ page }) => {
    await page.goto('/ui/dc1/partitions');

    // Plain "team" also matches the billing and finance descriptions.
    await search(page).fill('team-');
    await search(page).press('Enter');
    await expect(page.getByText(/1–10 of 50/)).toBeVisible();

    await page.getByRole('button', { name: /Clear filter/ }).click();
    await expect(page.getByText(/1–10 of 54/)).toBeVisible();
  });

  test('search with no match shows no partitions', async ({ page }) => {
    await page.goto('/ui/dc1/partitions');

    await search(page).fill('zzz-nonexistent');
    await search(page).press('Enter');
    await expect(page.locator('[data-test-tabular-row]')).toHaveCount(0);
  });

  test('search matches descriptions too', async ({ page }) => {
    await page.goto('/ui/dc1/partitions');

    await search(page).fill('ledger');
    await search(page).press('Enter');
    await expect(page.locator('[data-test-tabular-row]')).toHaveCount(1);
    await expect(rowFor(page, 'finance')).toBeVisible();
  });

  test('the Search Across toggle keeps the list intact', async ({ page }) => {
    await page.goto('/ui/dc1/partitions');

    await page.getByRole('button', { name: 'Search Across' }).click();
    await expect(rowFor(page, 'default')).toBeVisible();
    await expect(page.getByText(/1–10 of 54/)).toBeVisible();
  });

  test('default has no delete action', async ({ page }) => {
    await page.goto('/ui/dc1/partitions');

    await rowFor(page, 'default').locator('[data-test-actions-menu]').click();
    await expect(rowFor(page, 'default').locator('[data-test-edit-action]')).toBeVisible();
    await expect(rowFor(page, 'default').locator('[data-test-delete-action]')).toHaveCount(0);
  });

  test('edit opens from the list action and the breadcrumb returns to the list', async ({ page }) => {
    await page.goto('/ui/dc1/partitions');

    await rowFor(page, 'billing').locator('[data-test-actions-menu]').click();
    await rowFor(page, 'billing').locator('[data-test-edit-action]').click();
    await expect(page).toHaveURL(/\/ui\/dc1\/partitions\/billing$/);
    await expect(page.getByRole('textbox', { name: /Description/ })).toHaveValue('Billing and payments team workloads');

    await page.locator('[data-test-breadcrumb-list]').getByRole('link', { name: 'Admin Partitions' }).click();
    await expect(page).toHaveURL(LIST);
  });

  test('edit page is directly navigable and offers delete', async ({ page }) => {
    await page.goto('/ui/dc1/partitions/finance');

    await expect(page.getByRole('textbox', { name: /Description/ })).toHaveValue('Finance and ledger team workloads');
    await expect(page.locator('[data-test-delete]')).toBeVisible();
  });

  test('creates a partition through the UI', async ({ page, consul }) => {
    await page.goto('/ui/dc1/partitions');
    await page.locator('[data-test-create]').click();
    await expect(page).toHaveURL(/\/ui\/dc1\/partitions\/create$/);

    await page.getByRole('textbox', { name: /^Name/ }).fill('e2e-created');
    await page.getByRole('textbox', { name: /Description/ }).fill('Created by the e2e suite');
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(LIST);
    await expect(rowFor(page, 'e2e-created')).toContainText('Created by the e2e suite');
    expect((await consul.partitions()).map((p) => p.Name)).toContain('e2e-created');
  });

  test('edits a description and saves it', async ({ page, consul }) => {
    await consul.createPartition({ Name: 'e2e-edit', Description: 'before' });
    await page.goto('/ui/dc1/partitions/e2e-edit');

    await page.getByRole('textbox', { name: /Description/ }).fill('after');
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(LIST);
    await expect(rowFor(page, 'e2e-edit')).toContainText('after');
    const saved = (await consul.partitions()).find((p) => p.Name === 'e2e-edit');
    expect(saved?.Description).toBe('after');
  });

  test('cancelling an edit changes nothing', async ({ page, consul }) => {
    await consul.createPartition({ Name: 'e2e-cancel', Description: 'keep me' });
    await page.goto('/ui/dc1/partitions/e2e-cancel');

    await page.getByRole('textbox', { name: /Description/ }).fill('discard me');
    await page.getByRole('button', { name: 'Cancel' }).click();

    await expect(page).toHaveURL(LIST);
    await expect(rowFor(page, 'e2e-cancel')).toContainText('keep me');
    const saved = (await consul.partitions()).find((p) => p.Name === 'e2e-cancel');
    expect(saved?.Description).toBe('keep me');
  });

  test('deletes a partition from the list', async ({ page, consul }) => {
    await consul.createPartition({ Name: 'e2e-delete', Description: 'delete me' });
    await page.goto('/ui/dc1/partitions');

    await rowFor(page, 'e2e-delete').locator('[data-test-actions-menu]').click();
    await rowFor(page, 'e2e-delete').locator('[data-test-delete-action]').click();
    await page.locator('[data-test-id="confirm-action"]').click();

    // Partitions are removed asynchronously, so check the API rather than the row.
    await expect.poll(async () => (await consul.partitions()).map((p) => p.Name)).not.toContain('e2e-delete');
  });

  test('the partition selector leads to the list', async ({ page }) => {
    await page.goto('/ui/dc1/services');

    await page.locator('[data-test-partition-menu]').click();
    await page.getByRole('link', { name: 'View all partitions' }).click();
    await expect(page).toHaveURL(LIST);
    await expect(page.getByRole('heading', { name: 'Admin Partitions' }).first()).toBeVisible();
  });
});
