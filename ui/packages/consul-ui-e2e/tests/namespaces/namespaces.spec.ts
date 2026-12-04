/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import type { Page } from '@playwright/test';
import { test, expect, loginAs } from '../../fixtures/consul-scenario.ts';

test.use({ scenario: 'namespaces' });

/**
 * Scenario: namespaces
 * Routes: /ui/dc1/namespaces, /ui/dc1/namespaces/create, /ui/dc1/namespaces/:name
 *
 * The scenario enables ACLs with the management token `1234`. Seeded:
 * engineering, billing, platform, operations, security, team-01..team-50 and
 * the built-in default. Tests that change data use their own `e2e-*`
 * namespaces and remove them in `afterEach`.
 */
const TEMP = ['e2e-created', 'e2e-with-acls', 'e2e-edit', 'e2e-cancel', 'e2e-delete'];
// The list keeps its search filter in the query string when you come back to it.
const LIST = /\/ui\/dc1\/namespaces(\?.*)?$/;

function rowFor(page: Page, name: string) {
  return page.locator('[data-test-tabular-row]').filter({ has: page.locator(`[data-test-nspace="${name}"]`) });
}

function search(page: Page) {
  return page.getByRole('searchbox', { name: 'Search', exact: true });
}

test.describe('Namespaces', { tag: '@ent' }, () => {
  test.beforeEach(async ({ page, consul }) => {
    await loginAs(page, consul, '1234');
  });

  test.afterEach(async ({ consul }) => {
    consul.useToken('1234');
    for (const name of TEMP) await consul.deleteNamespace(name);
  });

  test('lists the seeded namespaces, sorted by name', async ({ page }) => {
    await page.goto('/ui/dc1/namespaces');

    // 56 namespaces: default, 5 named, team-01..team-50; the list pages at 10.
    await expect(page.getByText(/1–10 of 56/)).toBeVisible();
    const names = (await page.locator('[data-test-tabular-row] [data-test-nspace]').allInnerTexts()).map((n) => n.trim());
    expect(names.slice(0, 3)).toEqual(['billing', 'default', 'engineering']);
  });

  test('shows descriptions and the policies and roles applied to a namespace', async ({ page }) => {
    await page.goto('/ui/dc1/namespaces');

    await expect(rowFor(page, 'default')).toContainText('Builtin Default Namespace');
    await expect(rowFor(page, 'engineering')).toContainText('Engineering team workloads');
    await expect(rowFor(page, 'engineering')).toContainText('global-management');
    await expect(rowFor(page, 'engineering')).toContainText('namespace-operator');
  });

  test('search filters the list and the filter can be cleared', async ({ page }) => {
    await page.goto('/ui/dc1/namespaces');

    await search(page).fill('team-');
    await search(page).press('Enter');
    await expect(page.getByText(/1–10 of 50/)).toBeVisible();

    await page.getByRole('button', { name: /Clear filter/ }).click();
    await expect(page.getByText(/1–10 of 56/)).toBeVisible();
  });

  test('the Search Across toggle keeps the list intact', async ({ page }) => {
    await page.goto('/ui/dc1/namespaces');

    await page.getByRole('button', { name: 'Search Across' }).click();
    await expect(rowFor(page, 'default')).toBeVisible();
  });

  test('default has no delete action', async ({ page }) => {
    await page.goto('/ui/dc1/namespaces');

    await rowFor(page, 'default').locator('[data-test-actions-menu]').click();
    await expect(rowFor(page, 'default').locator('[data-test-edit]')).toBeVisible();
    await expect(rowFor(page, 'default').locator('[data-test-delete]')).toHaveCount(0);
  });

  test('edit opens from the list action and the breadcrumb returns to the list', async ({ page }) => {
    await page.goto('/ui/dc1/namespaces');

    await rowFor(page, 'billing').locator('[data-test-actions-menu]').click();
    await rowFor(page, 'billing').locator('[data-test-edit]').click();
    await expect(page).toHaveURL(/\/ui\/dc1\/namespaces\/billing$/);
    await expect(page.getByRole('textbox', { name: /Description/ })).toHaveValue('Billing and payments team workloads');

    await page.locator('[data-test-breadcrumb-list]').getByRole('link', { name: 'Namespaces' }).click();
    await expect(page).toHaveURL(LIST);
  });

  test('edit page is directly navigable', async ({ page }) => {
    await page.goto('/ui/dc1/namespaces/engineering');

    await expect(page.getByRole('textbox', { name: /Description/ })).toHaveValue('Engineering team workloads');
  });

  test('creates a namespace through the UI', async ({ page, consul }) => {
    await page.goto('/ui/dc1/namespaces');
    await page.locator('[data-test-create]').click();
    await expect(page).toHaveURL(/\/ui\/dc1\/namespaces\/create$/);

    await page.getByRole('textbox', { name: /^Name/ }).fill('e2e-created');
    await page.getByRole('textbox', { name: /Description/ }).fill('Created by the e2e suite');
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(LIST);
    consul.useToken('1234');
    const saved = (await consul.namespaces()).find((n) => n.Name === 'e2e-created');
    expect(saved?.Description).toBe('Created by the e2e suite');
  });

  test('creates a namespace with an existing role and policy applied', async ({ page, consul }) => {
    await page.goto('/ui/dc1/namespaces/create');

    await page.getByRole('textbox', { name: /^Name/ }).fill('e2e-with-acls');
    await page.getByRole('combobox', { name: 'Apply an existing role' }).click();
    await page.getByRole('option', { name: 'namespace-viewer' }).click();
    await page.getByRole('combobox', { name: 'Apply an existing policy' }).click();
    await page.getByRole('option', { name: 'namespace-readonly' }).first().click();
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(LIST);
    consul.useToken('1234');
    const saved = (await consul.namespaces()).find((n) => n.Name === 'e2e-with-acls') as {
      ACLs?: { PolicyDefaults?: Array<{ Name: string }>; RoleDefaults?: Array<{ Name: string }> };
    };
    expect(saved.ACLs?.RoleDefaults?.map((r) => r.Name)).toEqual(['namespace-viewer']);
    expect(saved.ACLs?.PolicyDefaults?.map((p) => p.Name)).toEqual(['namespace-readonly']);
  });

  test('edits a description and saves it', async ({ page, consul }) => {
    consul.useToken('1234');
    // A namespace missing a policy or a role default can't be saved from the UI, see the fixme below.
    const policy = (await consul.policies()).find((p) => p.Name === 'namespace-readonly') as { ID: string };
    const role = (await consul.roles()).find((r) => r.Name === 'namespace-viewer') as { ID: string };
    await consul.createNamespace({
      Name: 'e2e-edit',
      Description: 'before',
      ACLs: { PolicyDefaults: [{ ID: policy.ID }], RoleDefaults: [{ ID: role.ID }] },
    });
    await page.goto('/ui/dc1/namespaces/e2e-edit');

    await page.getByRole('textbox', { name: /Description/ }).fill('after');
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(LIST);
    const saved = (await consul.namespaces()).find((n) => n.Name === 'e2e-edit');
    expect(saved?.Description).toBe('after');
  });

  test('cancelling an edit changes nothing', async ({ page, consul }) => {
    consul.useToken('1234');
    await consul.createNamespace({ Name: 'e2e-cancel', Description: 'keep me' });
    await page.goto('/ui/dc1/namespaces/e2e-cancel');

    await page.getByRole('textbox', { name: /Description/ }).fill('discard me');
    await page.getByRole('button', { name: 'Cancel' }).click();

    await expect(page).toHaveURL(LIST);
    const saved = (await consul.namespaces()).find((n) => n.Name === 'e2e-cancel');
    expect(saved?.Description).toBe('keep me');
  });

  test('cancelling an edit of the default namespace leaves it alone', async ({ page, consul }) => {
    consul.useToken('1234');
    await page.goto('/ui/dc1/namespaces/default');
    await page.getByRole('textbox', { name: /Description/ }).fill('discarded');
    await page.getByRole('button', { name: 'Cancel' }).click();

    await expect(page).toHaveURL(LIST);
    expect((await consul.namespaces()).find((n) => n.Name === 'default')?.Description).toBe('Builtin Default Namespace');
  });

  // UI bug: saving a namespace that lacks a policy or a role default (default,
  // security) fails with "Cannot read properties of undefined/null (reading 'map')".
  test.fixme('saves a new description on the default namespace', async ({ page, consul }) => {
    consul.useToken('1234');
    await page.goto('/ui/dc1/namespaces/default');
    await page.getByRole('textbox', { name: /Description/ }).fill('Changed by e2e');
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(LIST);
    expect((await consul.namespaces()).find((n) => n.Name === 'default')?.Description).toBe('Changed by e2e');
  });

  test('deletes a namespace from the list', async ({ page, consul }) => {
    consul.useToken('1234');
    await consul.createNamespace({ Name: 'e2e-delete', Description: 'delete me' });
    await page.goto('/ui/dc1/namespaces');

    await rowFor(page, 'e2e-delete').locator('[data-test-actions-menu]').click();
    await rowFor(page, 'e2e-delete').locator('[data-test-delete]').click();
    await page.locator('[data-test-id="confirm-action"]').click();

    // Namespaces are removed asynchronously, so check the API rather than the row.
    await expect.poll(async () => (await consul.namespaces()).map((n) => n.Name)).not.toContain('e2e-delete');
  });

  test('the namespace selector leads to the list', async ({ page }) => {
    await page.goto('/ui/dc1/services');

    await page.locator('[data-test-nspace-menu]').click();
    await page.getByRole('link', { name: 'View all namespaces' }).click();
    await expect(page).toHaveURL(LIST);
  });
});
