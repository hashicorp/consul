/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import { test, expect } from '../../fixtures/consul-scenario.ts';
import { tab } from './helpers.ts';

test.use({ scenario: 'services' });

/**
 * Scenario: services
 * Routes: /ui/dc1/services/:name/instances/:node/:id/{health-checks,metadata}
 *
 * An instance page has Health checks, Upstreams, Exposed paths and a
 * "Tags & metadata" tab. Each seeded instance has a TTL service check, a TTL
 * check on its proxy and the node's serf check; `cache`'s service check is
 * critical. Metadata comes from the instance's `Meta` and tags from its `Tags`.
 */
const API_1 = '/ui/dc1/services/api/instances/node-primary/api-1';
const CACHE = '/ui/dc1/services/cache/instances/node-primary/cache';

function check(page: import('@playwright/test').Page, name: string) {
  return page.locator('li, [role="listitem"]').filter({ hasText: name }).filter({ has: page.locator('[data-test-health-check-status]') }).last();
}

test.describe('Instance health checks', () => {
  test('lists the service, proxy and node checks with their status', async ({ page }) => {
    await page.goto(`${API_1}/health-checks`);

    await expect(page.locator('[data-test-health-check-status]')).toHaveCount(3);
    for (const name of ['Serf Health Status', 'api health', 'api proxy']) {
      await expect(check(page, name).locator('[data-test-health-check-status]')).toHaveAttribute(
        'data-test-health-check-status',
        'passing',
      );
    }
  });

  test('a critical check shows as critical', async ({ page }) => {
    await page.goto(`${CACHE}/health-checks`);

    await expect(check(page, 'cache health').locator('[data-test-health-check-status]')).toHaveAttribute(
      'data-test-health-check-status',
      'critical',
    );
  });
});

test.describe('Instance tags and metadata', () => {
  test('lists the instance tags and its Meta key and values', async ({ page }) => {
    await page.goto(`${API_1}/health-checks`);
    await tab(page, 'tags-&-metadata').click();

    await expect(page).toHaveURL(/\/api-1\/metadata$/);
    const tags = page.locator('[data-test-tags]');
    await expect(tags).toContainText('v1');
    await expect(tags).toContainText('internal');
    await expect(tags).not.toContainText('canary');

    await expect(page.locator('[data-test-metadata-key]')).toHaveText(['owner', 'version']);
    await expect(page.locator('[data-test-metadata-value]')).toHaveText(['api-team', 'v1']);
  });

  test('the second instance has its own tags and version', async ({ page }) => {
    await page.goto('/ui/dc1/services/api/instances/node-primary/api-2/health-checks');
    await tab(page, 'tags-&-metadata').click();

    await expect(page.locator('[data-test-tags]')).toContainText('canary');
    await expect(page.locator('[data-test-metadata-value]')).toHaveText(['api-team', 'v2']);
  });
});
