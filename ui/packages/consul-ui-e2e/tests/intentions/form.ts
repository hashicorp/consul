/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import type { Page } from '@playwright/test';
import { isEnterprise } from '../../fixtures/consul-scenario.ts';

/**
 * Pick `name` in the Source/Destination SuperSelectWithCreate at `wrapper`
 * (`[data-test-source-element]` / `[data-test-destination-element]`).
 *
 * The trigger and its search input are both `role="combobox"` once expanded,
 * and the page also has a real `<input>` (Description) that also satisfies
 * `getByRole('textbox')` — so `.last()` on the scoped combobox pair is what
 * actually reaches the search box, not a bare `getByRole('textbox')`.
 */
export async function pickService(page: Page, wrapper: string, name: string, { create = false } = {}) {
  const el = page.locator(wrapper);
  await el.getByRole('combobox').click();
  await el.getByRole('combobox').last().fill(name);
  if (create) {
    await page.getByText(`Use a Consul Service called '${name}'`).click();
  } else {
    await page.getByRole('option', { name, exact: true }).click();
  }
}

/**
 * On Enterprise a new intention's Source/Destination namespaces default to
 * `*` (All Namespaces), and Consul rejects a named service under a wildcard
 * namespace. Pick `default` for both, as a user would. No-op on CE.
 */
export async function pickDefaultNamespaces(page: Page) {
  if (!isEnterprise()) return;
  for (const side of ['Source', 'Destination']) {
    await page.getByRole('combobox', { name: `${side} namespace` }).click();
    await page.getByRole('option', { name: 'default', exact: true }).click();
  }
}

/** The intentions list's own search box (Enterprise adds namespace/partition pickers with search inputs). */
export function listSearch(page: Page) {
  return page.getByRole('searchbox', { name: 'Search', exact: true });
}
