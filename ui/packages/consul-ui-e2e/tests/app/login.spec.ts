/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import type { Page } from '@playwright/test';
import { test, expect, enableAclUi } from '../../fixtures/consul-scenario.ts';
import { MANAGEMENT_TOKEN } from '../../scenarios/acl/seed.ts';

test.use({ scenario: 'acl' });

/**
 * Scenario: acl
 * Routes: any, via the auth menu in the header
 *
 * Logging in and out through the UI (`Consul::Token::Selector`): the header's
 * auth menu (`[data-test-auth-menu]`) offers Log in when there's no token and
 * Log out when there is one. Unlike the ACL specs, which log in up front, these
 * drive the menu itself. The browser starts with no token, so ACL pages ask for one.
 */
async function logIn(page: Page, secretId: string) {
  await page.locator('[data-test-auth-menu]').click();
  await page.locator('[data-test-auth-menu-login]').click();
  await page.locator('input[name="auth[SecretID]"]').fill(secretId);
  await page.getByRole('dialog', { name: 'Log in to Consul' }).getByRole('button', { name: 'Log in' }).click();
}

test.describe('Token login and logout', () => {
  test.beforeEach(async ({ page }) => {
    await enableAclUi(page);
  });

  test('an ACL page without a token asks the user to log in', async ({ page }) => {
    await page.goto('/ui/dc1/acls/tokens');

    await expect(page.locator('[data-test-create]')).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Log in' }).first()).toBeVisible();
  });

  test('logging in with a valid token shows it in Settings and offers Log out', async ({ page }) => {
    await page.goto('/ui/dc1/services');
    await logIn(page, MANAGEMENT_TOKEN);
    await expect(page.getByText('You are now logged in')).toBeVisible();

    await page.locator('[data-test-auth-menu]').click();
    await expect(page.locator('[data-test-auth-menu-logout]')).toBeVisible();
    await page.getByRole('link', { name: 'Settings' }).click();

    await expect(page).toHaveURL(/\/ui\/settings$/);
    await expect(page.getByText('Your Access Token')).toBeVisible();
  });

  test('logging in gives access to ACL pages, and logging out takes it away', async ({ page }) => {
    await page.goto('/ui/dc1/services');
    await logIn(page, MANAGEMENT_TOKEN);
    await expect(page.getByText('You are now logged in')).toBeVisible();

    await page.goto('/ui/dc1/acls/tokens');
    await expect(page.locator('[data-test-create]')).toBeVisible();

    await page.locator('[data-test-auth-menu]').click();
    await page.locator('[data-test-auth-menu-logout]').click();
    await page.goto('/ui/dc1/acls/tokens');

    await expect(page.locator('[data-test-create]')).toHaveCount(0);
    await page.locator('[data-test-auth-menu]').click();
    await expect(page.locator('[data-test-auth-menu-login]')).toBeVisible();
  });

  test('a token Consul does not recognise is rejected with an error', async ({ page }) => {
    await page.goto('/ui/dc1/services');
    await logIn(page, '00000000-0000-4000-8000-00000000dead');

    const dialog = page.getByRole('dialog', { name: 'Log in to Consul' });
    await expect(dialog.getByRole('alert')).toContainText('Invalid token');
    await dialog.getByRole('button', { name: 'Close dialog' }).click();

    await page.locator('[data-test-auth-menu]').click();
    await expect(page.locator('[data-test-auth-menu-login]')).toBeVisible();
  });
});
