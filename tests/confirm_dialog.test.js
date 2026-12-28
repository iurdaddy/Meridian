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
test('confirmDialog is lightweight (no blur/animation) with danger variant', () => {
  const css = fs.readFileSync(path.join(ROOT, 'web/static/css/style.css'), 'utf8');
  const block = css.slice(css.indexOf('.confirm-dialog {'));
  assert.doesNotMatch(css, /backdrop-filter/);
  assert.match(block, /animation: none/);
  const toast = fs.readFileSync(path.join(ROOT, 'web/static/js/toast.js'), 'utf8');
  assert.match(toast, /window\.confirmDialog/);
  assert.match(toast, /danger-filled/);
  assert.match(toast, /role', 'alertdialog'/);
});

test('no blur compositing anywhere and light scroll lock (iPhone freeze)', () => {
  const css = fs.readFileSync(path.join(ROOT, 'web/static/css/style.css'), 'utf8');
  assert.doesNotMatch(css, /backdrop-filter|--glass-blur/);
  assert.match(css, /--glass-surface: rgba\(24, 28, 36, 0\.97\)/);
  const bodyLock = css.slice(css.indexOf('body.modal-open'), css.indexOf('/* Light lock'));
  assert.doesNotMatch(bodyLock, /position:\s*fixed/);
  const modal = css.slice(css.indexOf('.modal {'), css.indexOf('.modal-header {'));
  assert.match(modal, /animation: none/);
  assert.match(modal, /pointer-events: auto/);
  const app = fs.readFileSync(path.join(ROOT, 'web/static/js/app.js'), 'utf8');
  assert.doesNotMatch(app, /body\.style\.top = `-/);
  assert.match(app, /classList\.remove\('modal-open'\)/);
});

test('confirmDialog .97: screen-centered on mobile with detail card', () => {
  const css = fs.readFileSync(path.join(ROOT, 'web/static/css/style.css'), 'utf8');
  assert.match(css, /\.confirm-dialog-overlay \{ padding: 24px; align-items: center; \}/);
  assert.doesNotMatch(css, /\.confirm-dialog-overlay \{[^}]*align-items: flex-end/);
  assert.match(css, /\.confirm-dialog-detail-flow/);
  const toast = fs.readFileSync(path.join(ROOT, 'web/static/js/toast.js'), 'utf8');
  assert.match(toast, /opts\.detail/);
  assert.match(toast, /confirm-dialog-detail-arrow/);
  const settings = fs.readFileSync(path.join(ROOT, 'web/static/js/pages/global-settings.js'), 'utf8');
  assert.match(settings, /centered: true, detail: \{ caption: site\.site_name, from: labelOf\(previous\), to: labelOf\(value\) \}/);
  assert.match(settings, /confirmText: '确认切换'/);
});
