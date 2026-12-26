'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

test('every global settings section renderer is defined', () => {
  const source = fs.readFileSync(
    path.join(__dirname, '..', 'web/static/js/pages/global-settings.js'),
    'utf8',
  );
  for (const renderer of [
    'renderSystemUIForm',
    'renderDomainBindingForm',
    'renderAccessControlForm',
    'renderLogSettingsForm',
    'renderUpdateSettings',
  ]) {
    assert.match(source, new RegExp(`function ${renderer}\\(`), `${renderer} must be defined`);
  }
});
