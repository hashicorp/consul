/**
 * Copyright IBM Corp. 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import ConsulKvFormComponent, { LANGUAGES } from 'consul-ui/components/consul/kv/form/index';
import { setupTest } from 'ember-qunit';
import { module, test } from 'qunit';

module('Unit | Component | consul/kv/form', function (hooks) {
  setupTest(hooks);

  test('LANGUAGES lists JSON, HCL, YAML and TOML, with TOML last', function (assert) {
    assert.deepEqual(
      LANGUAGES.map((lang) => lang.value),
      ['json', 'hcl', 'yaml', 'toml']
    );
    assert.deepEqual(
      LANGUAGES.map((lang) => lang.label),
      ['JSON', 'HCL', 'YAML', 'TOML']
    );
  });

  test('the editor defaults to YAML', function (assert) {
    const component = new ConsulKvFormComponent(this.owner, {});
    assert.strictEqual(component.language, 'yaml');
    assert.strictEqual(component.editorLanguage, 'yaml');
    assert.strictEqual(component.editorExtensions, undefined);
    assert.strictEqual(component.codeBlockLanguage, 'yaml');
  });

  test('TOML uses a custom editor extension instead of a built-in language', function (assert) {
    const component = new ConsulKvFormComponent(this.owner, {});
    component.language = 'toml';
    assert.strictEqual(component.editorLanguage, undefined);
    assert.strictEqual(component.editorExtensions.length, 1);
    component.language = 'json';
    assert.strictEqual(component.editorLanguage, 'json');
    assert.strictEqual(component.editorExtensions, undefined);
  });

  test('the read-only view falls back to bash for TOML', function (assert) {
    const component = new ConsulKvFormComponent(this.owner, {});
    component.language = 'toml';
    assert.strictEqual(component.codeBlockLanguage, 'bash');
    component.language = 'hcl';
    assert.strictEqual(component.codeBlockLanguage, 'hcl');
  });
});
