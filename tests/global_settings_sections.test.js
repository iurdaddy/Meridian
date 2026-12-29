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
    'renderEgressShell',
    'renderLogSettingsForm',
    'renderUpdateSettings',
  ]) {
    assert.match(source, new RegExp(`function ${renderer}\\(`), `${renderer} must be defined`);
  }
});

test('access control page is compact and collapsible', () => {
  const js = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/pages/global-settings.js'), 'utf8');
  const css = fs.readFileSync(path.join(__dirname, '..', 'web/static/css/style.css'), 'utf8');
  // Collapsible sections with summaries; geo/auto-ban default collapsed.
  assert.match(js, /function accessSection\(/);
  assert.match(js, /meridian\.accessSections\.v1/);
  assert.match(js, /accessSection\('geo', '地区限制', geoSummary,[\s\S]*?`, false\)/);
  assert.match(js, /accessSection\('auto', '自动拉黑', autoSummary,[\s\S]*?`, false\)/);
  assert.match(js, /accessSection\('block', 'IP 黑名单', `\$\{accessBlockEntries\.length\} 条`/);
  // Manual-add form hidden behind a toggle.
  assert.match(js, /id="access-block-add-toggle"/);
  assert.match(js, /id="access-block-add-form" hidden/);
  // Geo countries as chips, not full-width check rows.
  assert.match(js, /access-geo-chips/);
  assert.match(css, /\.access-block-list \{[^}]*max-height: 236px;[^}]*overflow-y: auto;/s);
  assert.match(css, /\.access-geo-chips \{[^}]*grid-template-columns: repeat\(4,/s);
  assert.match(css, /\.access-panel\.is-collapsed \.access-section-body \{ display: none; \}/);
});

test('settings nav scrolls active item into view after re-render', () => {
  const source = fs.readFileSync(
    path.join(__dirname, '..', 'web/static/js/pages/global-settings.js'),
    'utf8',
  );
  assert.match(source, /function scrollSettingsNavToActive\(/);
  assert.match(source, /\.settings-section-nav/);
  assert.match(source, /\.settings-nav-item\.active/);
  assert.match(source, /nav\.scrollLeft \+=/);
  // bindGlobalSettingsNav is called after every settings page render
  // (global settings, TLS, Telegram, backup), so it must re-center there.
  assert.match(source, /function bindGlobalSettingsNav\([\s\S]*?scrollSettingsNavToActive\(root\);/);
});


test('egress top-level page exposes routes, nodes and assignments', () => {
  const js = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/pages/global-settings.js'), 'utf8');
  const api = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/api.js'), 'utf8');
  assert.doesNotMatch(js, /button\('egress', '出口线路'\)/);
  assert.match(js, /function renderEgressPage\(\)/);
  const index = fs.readFileSync(path.join(__dirname, '..', 'web/static/index.html'), 'utf8');
  assert.match(index, /href="#egress" class="topnav-link" data-page="egress"/);
  for (const phrase of ['默认直连', '本机直连', '反代线路', '代理节点', '站点出口分配', '添加订阅', '手动导入', '安装内核', 'egress-node-search', 'data-egress-tab', '一键测速', '删除订阅', '定期更新', 'traffic_in']) {
    assert.match(js, new RegExp(phrase));
  }
  for (const method of ['getEgress', 'createEgressRoute', 'testEgressRoute', 'importEgressNodes', 'importEgressSubscription', 'testEgressNode', 'installEgressKernel', 'assignSiteEgress']) {
    assert.match(api, new RegExp(`${method}\\(`), `${method} API must exist`);
  }
  // Node rows stay compact: name + protocol only, no server host:port shown
  // (search still matches server), zero traffic omitted.
  assert.match(js, /egress-node-protocol/);
  assert.doesNotMatch(js, /data-egress-node-toggle/);
  assert.match(js, /deleteEgressSubscription\(/);
  assert.doesNotMatch(js, /\$\{esc\(node\.protocol\)\} · \$\{esc\(node\.server\)\}:\$\{node\.port\}/);
  assert.match(js, /node\.traffic_in \|\| 0\) > 0/);
  assert.match(js, /\[node\.name, node\.protocol, node\.server\]/);
  // No enabled-flag badge on nodes (停用 removed); only assigned nodes
  // show 使用中·N个站点, unassigned nodes show no badge.
  assert.doesNotMatch(js, /node\.enabled \? '启用中'/);
  assert.match(js, /node\.site_count \? `<span class="egress-inuse-badge">使用中·\$\{node\.site_count\}个站点<\/span>` : ''/);
  // Two-line row (.79): line 1 name+protocol, line 2 badge/traffic/
  // latency in .egress-row-meta, so the badge can neither be
  // ellipsized away nor overlap protocol/latency on narrow screens.
  assert.match(js, /egress-node-name-line"><span class="egress-node-name"/);
  assert.match(js, /egress-row-meta">\$\{node\.site_count/);
  assert.match(js, /egress-node-protocol">\$\{esc\(node\.protocol\)\}<\/span><\/span>\s*<span class="egress-row-meta">/);
  const css = fs.readFileSync(path.join(__dirname, '..', 'web/static/css/style.css'), 'utf8');
  assert.match(css, /\.egress-node-name-line \{ display: flex;/);
  assert.match(css, /\.egress-node-name \{[^}]*text-overflow: ellipsis;/);
  assert.match(css, /\.egress-row-meta \{/);
});

test('nav tab hover highlight does not stick on touch devices', () => {
  const css = fs.readFileSync(path.join(__dirname, '..', 'web/static/css/style.css'), 'utf8');
  const js = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/pages/global-settings.js'), 'utf8');
  // Hover background only where a real pointer can hover; iOS tap-sticky
  // :hover otherwise leaves a grey tab next to the blue active one.
  assert.match(css, /@media \(hover: hover\) and \(pointer: fine\) \{\s*\.settings-nav-item:hover:not\(\.active\)/);
  assert.doesNotMatch(css, /^\.settings-nav-item:hover \{/m);
  assert.doesNotMatch(css, /^\.site-modal-tab:hover \{/m);
  assert.match(js, /button\.blur\(\);/);
});
