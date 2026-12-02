/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/consul-scenario.ts';
import { POLICIES, TOKENS } from '../../scenarios/acl/seed.ts';
import { cleanup, loginAsManagement, rowWith } from './helpers.ts';

test.use({ scenario: 'acl' });

/**
 * Scenario: acl
 * Routes: /ui/dc1/acls/policies, /ui/dc1/acls/policies/create, /ui/dc1/acls/policies/:id
 *
 * Policies the specs create are named `e2e-...` and removed in `afterEach`.
 * `[data-test-policy=<name>]` is each list row's link (`Consul::Policy::List`),
 * and the form (`Consul::Policy::Form`) has a Name field, a Description field
 * and a code editor labelled `policy[Rules]`.
 */
function rulesEditor(page: Page) {
  return page.locator('[aria-label="policy[Rules]"]').first();
}

test.describe('ACL policies', () => {
  test.beforeEach(async ({ page, consul }) => {
    await loginAsManagement(page, consul);
  });
  test.afterEach(async ({ consul }) => {
    await cleanup(consul);
  });

  test('lists the seeded policies and the built-in management policy', async ({ page }) => {
    await page.goto('/ui/dc1/acls/policies');

    for (const { Name, Description } of Object.values(POLICIES)) {
      await expect(page.locator(`[data-test-policy="${Name}"]`)).toBeVisible();
      await expect(rowWith(page, Name)).toContainText(Description);
    }
    await expect(page.locator('[data-test-policy="global-management"]')).toBeVisible();
    await expect(page.locator('[data-test-create]')).toBeVisible();
  });

  test('creates a policy with a name, description and rules', async ({ page, consul }) => {
    await page.goto('/ui/dc1/acls/policies');
    await page.locator('[data-test-create]').click();
    await expect(page).toHaveURL(/\/acls\/policies\/create$/);

    await page.getByRole('textbox', { name: 'Name' }).fill('e2e-create-policy');
    await page.getByRole('textbox', { name: 'Description' }).fill('Created by an e2e test');
    await rulesEditor(page).click();
    await page.keyboard.insertText('key_prefix "e2e/" { policy = "write" }');
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(/\/acls\/policies$/);
    await expect(page.locator('[data-test-policy="e2e-create-policy"]')).toBeVisible();
    const created = (await consul.policies()).find((p) => p.Name === 'e2e-create-policy');
    expect(created?.Description).toBe('Created by an e2e test');
    const { Rules } = (await consul.policy(created!.ID as string)) as { Rules: string };
    expect(Rules).toContain('key_prefix "e2e/"');
  });

  test('Save stays disabled until a name is entered', async ({ page }) => {
    await page.goto('/ui/dc1/acls/policies/create');

    const save = page.getByRole('button', { name: 'Save' });
    await expect(save).toBeDisabled();
    await page.getByRole('textbox', { name: 'Name' }).fill('e2e-needs-name');
    await expect(save).toBeEnabled();
  });

  test('edits a policy description', async ({ page, consul }) => {
    const { ID } = await consul.createPolicy({ Name: 'e2e-edit-policy', Description: 'before', Rules: '' });
    await page.goto(`/ui/dc1/acls/policies/${ID}`);

    await page.getByRole('textbox', { name: 'Description' }).fill('after');
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(/\/acls\/policies$/);
    await expect(rowWith(page, 'e2e-edit-policy')).toContainText('after');
  });

  test('deletes an unused policy after confirming', async ({ page, consul }) => {
    const { ID } = await consul.createPolicy({ Name: 'e2e-delete-policy', Rules: '' });
    await page.goto(`/ui/dc1/acls/policies/${ID}`);

    await page.locator('[data-test-delete]').click();
    await page.locator('[data-test-delete-modal] [data-test-delete]').click();

    await expect(page).toHaveURL(/\/acls\/policies$/);
    await expect(page.locator('[data-test-policy="e2e-delete-policy"]')).toHaveCount(0);
    expect((await consul.policies()).some((p) => p.ID === ID)).toBe(false);
  });

  test('deleting a policy that tokens use warns first, and cancelling keeps it', async ({ page, consul }) => {
    const id = (await consul.policies()).find((p) => p.Name === POLICIES.aclReader.Name)!.ID;
    await page.goto(`/ui/dc1/acls/policies/${id}`);
    // The tokens a policy is applied to are listed on its page.
    await expect(page.getByText('Applied to the following tokens')).toBeVisible();

    await page.locator('[data-test-delete]').click();
    const modal = page.locator('[data-test-delete-modal]');
    await expect(modal).toContainText('Policy in Use');
    await expect(modal).toContainText(TOKENS.readOnly.Description);
    await modal.getByRole('button', { name: 'Cancel' }).click();

    await expect(modal).toHaveCount(0);
    expect((await consul.policies()).some((p) => p.ID === id)).toBe(true);
  });

  test('cancelling a new policy creates nothing', async ({ page, consul }) => {
    await page.goto('/ui/dc1/acls/policies/create');

    await page.getByRole('textbox', { name: 'Name' }).fill('e2e-cancel-policy');
    await page.getByRole('button', { name: 'Cancel' }).click();

    await expect(page).toHaveURL(/\/acls\/policies$/);
    expect((await consul.policies()).some((p) => p.Name === 'e2e-cancel-policy')).toBe(false);
  });
});
