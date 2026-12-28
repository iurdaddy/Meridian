const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const css = fs.readFileSync(path.join(__dirname, '..', 'web/static/css/style.css'), 'utf8');
const js = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/pages/global-settings.js'), 'utf8');

test('mobile audit: egress rows two-line, toolbar wraps, assign stacks', () => {
  assert.match(js, /egress-route-card/);
  assert.match(js, /egress-site-card/);
  assert.match(css, /\.egress-row-meta \{/);
  assert.match(css, /\.egress-node-toolbar \.egress-node-search \{ flex: 1 1 100%; \}/);
  assert.match(css, /\.egress-picker-sheet \{/);
  assert.match(css, /\.egress-picker-open \{[^}]*min-height: 44px;/);
});

test('mobile audit: touch targets and iOS zoom inputs', () => {
  assert.match(css, /\.sidebar-toggle, \.github-project-link \{ width: 40px;/);
  assert.match(css, /\.sites-search input, \.domain-tag-entry/);
  assert.match(css, /input\[type="checkbox"\] \{ width: 20px;/);
  assert.match(css, /\.site-drag-handle \{ width: 28px; height: 40px; \}/);
  assert.match(css, /body:has\(\.sidebar-expanded\) \.back-to-top/);
});

test('nested scroll fix: mobile page lists grow, node list keeps inner scroll', () => {
  assert.match(css, /@media \(max-width: 768px\) \{\s*\.egress-route-list, \.egress-assign-list,\s*\.access-block-list, \.request-log-table-scroll,[\s\S]*?max-height: none;\s*overflow-y: visible;/);
  assert.match(css, /\.egress-route-list, \.egress-assign-list,\s*\.access-block-list,[\s\S]*?overscroll-behavior: auto;/);
  // .104: proxy node list restored to original inner scroll, not in the page-scroll override
  assert.match(css, /\.egress-node-list, \.egress-assign-list \{ max-height: 512px; overflow-y: auto; overscroll-behavior: contain; \}/);
  assert.doesNotMatch(css, /\.egress-assign-list, \.egress-node-list,[\s\S]{0,120}max-height: none/);
});
