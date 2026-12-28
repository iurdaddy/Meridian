const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const css = fs.readFileSync(path.join(__dirname, '..', 'web/static/css/style.css'), 'utf8');
const js = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/pages/global-settings.js'), 'utf8');

test('egress header is left-aligned status pills, no title, no bottom notes card', () => {
  assert.doesNotMatch(js, /egress-header-title/);
  assert.match(js, /egress-header-pill">默认直连</);
  assert.match(js, /egress-header-pill is-ready">内核已就绪/);
  assert.match(js, /egress-header-pill is-missing">内核未安装/);
  assert.match(css, /\.egress-header-row \{[^}]*gap: 8px/);
  assert.match(css, /\.egress-header-pill\.is-ready \{[^}]*color: #3ddc97/);
  assert.match(css, /\.egress-header-pill\.is-missing \{[^}]*color: #ff8a8a/);
  assert.match(js, /每个站点可选反代线路或代理节点出口。/);
  assert.match(js, /egress-header-warning">出口不通直接报错，不回落直连，避免暴露服务器 IP。/);
  assert.match(js, /body\.innerHTML = header \+ tabs \+ content/);
  assert.doesNotMatch(js, /egress-footer-note/);
  assert.doesNotMatch(css, /\.egress-footer-note/);
  assert.doesNotMatch(css, /backdrop-filter/);
});

test('kernel not installed shows a prominent red install banner', () => {
  assert.match(js, /egress-kernel-banner/);
  assert.match(js, /代理内核未安装/);
  assert.match(js, /id="egress-kernel-install"/);
  assert.match(js, /安装内核/);
  assert.match(css, /\.egress-kernel-banner \{[^}]*background: #2a1414/);
  assert.match(css, /\.egress-kernel-install-btn \{[^}]*background: #e5484d/);
});

test('detailed notes live behind the ? help dialog, per-tab hints stay', () => {
  assert.match(js, /id="egress-help"/);
  assert.match(js, /title: '出口线路说明'/);
  assert.match(js, /这里测速只测线路本身/);
  assert.match(js, /节点需内核才能使用/);
  assert.match(js, /切换立即生效，正在播放的连接会中断/);
});

test('kernel pill shows short version only, full version in help, no overflow', () => {
  assert.match(js, /kernelShortVersion/);
  assert.match(js, /内核已就绪\$\{kernelShortVersion \? ' · ' \+ esc\(kernelShortVersion\)/);
  assert.doesNotMatch(js, /内核已就绪\$\{kernel\.version/);
  assert.match(js, /内核完整版本：' \+ egressOverviewCache\.kernel\.version/);
  assert.match(css, /\.egress-header-row \{[^}]*flex-wrap: wrap/);
  assert.match(css, /\.egress-header-pill \{[^}]*max-width: 100%/);
  assert.match(css, /\.egress-header-pill \{[^}]*text-overflow: ellipsis/);
});
