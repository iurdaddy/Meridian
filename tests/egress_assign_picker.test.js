const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const css = fs.readFileSync(path.join(__dirname, '..', 'web/static/css/style.css'), 'utf8');
const js = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/pages/global-settings.js'), 'utf8');

test('assign redesign: site cards with health badge, no native select', () => {
  assert.match(js, /egress-site-card/);
  assert.match(js, /egress-health-badge/);
  assert.match(js, /出口不通/);
  assert.match(js, /data-egress-picker=/);
  assert.doesNotMatch(js, /egress-assign-select/);
});

test('assign redesign: bottom-sheet picker grouped, searchable, latency sorted', () => {
  assert.match(js, /egress-picker-sheet/);
  assert.match(js, /本机直连/);
  assert.match(js, /egressPickerItems/);
  assert.match(js, /egressLatencyRank/);
  assert.match(js, /egress-picker-check/);
  assert.match(js, /lockBodyScroll/);
  assert.match(css, /align-items: flex-end/);
  assert.doesNotMatch(css, /backdrop-filter/);
});

test('assign redesign: compact top status, kernel version collapsed', () => {
  assert.match(js, /默认出口：本机直连/);
  assert.match(js, /egress-kernel-detail/);
  assert.doesNotMatch(js, /xray 内核：/);
});

test('assign v2: no path line, tappable badge, auto-test picker, chips', () => {
  assert.doesNotMatch(js, /egress-site-card-addr/);
  assert.match(js, /点我测速/);
  assert.match(js, /data-egress-badge-test/);
  assert.match(js, /egressTestOne/);
  assert.match(js, /data-egress-picker-filter/);
  assert.match(js, /✓ 当前/);
  assert.match(js, /is-unreachable/);
  assert.match(css, /egress-picker-chip/);
  assert.doesNotMatch(css, /backdrop-filter/);
});
