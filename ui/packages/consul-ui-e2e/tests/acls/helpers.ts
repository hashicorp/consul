/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import type { Page } from '@playwright/test';
import type { ConsulClient } from '../../lib/consul-client.ts';
import { loginAs, test } from '../../fixtures/consul-scenario.ts';
import { MANAGEMENT_TOKEN } from '../../scenarios/acl/seed.ts';

/**
 * Shared helpers for the ACL specs (scenario `acl`).
 *
 * Every ACL page needs a token, so specs log the browser in before the first
 * `goto` (`loginAs` writes consul-ui's login state to localStorage) and give the
 * `consul` fixture the same token for API checks and cleanup.
 *
 * Everything a spec creates is named with the `e2e-` prefix, which `cleanup`
 * removes, so the seeded entries other specs list stay exact.
 */
export const CREATED_PREFIX = 'e2e-';

/**
 * Log the browser in as `secretId`. The Ember dev server (`UI_SOURCE=ember`)
 * starts with ACL features switched off, which hides every create, edit and
 * delete control; a UI built into the binary gets the flag from the agent. The
 * cookie is the dev server's override, so both modes see the same UI.
 */
export async function loginAsToken(page: Page, consul: ConsulClient, secretId: string) {
  const baseURL = test.info().project.use.baseURL;
  if (baseURL) await page.context().addCookies([{ name: 'CONSUL_ACLS_ENABLE', value: '1', url: baseURL }]);
  await loginAs(page, consul, secretId);
}

export async function loginAsManagement(page: Page, consul: ConsulClient) {
  consul.useToken(MANAGEMENT_TOKEN);
  await loginAsToken(page, consul, MANAGEMENT_TOKEN);
}

/** Remove the tokens, roles and policies a spec created (tokens first: they reference the rest). */
export async function cleanup(consul: ConsulClient) {
  consul.useToken(MANAGEMENT_TOKEN);
  for (const token of await consul.tokens()) {
    if (String(token.Description ?? '').startsWith(CREATED_PREFIX)) await consul.deleteToken(token.AccessorID as string);
  }
  for (const role of await consul.roles()) {
    if (String(role.Name).startsWith(CREATED_PREFIX)) await consul.deleteRole(role.ID as string);
  }
  for (const policy of await consul.policies()) {
    if (String(policy.Name).startsWith(CREATED_PREFIX)) await consul.deletePolicy(policy.ID as string);
  }
}

/** A table row holding `text` (a token description, policy name, ...). */
export function rowWith(page: Page, text: string) {
  return page.getByRole('row').filter({ hasText: text });
}

/** Open a row's actions menu and return the item with the given test hook. */
export async function rowAction(page: Page, text: string, hook: 'edit' | 'delete' | 'use' | 'clone') {
  const row = rowWith(page, text);
  await row.locator('[data-test-actions-menu]').click();
  return row.locator(`[data-test-${hook}]`);
}
