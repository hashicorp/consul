/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import { test, expect } from '../../fixtures/consul-scenario.ts';
import { POLICIES, ROLES, TOKENS } from '../../scenarios/acl/seed.ts';
import { cleanup, loginAsManagement, rowAction, rowWith } from './helpers.ts';

test.use({ scenario: 'acl' });

/**
 * Scenario: acl
 * Routes: /ui/dc1/acls/roles, /ui/dc1/acls/roles/create, /ui/dc1/acls/roles/:id
 *
 * Roles the specs create are named `e2e-...` and removed in `afterEach`.
 * `[data-test-role=<name>]` is each list row's link (`Consul::Role::List`); a
 * row's `[data-test-rules]` holds the policies it carries. The form's "Apply an
 * existing policy" field is a searchable select (`ChildSelector`).
 */
test.describe('ACL roles', () => {
  test.beforeEach(async ({ page, consul }) => {
    await loginAsManagement(page, consul);
  });
  test.afterEach(async ({ consul }) => {
    await cleanup(consul);
  });

  test('lists the seeded roles with their policies and description', async ({ page }) => {
    await page.goto('/ui/dc1/acls/roles');

    for (const { Name, Description } of Object.values(ROLES)) {
      await expect(page.locator(`[data-test-role="${Name}"]`)).toBeVisible();
      await expect(rowWith(page, Name)).toContainText(Description);
    }
    const operators = rowWith(page, ROLES.appOperators.Name).locator('[data-test-rules]');
    await expect(operators).toContainText(POLICIES.serviceWriter.Name);
    await expect(operators).toContainText(POLICIES.kvReader.Name);
    await expect(page.locator('[data-test-create]')).toBeVisible();
  });

  test('creates a role with a name, description and an applied policy', async ({ page, consul }) => {
    await page.goto('/ui/dc1/acls/roles');
    await page.locator('[data-test-create]').click();
    await expect(page).toHaveURL(/\/acls\/roles\/create$/);

    await page.getByRole('textbox', { name: 'Name' }).fill('e2e-create-role');
    await page.getByRole('textbox', { name: 'Description' }).fill('Created by an e2e test');
    await page.getByText('Search for policy').click();
    await page.getByRole('option', { name: POLICIES.kvReader.Name }).click();
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(/\/acls\/roles$/);
    await expect(rowWith(page, 'e2e-create-role').locator('[data-test-rules]')).toContainText(POLICIES.kvReader.Name);
    const created = (await consul.roles()).find((r) => r.Name === 'e2e-create-role') as
      | { Description: string; Policies: Array<{ Name: string }> }
      | undefined;
    expect(created?.Description).toBe('Created by an e2e test');
    expect(created?.Policies.map((p) => p.Name)).toEqual([POLICIES.kvReader.Name]);
  });

  test('Save stays disabled until a name is entered', async ({ page }) => {
    await page.goto('/ui/dc1/acls/roles/create');

    const save = page.getByRole('button', { name: 'Save' });
    await expect(save).toBeDisabled();
    await page.getByRole('textbox', { name: 'Name' }).fill('e2e-needs-name');
    await expect(save).toBeEnabled();
  });

  test('edits a role description', async ({ page, consul }) => {
    const { ID } = await consul.createRole({ Name: 'e2e-edit-role', Description: 'before' });
    await page.goto(`/ui/dc1/acls/roles/${ID}`);

    await page.getByRole('textbox', { name: 'Description' }).fill('after');
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(/\/acls\/roles$/);
    await expect(rowWith(page, 'e2e-edit-role')).toContainText('after');
  });

  test('deletes an unused role from the list after confirming', async ({ page, consul }) => {
    const { ID } = await consul.createRole({ Name: 'e2e-delete-role' });
    await page.goto('/ui/dc1/acls/roles');

    await (await rowAction(page, 'e2e-delete-role', 'delete')).click();
    await page.locator('[data-test-id="confirm-action"]').click();

    await expect(page.locator('[data-test-role="e2e-delete-role"]')).toHaveCount(0);
    await expect.poll(async () => (await consul.roles()).some((r) => r.ID === ID)).toBe(false);
  });

  // UI bug: `Consul::Role::Form` no longer passes its token lookup to `@onItemsChange`
  // (removed in #23928; the policy form still does), so the edit page's `items` stay
  // empty and deleting a role that tokens use skips the "Role in Use" warning. Re-enable
  // once the role form's DataSource calls `@onchange={{@onItemsChange}}` again.
  test.fixme('deleting a role that tokens use warns first, and cancelling keeps it', async ({ page, consul }) => {
    const id = (await consul.roles()).find((r) => r.Name === ROLES.appOperators.Name)!.ID;
    await page.goto(`/ui/dc1/acls/roles/${id}`);
    await expect(page.getByText('Where is this role used?')).toBeVisible();

    await page.getByRole('button', { name: 'Delete' }).click();
    const modal = page.getByRole('dialog');
    await expect(modal).toContainText('Role in Use');
    await expect(modal).toContainText(TOKENS.operator.Description);
    await modal.getByRole('button', { name: 'Cancel' }).click();

    await expect(modal).toHaveCount(0);
    expect((await consul.roles()).some((r) => r.ID === id)).toBe(true);
  });

  test('cancelling a new role creates nothing', async ({ page, consul }) => {
    await page.goto('/ui/dc1/acls/roles/create');

    await page.getByRole('textbox', { name: 'Name' }).fill('e2e-cancel-role');
    await page.getByRole('button', { name: 'Cancel' }).click();

    await expect(page).toHaveURL(/\/acls\/roles$/);
    expect((await consul.roles()).some((r) => r.Name === 'e2e-cancel-role')).toBe(false);
  });
});
