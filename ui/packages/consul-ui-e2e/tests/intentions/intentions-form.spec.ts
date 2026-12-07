/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/consul-scenario.ts';
import { listSearch, pickDefaultNamespaces, pickService } from './form.ts';

test.use({ scenario: 'intentions' });

/**
 * Scenario: intentions
 * Routes: /ui/dc1/intentions/create, /ui/dc1/intentions/:id
 *
 * The create/edit form's cases from the legacy suite: required fields, the
 * Deny action, a description, wildcard source and destination, cancelling, and
 * switching Allow <-> Deny. Every intention a test makes uses a `form-` name
 * and is removed in `afterEach`, so the seeded rows the list spec counts stay
 * exact.
 */
// The list keeps its search filter in the query string when you come back to it.
const LIST = /\/ui\/dc1\/intentions(\?.*)?$/;
const SOURCE = 'form-source';
const DESTINATIONS = ['form-deny', 'form-wild-source', 'form-cancel', 'form-allow-to-deny', 'form-deny-to-allow', 'form-keep'];

function rowFor(page: Page, destination: string) {
  return page.getByRole('row').filter({ has: page.locator(`[data-test-intention-destination="${destination}"]`) });
}

async function openFromList(page: Page, destination: string) {
  await page.goto('/ui/dc1/intentions');
  await listSearch(page).fill(destination);
  await listSearch(page).press('Enter');
  await rowFor(page, destination).locator('[data-test-intention-source]').click();
  await expect(page).toHaveURL(/\/ui\/dc1\/intentions\/.+/);
}

test.describe('Intentions form', () => {
  test.afterEach(async ({ consul }) => {
    for (const destination of DESTINATIONS) {
      for (const source of [SOURCE, '*']) {
        await consul.deleteIntention({ SourceName: source, DestinationName: destination });
      }
    }
    await consul.deleteIntention({ SourceName: SOURCE, DestinationName: '*' });
  });

  test('starts with All Services as both source and destination', async ({ page }) => {
    await page.goto('/ui/dc1/intentions/create');

    // A new intention defaults both sides to the wildcard, so the form is
    // submittable as is; choosing a service narrows either side.
    await expect(page.locator('[data-test-source-element]')).toContainText('All Services');
    await expect(page.locator('[data-test-destination-element]')).toContainText('All Services');
    await expect(page.getByRole('button', { name: 'Save' })).toBeEnabled();
    await expect(page.getByRole('button', { name: 'Cancel' })).toBeVisible();
  });

  test('creates a Deny intention with a description', async ({ page, consul }) => {
    const destination = 'form-deny';
    await page.goto('/ui/dc1/intentions/create');

    await pickService(page, '[data-test-source-element]', SOURCE, { create: true });
    await pickService(page, '[data-test-destination-element]', destination, { create: true });
    await pickDefaultNamespaces(page);
    await page.getByRole('textbox', { name: 'Description' }).fill('Blocks the form source');
    await page.getByRole('radio', { name: /Deny/ }).click();
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(LIST);
    await expect(rowFor(page, destination).locator('[data-test-intention-action="deny"]')).toBeVisible();
    const created = (await consul.intentions()).find((i) => i.DestinationName === destination);
    expect(created?.Action).toBe('deny');
    expect(created?.Description).toBe('Blocks the form source');
  });

  test('creates an intention from all services to one destination', async ({ page, consul }) => {
    const destination = 'form-wild-source';
    await page.goto('/ui/dc1/intentions/create');

    // Source is left at its All Services default.
    await pickService(page, '[data-test-destination-element]', destination, { create: true });
    await pickDefaultNamespaces(page);
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(LIST);
    const created = (await consul.intentions()).find((i) => i.DestinationName === destination);
    expect(created?.SourceName).toBe('*');
  });

  test('creates an intention from one source to all services', async ({ page, consul }) => {
    await page.goto('/ui/dc1/intentions/create');

    // Destination is left at its All Services default.
    await pickService(page, '[data-test-source-element]', SOURCE, { create: true });
    await pickDefaultNamespaces(page);
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(LIST);
    const created = (await consul.intentions()).find((i) => i.SourceName === SOURCE && i.DestinationName === '*');
    expect(created).toBeTruthy();
  });

  test('cancelling a new intention creates nothing', async ({ page, consul }) => {
    const destination = 'form-cancel';
    await page.goto('/ui/dc1/intentions/create');

    await pickService(page, '[data-test-source-element]', SOURCE, { create: true });
    await pickService(page, '[data-test-destination-element]', destination, { create: true });
    await page.getByRole('button', { name: 'Cancel' }).click();

    await expect(page).toHaveURL(LIST);
    expect((await consul.intentions()).some((i) => i.DestinationName === destination)).toBe(false);
  });

  test('edits an Allow intention to Deny', async ({ page, consul }) => {
    const destination = 'form-allow-to-deny';
    await consul.registerIntention({ SourceName: SOURCE, DestinationName: destination, Action: 'allow' });
    await openFromList(page, destination);

    await page.getByRole('radio', { name: /Deny/ }).click();
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(LIST);
    await expect(rowFor(page, destination).locator('[data-test-intention-action="deny"]')).toBeVisible();
    expect((await consul.intentions()).find((i) => i.DestinationName === destination)?.Action).toBe('deny');
  });

  test('edits a Deny intention to Allow', async ({ page, consul }) => {
    const destination = 'form-deny-to-allow';
    await consul.registerIntention({ SourceName: SOURCE, DestinationName: destination, Action: 'deny' });
    await openFromList(page, destination);

    await page.getByRole('radio', { name: /Allow/ }).first().click();
    await page.getByRole('button', { name: 'Save' }).click();

    await expect(page).toHaveURL(LIST);
    await expect(rowFor(page, destination).locator('[data-test-intention-action="allow"]')).toBeVisible();
    expect((await consul.intentions()).find((i) => i.DestinationName === destination)?.Action).toBe('allow');
  });

  test('cancelling an edit leaves the intention unchanged', async ({ page, consul }) => {
    const destination = 'form-keep';
    await consul.registerIntention({ SourceName: SOURCE, DestinationName: destination, Action: 'allow' });
    await openFromList(page, destination);

    await page.getByRole('radio', { name: /Deny/ }).click();
    await page.getByRole('button', { name: 'Cancel' }).click();

    await expect(page).toHaveURL(LIST);
    expect((await consul.intentions()).find((i) => i.DestinationName === destination)?.Action).toBe('allow');
  });
});
