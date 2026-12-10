/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import { test, expect } from '../../fixtures/consul-scenario.ts';
import { ROLES, TOKENS } from '../../scenarios/acl/seed.ts';
import { cleanup, loginAsManagement, rowWith } from './helpers.ts';

test.use({ scenario: 'acl' });

/**
 * Scenario: acl
 * Routes: /ui/dc1/acls/tokens, /ui/dc1/acls/tokens/create, /ui/dc1/acls/tokens/:accessorId
 *
 * Tokens the specs create are described `e2e-...` and removed in `afterEach`.
 * Selectors come from `Consul::Token::List` and `Consul::Token::Form`:
 * `[data-test-token=<AccessorID>]` is each row's link and `[data-test-create]`
 * the toolbar button.
 */
test.describe('ACL tokens', () => {
  test.beforeEach(async ({ page, consul }) => {
    await loginAsManagement(page, consul);
  });
  test.afterEach(async ({ consul }) => {
    await cleanup(consul);
  });

  test('lists the seeded tokens with their scope and description', async ({ page }) => {
    await page.goto('/ui/dc1/acls/tokens');

    for (const { Description } of Object.values(TOKENS)) {
      await expect(rowWith(page, Description)).toBeVisible();
    }
    await expect(rowWith(page, TOKENS.readOnly.Description)).toContainText('global');
    await expect(page.locator('[data-test-create]')).toBeVisible();
  });

  test('shows the policies and roles a token carries', async ({ page }) => {
    await page.goto('/ui/dc1/acls/tokens');

    await expect(rowWith(page, TOKENS.readOnly.Description).locator('[data-test-rules-policies]')).toContainText('acl-reader');
    await expect(rowWith(page, TOKENS.operator.Description).locator('[data-test-rules-roles]')).toContainText('app-operators');
  });

  test('creates a token with a name and description', async ({ page, consul }) => {
    const description = 'e2e-create-token';
    await page.goto('/ui/dc1/acls/tokens');
    await page.locator('[data-test-create]').click();
    await expect(page).toHaveURL(/\/acls\/tokens\/create$/);

    await page.getByRole('textbox', { name: 'Name' }).fill('e2e-name');
    await page.getByRole('textbox', { name: 'Description' }).fill(description);
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(/\/acls\/tokens$/);
    await expect(rowWith(page, description)).toBeVisible();
    const created = (await consul.tokens()).find((t) => t.Description === description);
    expect(created?.Name).toBe('e2e-name');
  });

  test('creates a token with an applied role', async ({ page, consul }) => {
    const description = 'e2e-role-token';
    await page.goto('/ui/dc1/acls/tokens/create');

    await page.getByRole('textbox', { name: 'Description' }).fill(description);
    await page.getByText('Search for role').click();
    await page.getByRole('option', { name: ROLES.aclAuditors.Name }).click();
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(/\/acls\/tokens$/);
    await expect(rowWith(page, description).locator('[data-test-rules-roles]')).toContainText(ROLES.aclAuditors.Name);
    const created = (await consul.tokens()).find((t) => t.Description === description) as
      | { Roles: Array<{ Name: string }> }
      | undefined;
    expect(created?.Roles.map((r) => r.Name)).toEqual([ROLES.aclAuditors.Name]);
  });

  test('opens a token to show its details', async ({ page, consul }) => {
    const { AccessorID } = await consul.createToken({ Description: 'e2e-view-token' });
    await page.goto('/ui/dc1/acls/tokens');

    await page.locator(`[data-test-token="${AccessorID}"]`).click();

    await expect(page).toHaveURL(new RegExp(`/acls/tokens/${AccessorID}$`));
    await expect(page.getByText('AccessorID')).toBeVisible();
    await expect(page.getByRole('textbox', { name: 'Description' })).toHaveValue('e2e-view-token');
  });

  test('edits a token description', async ({ page, consul }) => {
    const { AccessorID } = await consul.createToken({ Description: 'e2e-edit-token' });
    await page.goto(`/ui/dc1/acls/tokens/${AccessorID}`);

    await page.getByRole('textbox', { name: 'Description' }).fill('e2e-edited-token');
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(/\/acls\/tokens$/);
    await expect(rowWith(page, 'e2e-edited-token')).toBeVisible();
    expect((await consul.tokens()).some((t) => t.Description === 'e2e-edit-token')).toBe(false);
  });

  test('deletes a token from its page', async ({ page, consul }) => {
    const { AccessorID } = await consul.createToken({ Description: 'e2e-delete-token' });
    await page.goto(`/ui/dc1/acls/tokens/${AccessorID}`);

    await page.locator('[data-test-delete]').click();
    await page.locator('[data-test-confirm-delete]').click();

    await expect(page).toHaveURL(/\/acls\/tokens$/);
    await expect(rowWith(page, 'e2e-delete-token')).toHaveCount(0);
    expect((await consul.tokens()).some((t) => t.AccessorID === AccessorID)).toBe(false);
  });

  test('cancelling a new token creates nothing', async ({ page, consul }) => {
    await page.goto('/ui/dc1/acls/tokens/create');

    await page.getByRole('textbox', { name: 'Description' }).fill('e2e-cancel-token');
    await page.getByRole('button', { name: 'Cancel' }).click();

    await expect(page).toHaveURL(/\/acls\/tokens$/);
    expect((await consul.tokens()).some((t) => t.Description === 'e2e-cancel-token')).toBe(false);
  });
});
