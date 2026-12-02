/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import { test, expect } from '../../fixtures/consul-scenario.ts';
import { expandFolders, keyInput, kvName, kvRow, plainValueEditor } from './form.ts';

test.use({ scenario: 'kv' });

/**
 * Scenario: kv
 * Routes: /ui/dc1/kv/create, /ui/dc1/kv/:folder/create, /ui/dc1/kv/:key/edit
 *
 * Create, edit and delete through the UI, checked against the KV API. Every
 * key a test writes lives under a top-level `e2e-*` name that `afterEach`
 * removes, so the seeded tree `kv-browser.spec.ts` counts stays exact.
 */
const CREATED = ['e2e-key', 'e2e-empty', 'e2e-json', 'e2e-folder/', 'e2e-parent/', 'e2e-edit', 'e2e-delete', 'e2e-cancel'];

test.describe('Key/Value create / edit / delete', () => {
  test.afterEach(async ({ consul }) => {
    for (const key of CREATED) {
      await consul.deleteKV(key, { recurse: true });
    }
  });

  test('Save stays disabled until a key name is entered', async ({ page }) => {
    await page.goto('/ui/dc1/kv/create');

    const save = page.getByRole('button', { name: 'Save' });
    await expect(save).toBeDisabled();
    await keyInput(page).fill('e2e-key');
    await expect(save).toBeEnabled();
  });

  test('creates a key with a value', async ({ page, consul }) => {
    await page.goto('/ui/dc1/kv');
    await page.locator('[data-test-create]').click();
    await expect(page).toHaveURL(/\/ui\/dc1\/kv\/create$/);

    await keyInput(page).fill('e2e-key');
    await (await plainValueEditor(page)).fill('hello');
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(/\/ui\/dc1\/kv\/?$/);
    await expect(page.getByText('Your item has been saved successfully')).toBeVisible();
    await expect(kvName(page, 'e2e-key')).toBeVisible();
    expect(await consul.kvValue('e2e-key')).toBe('hello');
  });

  test('creates a key with an empty value', async ({ page, consul }) => {
    await page.goto('/ui/dc1/kv/create');

    await keyInput(page).fill('e2e-empty');
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(kvName(page, 'e2e-empty')).toBeVisible();
    expect(await consul.kvValue('e2e-empty')).toBeNull();
  });

  test('stores a multi-line JSON value verbatim', async ({ page, consul }) => {
    const value = JSON.stringify({ name: 'test', value: 123, enabled: true }, null, 2);
    await page.goto('/ui/dc1/kv/create');

    await keyInput(page).fill('e2e-json');
    await (await plainValueEditor(page)).fill(value);
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(kvName(page, 'e2e-json')).toBeVisible();
    expect(await consul.kvValue('e2e-json')).toBe(value);
  });

  test('a name ending in / creates a folder, and its menu creates a key inside it', async ({ page, consul }) => {
    await page.goto('/ui/dc1/kv/create');
    await keyInput(page).fill('e2e-folder/');
    // A folder has no value of its own, so the value editor goes away.
    await expect(page.getByRole('switch', { name: 'Code' })).toHaveCount(0);
    await page.getByRole('button', { name: 'Save' }).click();
    await expect(kvName(page, 'e2e-folder/')).toHaveRole('button');

    await kvRow(page, 'e2e-folder/').locator('[data-test-actions-menu]').click();
    await page.locator('[data-test-create-in-folder]').click();
    // The folder key keeps its trailing slash, so the route renders `e2e-folder//create`.
    await expect(page).toHaveURL(/\/ui\/dc1\/kv\/e2e-folder\/+create$/);

    await keyInput(page).fill('inside');
    await (await plainValueEditor(page)).fill('nested');
    await page.getByRole('button', { name: 'Save' }).click();

    await expect.poll(() => consul.kvValue('e2e-folder/inside')).toBe('nested');
  });

  test('a key name with slashes creates its parent folders', async ({ page, consul }) => {
    await page.goto('/ui/dc1/kv/create');

    await keyInput(page).fill('e2e-parent/child/leaf');
    await (await plainValueEditor(page)).fill('deep');
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(/\/ui\/dc1\/kv\/?$/);
    await expandFolders(page, ['e2e-parent/', 'e2e-parent/child/']);
    await expect(kvName(page, 'e2e-parent/child/leaf')).toBeVisible();
    expect(await consul.kvValue('e2e-parent/child/leaf')).toBe('deep');
  });

  test('edits an existing key', async ({ page, consul }) => {
    await consul.putKV('e2e-edit', 'before');
    await page.goto('/ui/dc1/kv/e2e-edit/edit');

    const value = await plainValueEditor(page);
    await expect(value).toHaveValue('before');
    await value.fill('after');
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(/\/ui\/dc1\/kv\/?$/);
    await expect.poll(() => consul.kvValue('e2e-edit')).toBe('after');
  });

  test('deletes a key from its edit page', async ({ page, consul }) => {
    await consul.putKV('e2e-delete', 'bye');
    await page.goto('/ui/dc1/kv/e2e-delete/edit');

    await page.locator('[data-test-delete]').click();
    await page.locator('[data-test-id="confirm-action"]').click();

    await expect(page).toHaveURL(/\/ui\/dc1\/kv\/?$/);
    await expect(kvName(page, 'e2e-delete')).toHaveCount(0);
    expect(await consul.kvValue('e2e-delete')).toBeUndefined();
  });

  test('deletes a folder and everything under it from the list', async ({ page, consul }) => {
    await consul.putKV('e2e-folder/a', '1');
    await consul.putKV('e2e-folder/sub/b', '2');
    await page.goto('/ui/dc1/kv');

    await kvRow(page, 'e2e-folder/').locator('[data-test-actions-menu]').click();
    await kvRow(page, 'e2e-folder/').locator('[data-test-delete]').click();
    await expect(page.getByText('Delete this folder?')).toBeVisible();
    await page.locator('[data-test-id="confirm-action"]').click();

    await expect(kvName(page, 'e2e-folder/')).toHaveCount(0);
    await expect.poll(async () => (await consul.kv()).filter((e) => e.Key.startsWith('e2e-folder/')).length).toBe(0);
  });

  test('cancelling a new key creates nothing', async ({ page, consul }) => {
    await page.goto('/ui/dc1/kv/create');

    await keyInput(page).fill('e2e-cancel');
    await page.getByRole('button', { name: 'Cancel' }).click();

    await expect(page).toHaveURL(/\/ui\/dc1\/kv\/?$/);
    expect(await consul.kvValue('e2e-cancel')).toBeUndefined();
  });
});
