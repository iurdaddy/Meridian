'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const ROOT = path.join(__dirname, '..');
function walk(dir) {
  return fs.readdirSync(dir, { withFileTypes: true }).flatMap(e =>
    e.isDirectory() ? walk(path.join(dir, e.name)) : [path.join(dir, e.name)]);
}
test('no native confirm/alert/prompt dialogs remain in panel JS', () => {
  for (const file of walk(path.join(ROOT, 'web/static/js')).filter(f => f.endsWith('.js'))) {
    const src = fs.readFileSync(file, 'utf8').replace(/\/\/.*$/gm, '');
    assert.doesNotMatch(src, /\b(?:window\.)?(?:confirm|alert|prompt)\s*\(/, path.relative(ROOT, file));
  }
});
test('confirmDialog is lightweight (no backdrop-filter/animation) with danger variant', () => {
  const css = fs.readFileSync(path.join(ROOT, 'web/static/css/style.css'), 'utf8');
  const block = css.slice(css.indexOf('.confirm-dialog {'));
  assert.match(block, /backdrop-filter: none/);
  assert.match(block, /animation: none/);
  const toast = fs.readFileSync(path.join(ROOT, 'web/static/js/toast.js'), 'utf8');
  assert.match(toast, /window\.confirmDialog/);
  assert.match(toast, /danger-filled/);
  assert.match(toast, /role', 'alertdialog'/);
});
