/**
 * Copyright IBM Corp. 2026
 * SPDX-License-Identifier: BUSL-1.1
 */

import ConsulKvFormComponent, { LANGUAGES } from 'consul-ui/components/consul/kv/form/index';
import { setupTest } from 'ember-qunit';
import { module, test } from 'qunit';

module('Unit | Component | consul/kv/form', function (hooks) {
  setupTest(hooks);

  test('the language selector lists supported formats in order', function (assert) {
    assert.deepEqual(
      LANGUAGES.map((language) => language.value),
      ['json', 'hcl', 'yaml', 'toml']
    );
  });

  test('the editor defaults to YAML', function (assert) {
    const component = new ConsulKvFormComponent(this.owner, {});
    assert.strictEqual(component.language, 'yaml');
    assert.strictEqual(component.editorLanguage, 'yaml');
    assert.strictEqual(component.editorExtensions, undefined);
    assert.strictEqual(component.codeBlockLanguage, 'yaml');
  });

  test('TOML uses the CodeMirror legacy mode extension', function (assert) {
    const component = new ConsulKvFormComponent(this.owner, {});
    component.language = 'toml';

    assert.strictEqual(component.editorLanguage, undefined);
    assert.strictEqual(component.editorExtensions.length, 1);
    assert.strictEqual(component.codeBlockLanguage, 'bash');
  });

  test('built-in languages do not retain the TOML extension', function (assert) {
    const component = new ConsulKvFormComponent(this.owner, {});
    component.language = 'toml';
    component.language = 'json';

    assert.strictEqual(component.editorLanguage, 'json');
    assert.strictEqual(component.editorExtensions, undefined);
    assert.strictEqual(component.codeBlockLanguage, 'json');
  });
});
