const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const css = fs.readFileSync(path.join(__dirname, '..', 'web/static/css/style.css'), 'utf8');
const js = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/pages/global-settings.js'), 'utf8');

test('mobile audit: egress rows two-line, toolbar wraps, assign stacks', () => {
  assert.match(js, /egress-route-row/);
  assert.match(js, /egress-assign-row/);
  assert.match(css, /\.egress-row-meta \{/);
  assert.match(css, /\.egress-node-toolbar \.egress-node-search \{ flex: 1 1 100%; \}/);
  assert.match(css, /\.egress-assign-row \{ grid-template-columns: minmax\(0, 1fr\);/);
  assert.match(css, /\.egress-assign-select \{ max-width: none; width: 100%; \}/);
});

test('mobile audit: touch targets and iOS zoom inputs', () => {
  assert.match(css, /\.sidebar-toggle, \.github-project-link \{ width: 40px;/);
  assert.match(css, /\.sites-search input, \.domain-tag-entry/);
  assert.match(css, /input\[type="checkbox"\] \{ width: 20px;/);
  assert.match(css, /\.site-drag-handle \{ width: 28px; height: 40px; \}/);
  assert.match(css, /body:has\(\.sidebar-expanded\) \.back-to-top/);
});
