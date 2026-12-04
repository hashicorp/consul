/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import type { Page } from '@playwright/test';
import { expect } from '../../fixtures/consul-scenario.ts';

/**
 * Shared helpers for the Key/Value specs.
 *
 * `Consul::Kv::List` renders one `[data-test-kv="<full key>"]` per row: a
 * `<button>` for a folder (it expands inline, no navigation) and an `<a>` to
 * the edit page for a key. Each row's actions menu is `[data-test-actions-menu]`.
 */

export function kvName(page: Page, key: string) {
  return page.locator(`[data-test-kv="${key}"]`);
}

export function kvRow(page: Page, key: string) {
  return page.getByRole('row').filter({ has: kvName(page, key) });
}

/** Expand each folder in turn; children only exist in the DOM once their parent is open. */
export async function expandFolders(page: Page, folders: string[]) {
  for (const folder of folders) {
    await kvName(page, folder).click();
    await expect(kvRow(page, folder).locator('[data-test-kv-toggle]')).toHaveAttribute('aria-expanded', 'true');
  }
}

/**
 * The form opens in "Code" mode (a CodeMirror editor). Switching it off gives a
 * plain textarea, which takes `fill()` and exposes its value for assertions.
 */
export async function plainValueEditor(page: Page) {
  const code = page.getByRole('switch', { name: 'Code' });
  if (await code.isChecked()) await code.click();
  await expect(code).not.toBeChecked();
  return page.getByRole('textbox', { name: 'Value', exact: true });
}

export function keyInput(page: Page) {
  return page.getByRole('textbox', { name: 'Key or Folder' });
}
