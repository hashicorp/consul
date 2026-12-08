/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import { module, test } from 'qunit';
import { setupRenderingTest } from 'ember-qunit';
import { render, focus, settled, waitUntil } from '@ember/test-helpers';
import { run } from '@ember/runloop';
import hbs from 'htmlbars-inline-precompile';

module('Integration | Component | consul/service-tag-tooltip', function (hooks) {
  setupRenderingTest(hooks);

  hooks.beforeEach(function () {
    this.owner.register('helper:href-to', () => '#');
  });

  test('Consul::Service::Table renders tag tooltip only for tagged rows', async function (assert) {
    this.set('items', [
      { Name: 'web', InstanceCount: 1, MeshStatus: 'passing', Tags: ['v1', 'canary'] },
      { Name: 'db', InstanceCount: 1, MeshStatus: 'passing', Tags: [] },
    ]);

    await render(hbs`<Consul::Service::Table @items={{this.items}} />`);

    assert.dom('[data-test-service-tags]').exists({ count: 1 });
    await focus('[data-test-service-tags]');
    await waitUntil(() =>
      document.body.querySelector('.tippy-box')?.textContent?.includes('Tags:')
    );
    assert.strictEqual(
      document.body.querySelector('.tippy-box').textContent.trim(),
      'Tags: v1, canary'
    );
  });

  test('Consul::ServiceInstance::Table renders tag tooltip only for tagged rows', async function (assert) {
    this.set('items', [
      {
        Checks: [],
        Node: { Node: 'node-1', Address: '10.0.0.1', Meta: {} },
        Service: { ID: 'web-1', Service: 'web', Port: 8080, Address: '', Tags: ['v1', 'blue'] },
      },
      {
        Checks: [],
        Node: { Node: 'node-2', Address: '10.0.0.2', Meta: {} },
        Service: { ID: 'web-2', Service: 'web', Port: 8080, Address: '', Tags: [] },
      },
    ]);

    await render(
      hbs`<Consul::ServiceInstance::Table @items={{this.items}} @routeName="dc.services.show.instances" />`
    );

    assert.dom('[data-test-service-tags]').exists({ count: 1 });
    await focus('[data-test-service-tags]');
    await waitUntil(() =>
      document.body.querySelector('.tippy-box')?.textContent?.includes('Tags:')
    );
    assert.strictEqual(
      document.body.querySelector('.tippy-box').textContent.trim(),
      'Tags: v1, blue'
    );
  });

  test('Consul::Upstream::Table renders tag tooltip only for tagged rows', async function (assert) {
    this.set('items', [
      {
        Name: 'payments',
        InstanceCount: 1,
        MeshStatus: 'passing',
        Tags: ['pci', 'v2'],
        GatewayConfig: { Addresses: [] },
      },
      {
        Name: 'ledger',
        InstanceCount: 1,
        MeshStatus: 'passing',
        Tags: [],
        GatewayConfig: { Addresses: [] },
      },
    ]);

    await render(hbs`<Consul::Upstream::Table @items={{this.items}} />`);

    assert.dom('[data-test-service-tags]').exists({ count: 1 });
    await focus('[data-test-service-tags]');
    await waitUntil(() =>
      document.body.querySelector('.tippy-box')?.textContent?.includes('Tags:')
    );
    assert.strictEqual(
      document.body.querySelector('.tippy-box').textContent.trim(),
      'Tags: pci, v2'
    );
  });

  test('tagged rows across all 3 tables unmount cleanly before deferred next-tick callbacks run', async function (assert) {
    this.set('services', []);
    this.set('instances', []);
    this.set('upstreams', []);

    await render(hbs`
      <Consul::Service::Table @items={{this.services}} />
      <Consul::ServiceInstance::Table @items={{this.instances}} @routeName="dc.services.show.instances" />
      <Consul::Upstream::Table @items={{this.upstreams}} />
    `);

    run(() => {
      this.set('services', [
        { Name: 'api', InstanceCount: 1, MeshStatus: 'passing', Tags: ['internal'] },
      ]);
      this.set('instances', [
        {
          Checks: [],
          Node: { Node: 'node-1', Address: '10.0.0.1', Meta: {} },
          Service: { ID: 'api-1', Service: 'api', Port: 8080, Address: '', Tags: ['internal'] },
        },
      ]);
      this.set('upstreams', [
        {
          Name: 'payments',
          InstanceCount: 1,
          MeshStatus: 'passing',
          Tags: ['pci'],
          GatewayConfig: { Addresses: [] },
        },
      ]);
    });
    run(() => {
      this.set('services', []);
      this.set('instances', []);
      this.set('upstreams', []);
    });
    await settled();

    assert.dom('[data-test-service-tags]').doesNotExist();
  });
});
