/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import { test, expect } from '../../fixtures/consul-scenario.ts';
import { MANAGEMENT_TOKEN, POLICIES, READ_ONLY_SECRET, ROLES, TOKENS } from '../../scenarios/acl/seed.ts';
import { loginAsManagement, loginAsToken, rowAction, rowWith } from './helpers.ts';

test.use({ scenario: 'acl' });

/**
 * Scenario: acl
 * Routes: /ui/dc1/acls/{tokens,policies,roles}
 *
 * Permission-driven UI: the seeded "Read-only ACL token" has `acl = "read"`, so
 * it can open every ACL page but not change anything. Where the UI checks
 * `can "create ..."`, `can "write ..."` and `can "delete ..."`, it hides the
 * Create button, turns Edit into View, and drops Save and Delete from forms.
 */
const LISTS = [
  { name: 'tokens', entry: TOKENS.readOnly.Description },
  { name: 'policies', entry: POLICIES.aclReader.Name },
  { name: 'roles', entry: ROLES.aclAuditors.Name },
];

test.describe('ACL pages with a read-only token', () => {
  test.beforeEach(async ({ page, consul }) => {
    await loginAsToken(page, consul, READ_ONLY_SECRET);
  });

  for (const { name, entry } of LISTS) {
    test(`${name} are listed but cannot be created`, async ({ page }) => {
      await page.goto(`/ui/dc1/acls/${name}`);

      await expect(rowWith(page, entry)).toBeVisible();
      await expect(page.locator('[data-test-create]')).toHaveCount(0);
    });
  }

  test('a row offers View instead of Edit', async ({ page }) => {
    await page.goto('/ui/dc1/acls/policies');

    await expect(await rowAction(page, POLICIES.kvReader.Name, 'edit')).toHaveText('View');
  });

  test('a policy page has no Save or Delete', async ({ page, consul }) => {
    consul.useToken(READ_ONLY_SECRET);
    const id = (await consul.policies()).find((p) => p.Name === POLICIES.kvReader.Name)!.ID;
    await page.goto(`/ui/dc1/acls/policies/${id}`);

    await expect(page.getByRole('textbox', { name: 'Name' })).toHaveValue(POLICIES.kvReader.Name);
    await expect(page.getByRole('button', { name: 'Cancel' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Save' })).toHaveCount(0);
    await expect(page.locator('[data-test-delete]')).toHaveCount(0);
  });
});

test.describe('Switching tokens in the UI', () => {
  test('using a read-only token hides actions; logging back in restores them', async ({ page, consul }) => {
    // `loginAs` re-applies its token on every full page load, so after the first
    // `goto` this test only navigates inside the app.
    await loginAsManagement(page, consul);
    await page.goto('/ui/dc1/acls/tokens');
    await expect(page.locator('[data-test-create]')).toBeVisible();

    await (await rowAction(page, TOKENS.readOnly.Description, 'use')).click();
    await page.locator('[data-test-id="confirm-action"]').click();
    await page.getByRole('link', { name: 'Policies' }).click();

    await expect(page).toHaveURL(/\/acls\/policies$/);
    await expect(rowWith(page, POLICIES.aclReader.Name)).toBeVisible();
    await expect(page.locator('[data-test-create]')).toHaveCount(0);

    await page.locator('[data-test-auth-menu]').click();
    await page.locator('[data-test-auth-menu-logout]').click();
    await page.locator('[data-test-auth-menu]').click();
    await page.locator('[data-test-auth-menu-login]').click();
    await page.locator('input[name="auth[SecretID]"]').fill(MANAGEMENT_TOKEN);
    await page.getByRole('dialog', { name: 'Log in to Consul' }).getByRole('button', { name: 'Log in' }).click();
    await page.getByRole('link', { name: 'Roles' }).click();

    await expect(page).toHaveURL(/\/acls\/roles$/);
    await expect(page.locator('[data-test-create]')).toBeVisible();
  });
});
