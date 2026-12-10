/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import type { Page } from '@playwright/test';

/**
 * Shared locators for the services specs (scenario `services`).
 *
 * `Consul::Service::Table` renders one `<tr data-test-tabular-row>` per service,
 * with the name as `[data-test-service-name]`; the service instance table does
 * the same per instance, with the instance ID as the name.
 */
export function serviceRow(page: Page, name: string) {
  return page.getByRole('row').filter({ has: page.locator('[data-test-service-name]', { hasText: new RegExp(`^\\s*${name}\\s*$`) }) });
}

/** One tab link on a service or instance page: `[data-test-tab="tab_<slug>"]`. */
export function tab(page: Page, slug: string) {
  return page.locator(`[data-test-tab="tab_${slug}"]`);
}
