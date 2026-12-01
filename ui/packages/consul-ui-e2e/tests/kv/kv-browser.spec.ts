/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import { test, expect } from '../../fixtures/consul-scenario.ts';
import { expandFolders, kvName, kvRow, plainValueEditor } from './form.ts';

test.use({ scenario: 'kv' });

/**
 * Scenario: kv
 * Routes: /ui/dc1/kv, /ui/dc1/kv/:key/edit
 *
 * Read-only checks against the seeded tree (see `scenarios/kv/README.md`):
 * 3 top-level keys, 5 top-level folders, nesting up to 4 levels under `app/`,
 * a 15-level `deep/` chain and an explicitly empty `archive/2023/`.
 */
const ROOT_KEYS = ['readme', 'maintenance-mode', 'build-number'];
const ROOT_FOLDERS = [
  'config/',
  'app/',
  'archive/',
  'deep/',
  'a-folder-with-a-deliberately-long-name-that-overflows-the-key-value-browser-tree-column/',
];

test.describe('Key/Value browser', () => {
  test('the root lists the 3 top-level keys and 5 folders', async ({ page }) => {
    await page.goto('/ui/dc1/kv');

    await expect(page.locator('[data-test-kv]')).toHaveCount(8);
    for (const key of ROOT_KEYS) {
      await expect(kvName(page, key)).toHaveRole('link');
    }
    for (const folder of ROOT_FOLDERS) {
      await expect(kvName(page, folder)).toHaveRole('button');
    }
  });

  test('a folder expands and collapses inline without navigating', async ({ page }) => {
    await page.goto('/ui/dc1/kv');

    await expandFolders(page, ['config/']);
    await expect(page).toHaveURL(/\/ui\/dc1\/kv\/?$/);
    await expect(kvName(page, 'config/timeout')).toHaveText('timeout');
    await expect(kvName(page, 'config/retries')).toHaveText('retries');

    await kvRow(page, 'config/').locator('[data-test-kv-toggle]').click();
    await expect(kvName(page, 'config/timeout')).toHaveCount(0);
  });

  test('a key 4 folders deep opens its edit page with the seeded value', async ({ page }) => {
    await page.goto('/ui/dc1/kv');

    await expandFolders(page, ['app/', 'app/services/', 'app/services/billing/', 'app/services/billing/flags/']);
    await kvName(page, 'app/services/billing/flags/dark-launch').click();

    await expect(page).toHaveURL(/\/ui\/dc1\/kv\/app\/services\/billing\/flags\/dark-launch\/edit$/);
    await expect(page.locator('[data-test-kv-key="app/services/billing/flags/dark-launch"]')).toHaveText('dark-launch');
    await expect(await plainValueEditor(page)).toHaveValue('true');
  });

  test('the explicitly empty folder lists nothing under it', async ({ page }) => {
    await page.goto('/ui/dc1/kv');

    await expandFolders(page, ['archive/']);
    await expect(kvName(page, 'archive/2023/')).toHaveRole('button');
    await expandFolders(page, ['archive/2023/']);
    await expect(page.locator('[data-test-kv^="archive/2023/"]')).toHaveCount(1);
  });

  test('the 15-level chain expands down to its deepest key', async ({ page }) => {
    await page.goto('/ui/dc1/kv');

    const folders: string[] = [];
    let prefix = '';
    for (const segment of ['deep', ...Array.from({ length: 14 }, (_, i) => `level-${String(i + 2).padStart(2, '0')}`)]) {
      prefix += `${segment}/`;
      folders.push(prefix);
    }
    await expandFolders(page, folders);

    await expect(kvName(page, `${prefix}deepest-key`)).toBeVisible();
    // Mixed levels hold a key next to their child folder.
    await expect(kvName(page, 'deep/depth')).toBeVisible();
  });

  test('a top-level key shows its value on the edit page', async ({ page }) => {
    await page.goto('/ui/dc1/kv/readme/edit');

    await expect(await plainValueEditor(page)).toHaveValue(
      'Sample KV data seeded by the kv scenario for the Key/Value browser UI.',
    );
  });
});
