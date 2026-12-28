const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const css = fs.readFileSync(path.join(__dirname, '..', 'web/static/css/style.css'), 'utf8');
const js = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/pages/global-settings.js'), 'utf8');

test('egress header plan B: sub-tabs only, notes in expandable footer', () => {
  assert.doesNotMatch(js, /<h2>出口线路<\/h2>/);
  assert.match(js, /egress-footer-note/);
  assert.match(js, /body\.innerHTML = tabs \+ content \+ footer/);
  assert.match(js, /出口不通时直接报错，不会回落本机直连/);
  assert.match(css, /\.egress-footer-note/);
  assert.doesNotMatch(css, /backdrop-filter/);
});

test('egress footer note is a yellow full-row card', () => {
  assert.match(js, /egress-footer-summary/);
  assert.match(js, /默认直连 · 出口不通不回落 · 内核状态/);
  assert.match(css, /\.egress-footer-note \{[^}]*border-left: 4px solid #e8c15a/);
  assert.match(css, /\.egress-footer-summary-text strong \{[^}]*color: #e8c15a/);
  assert.match(css, /\.egress-footer-toggle \{[^}]*background: #e8c15a/);
  assert.match(css, /content: '展开'/);
  assert.match(css, /content: '收起'/);
});
