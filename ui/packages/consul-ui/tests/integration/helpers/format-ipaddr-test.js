/**
 * Copyright IBM Corp. 2024, 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import { module, test } from 'qunit';
import { setupRenderingTest } from 'ember-qunit';
import { render } from '@ember/test-helpers';
import { hbs } from 'ember-cli-htmlbars';

module('Integration | Helper | format-ipaddr', function (hooks) {
  setupRenderingTest(hooks);

  test('it renders the given value', async function (assert) {
    this.set('inputValue', '192.168.1.1');

    await render(hbs`<div>{{format-ipaddr this.inputValue}}</div>`);

    assert.dom(this.element).hasText('192.168.1.1');

    // await render(hbs`<div>{{format-ipaddr '2001::85a3::8a2e:370:7334'}}</div>`);
    // assert.dom(this.element).doesNotHaveText('2001::85a3::8a2e:370:7334');
  });

  test('it renders malformed IP addresses as provided', async function (assert) {
    this.set('inputValue', '2001::85a3::8a2e:370:7334');

    await render(hbs`<div>{{format-ipaddr this.inputValue}}</div>`);

    assert.dom(this.element).hasText('2001::85a3::8a2e:370:7334');
  });

  ['srv-app01', 'cafe', 'host.example.com.', 'host_01.corp.example.com'].forEach(
    (address) => {
      test(`it renders unrecognized address ${address} as provided`, async function (assert) {
        this.set('inputValue', address);

        await render(hbs`<div>{{format-ipaddr this.inputValue}}</div>`);

        assert.dom(this.element).hasText(address);
      });
    }
  );

  test('it should return a collapsed IPv6 address', async function (assert) {
    this.set('inputValue', '2001:0db8:0000:0000:0000:ff00:0042:8329');

    await render(hbs`<div>{{format-ipaddr this.inputValue}}</div>`);

    assert.dom(this.element).hasText('[2001:db8::ff00:42:8329]');
  });

  test('it renders valid FQDNs as-is', async function (assert) {
    this.set('inputValue', 'example.com');
    await render(hbs`<div>{{format-ipaddr this.inputValue}}</div>`);
    assert.dom(this.element).hasText('example.com');

    this.set('inputValue', 'sub.domain.example.com');
    await render(hbs`<div>{{format-ipaddr this.inputValue}}</div>`);
    assert.dom(this.element).hasText('sub.domain.example.com');

    this.set('inputValue', 'my-service.local');
    await render(hbs`<div>{{format-ipaddr this.inputValue}}</div>`);
    assert.dom(this.element).hasText('my-service.local');
  });
});
