/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import { test, expect } from '../../fixtures/consul-scenario.ts';

test.use({ scenario: 'nodes' });

/**
 * Scenario: nodes
 * Route: /ui/settings
 *
 * The Settings page (reached from the header's auth menu) keeps client
 * preferences in local storage. Here that's the Blocking Queries toggle
 * (`[data-test-blocking-queries]`), which turns live updates on or off.
 * Showing the logged-in token there is covered in `login.spec.ts`.
 */
test.describe('Settings', () => {
  test('is reachable from the auth menu and explains that settings live in local storage', async ({ page }) => {
    await page.goto('/ui/dc1/nodes');
    await page.locator('[data-test-auth-menu]').click();
    await page.getByRole('link', { name: 'Settings' }).click();

    await expect(page).toHaveURL(/\/ui\/settings$/);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Settings');
    await expect(page.getByText('These settings are immediately saved to local storage')).toBeVisible();
  });

  test('Blocking Queries is on by default', async ({ page }) => {
    await page.goto('/ui/settings');

    const toggle = page.locator('[data-test-blocking-queries] input[name="client[blocking]"]');
    await expect(toggle).toBeChecked();
    await expect(page.locator('[data-test-blocking-queries]')).toContainText('On');
  });

  // Enterprise UI bug: clicking the toggle throws "VM BUG: Target must be set before
  // attempting to jump" and nothing is saved, with the template, components and
  // DataSink identical to CE. Seen on the Enterprise binary built with its own UI; a
  // dev server with feature cookies doesn't reproduce it. Tagged `@ce` until fixed.
  test('turning Blocking Queries off is saved and survives a reload', { tag: '@ce' }, async ({ page }) => {
    await page.goto('/ui/settings');
    const section = page.locator('[data-test-blocking-queries]');

    // The checkbox is visually hidden behind its On/Off label, which is what a user clicks.
    await section.locator('label').click();
    await expect(section).toContainText('Off');

    await page.reload();

    await expect(section.locator('input[name="client[blocking]"]')).not.toBeChecked();
    expect(await page.evaluate(() => window.localStorage.getItem('consul:client'))).toContain('"blocking":false');
  });
});
