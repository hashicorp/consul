/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import { test, expect, loginAs } from '../../fixtures/consul-scenario.ts';

test.use({ scenario: 'auth-methods-enterprise' });

/**
 * Scenario: auth-methods-enterprise
 * Routes: /ui/dc1/acls/auth-methods, /ui/dc1/acls/auth-methods/:name,
 *         /ui/dc1/acls/auth-methods/:name/nspace-rules
 *
 * JWT methods validated against a static key, so no identity provider is
 * needed. Seeded: `ns-rules-jwt` (two namespace rules), `no-rules-jwt`
 * (none) and `eng-jwt`, which lives in the `engineering` namespace.
 */
test.describe('Auth methods and namespaces', { tag: '@ent' }, () => {
  test.beforeEach(async ({ page, consul }) => {
    await loginAs(page, consul, '1234'); // management token, see scenarios/auth-methods-enterprise/seed.ts
  });

  test('the default namespace lists only its own auth methods', async ({ page }) => {
    await page.goto('/ui/dc1/acls/auth-methods');

    await expect(page.locator('[data-test-auth-method]', { hasText: 'ns-rules-jwt' })).toBeVisible();
    await expect(page.locator('[data-test-auth-method]', { hasText: 'no-rules-jwt' })).toBeVisible();
    await expect(page.locator('[data-test-auth-method]', { hasText: 'eng-jwt' })).toHaveCount(0);
  });

  test('a namespace-scoped method is listed once its namespace is selected', async ({ page }) => {
    await page.goto('/ui/dc1/services');
    await page.locator('[data-test-nspace-menu]').click();
    await page.locator('[data-test-nspace-item]', { hasText: 'engineering' }).click();
    await page.getByRole('link', { name: 'Auth Methods' }).click();

    await expect(page.locator('[data-test-auth-method]', { hasText: 'eng-jwt' })).toBeVisible();
    await expect(page.locator('[data-test-auth-method]', { hasText: 'ns-rules-jwt' })).toHaveCount(0);
  });

  test('the Namespace rules tab lists the rules in order', async ({ page }) => {
    await page.goto('/ui/dc1/acls/auth-methods/ns-rules-jwt');
    await page.locator('[data-test-tab="tab_namespace-rules"]').click();

    await expect(page).toHaveURL(/\/auth-methods\/ns-rules-jwt\/nspace-rules$/);
    await expect(page.getByText('first matching namespace rule wins')).toBeVisible();
    const rows = page.getByRole('row');
    await expect(rows.filter({ hasText: 'value.team == "billing"' })).toContainText('billing');
    // The catch-all rule has an empty selector.
    await expect(rows.nth(2)).toContainText('engineering');
  });

  test('the Namespace rules tab is directly navigable', async ({ page }) => {
    await page.goto('/ui/dc1/acls/auth-methods/ns-rules-jwt/nspace-rules');

    await expect(page.getByRole('row').filter({ hasText: 'value.team == "billing"' })).toBeVisible();
  });

  test('a method without rules shows the empty state', async ({ page }) => {
    await page.goto('/ui/dc1/acls/auth-methods/no-rules-jwt/nspace-rules');

    await expect(page.getByRole('heading', { name: 'No namespace rules' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Read the documentation' })).toBeVisible();
  });

  test('the detail tabs switch between General info, Namespace rules and Binding rules', async ({ page }) => {
    await page.goto('/ui/dc1/acls/auth-methods/ns-rules-jwt');
    await expect(page.getByText('JWT method that routes tokens to a namespace by claim.')).toBeVisible();

    await page.locator('[data-test-tab="tab_namespace-rules"]').click();
    await expect(page).toHaveURL(/nspace-rules$/);
    await page.locator('[data-test-tab="tab_binding-rules"]').click();
    await expect(page).toHaveURL(/binding-rules$/);
    await page.locator('[data-test-tab="tab_general-info"]').click();
    await expect(page).toHaveURL(/\/auth-methods\/ns-rules-jwt\/auth-method$/);
  });
});
