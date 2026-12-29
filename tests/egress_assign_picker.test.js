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

test('assign redesign: picker grouped, searchable, latency sorted', () => {
  assert.match(js, /egress-picker-sheet/);
  assert.match(js, /本机直连/);
  assert.match(js, /egressPickerItems/);
  assert.match(js, /egressLatencyRank/);
  assert.match(js, /egress-picker-check/);
  assert.match(js, /lockBodyScroll/);
  assert.match(css, /\.egress-picker-overlay \{[^}]*align-items: center;/);
  assert.doesNotMatch(css, /backdrop-filter/);
});

test('assign redesign: compact top status pills in header', () => {
  assert.match(js, /egress-header-pill">默认直连/);
  assert.match(js, /egress-header-pill is-ready">内核已就绪/);
  assert.doesNotMatch(js, /xray 内核：/);
});

test('assign v2: no path line, tappable badge, picker chips', () => {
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

test('assign v3: manual one-click test only', () => {
  assert.match(js, /egress-picker-test-all/);
  assert.match(js, />一键测速<\/button>/);
  assert.doesNotMatch(js, /打开自动测速/);
  assert.doesNotMatch(js, /Auto-test every route/);
  assert.doesNotMatch(css, /backdrop-filter/);
});

test('assign v4: prefix route probe via current site', () => {
  assert.match(css, /\.egress-picker-sheet \{[^}]*border-radius: 20px;/);
  assert.match(js, /egressTestOne\(target\.type, target\.id, site\.site_id\)/);
  assert.doesNotMatch(css, /backdrop-filter/);
});

test('route simplification .91: two types, auto-detect, host vs chain probes', () => {
  assert.match(js, /typeCard\('fixed'/);
  assert.match(js, /typeCard\('prefix'/);
  assert.match(js, /固定地址/);
  assert.match(js, /前缀型/);
  assert.match(js, /旧版后缀型/);
  assert.match(js, /已识别为前缀型/);
  assert.match(js, /route_type: egressRouteType/);
  assert.match(js, /线路通 ·/);
  assert.match(js, /egressChainLatency/);
  assert.doesNotMatch(js, /需分配站点后测速/);
  assert.doesNotMatch(js, /\{suffix\} 代表/);
  assert.match(css, /egress-route-type-card/);
  assert.doesNotMatch(css, /backdrop-filter/);
});

test('route page UI .92: cards, top add button, add/edit floating sheet', () => {
  assert.match(js, /egress-route-card/);
  assert.match(js, /egress-route-card-probe/);
  assert.match(js, /egress-route-card-actions/);
  assert.match(js, /id="egress-route-add"/);
  assert.match(js, /＋ 新增线路/);
  assert.match(js, /function openEgressRouteEditor\(/);
  assert.match(js, /egress-route-editor-sheet/);
  assert.match(js, /placeholder="线路名称"/);
  assert.doesNotMatch(js, /如：CF Worker/);
  assert.doesNotMatch(js, /egress-route-add-details/);
  assert.match(css, /\.egress-route-card-actions \.access-unblock-btn \{ flex: 1 1 0;/);
  assert.match(css, /egress-route-editor-sheet/);
  assert.doesNotMatch(css, /backdrop-filter/);
});

test('multi-subscription .93: collapsible group cards, add/edit modal, masked url', () => {
  assert.match(js, /egress-group-card/);
  assert.match(js, /data-egress-group-toggle/);
  assert.match(js, /手动导入/);
  assert.match(js, /id="egress-sub-add"/);
  assert.match(js, /＋ 添加订阅/);
  assert.match(js, /function openEgressSubscriptionEditor\(/);
  assert.match(js, /data-egress-sub-refresh/);
  assert.match(js, /data-egress-sub-edit/);
  assert.match(js, /data-egress-sub-delete/);
  assert.match(js, /url_masked/);
  assert.match(js, /subscription_id/);
  assert.doesNotMatch(js, /egress-subscription-url/);
  assert.doesNotMatch(js, /一键删除订阅节点/);
  assert.match(css, /\.egress-group-card \{[^}]*border-radius: 22px;/);
  assert.doesNotMatch(css, /backdrop-filter/);
});
test('nodes page .94: top import button/modal, group actions on top, collapse persisted', () => {
  assert.match(js, /id="egress-node-import-open"/);
  assert.match(js, /粘贴导入节点/);
  assert.match(js, /function openEgressNodeImport\(/);
  assert.match(js, /meridian-egress-collapsed-groups/);
  assert.match(js, /localStorage\.setItem\(EGRESS_COLLAPSED_GROUPS_KEY/);
  assert.match(js, /localStorage\.getItem\(EGRESS_COLLAPSED_GROUPS_KEY/);
  // actions render before node rows inside expanded group
  const body = js.slice(js.indexOf('egress-group-body'));
  assert.ok(body.indexOf('${actions}') < body.indexOf('egress-group-nodes'));
  assert.match(css, /\.egress-node-top-actions \{ display: flex;/);
  assert.doesNotMatch(css, /backdrop-filter/);
});
test('assign scheme B + picker merged .95: double-column cards, summary cards, grouped list', () => {
  assert.match(css, /\.egress-assign-list \{ display: grid; grid-template-columns: 1fr 1fr;/);
  assert.match(js, /egress-site-dot/);
  assert.match(js, /egress-site-exit-label">出口</);
  assert.match(js, /链路延迟/);
  assert.match(js, /event\.stopPropagation\(\)/);
  assert.match(js, /为\$\{esc\(site\.site_name\)\}选择出口/);
  assert.match(js, /egressPickerSummaryHTML/);
  assert.match(js, /当前出口/);
  assert.match(js, /测速最快/);
  assert.match(js, /点一键测速后显示/);
  // group order since .104: 本机直连 first, then routes, then proxy
  // groups by subscription/manual (asserted in the .104 test below)
  assert.match(js, /title: '本机', items: \[item\('direct:0', '本机直连'/);
  assert.match(css, /\.egress-picker-summary \{ display: grid; grid-template-columns: 1fr 1fr;/);
  assert.doesNotMatch(css, /backdrop-filter/);
});

test('assign .96: card switch footer, picker centered with 8px side margins', () => {
  assert.match(js, /egress-site-card-foot"><span>切换出口<\/span><span aria-hidden="true">›<\/span>/);
  assert.match(css, /\.egress-site-card-foot \{[^}]*justify-content: space-between;[^}]*color: var\(--blue\);/);
  assert.match(css, /\.egress-picker-overlay \{[^}]*align-items: center;[^}]*padding: 16px 8px;/);
  assert.match(css, /\.egress-picker-sheet \{[^}]*height: auto; max-height: 85svh;[^}]*border-radius: 20px;/);
  assert.doesNotMatch(js, /egress-picker-handle/);
  assert.doesNotMatch(css, /backdrop-filter/);
});

test('assign .97: equal-height cards, footer divider aligned at bottom', () => {
  assert.match(css, /\.egress-assign-list \{[^}]*align-items: stretch;/);
  assert.match(css, /\.egress-site-card \{ display: flex; flex-direction: column; height: 100%;/);
  assert.match(css, /\.egress-site-card-foot \{[^}]*border-top: 1px solid var\(--glass-border\);/);
  assert.doesNotMatch(css, /backdrop-filter/);
});

test('assign .103: cancel switch confirmation returns to picker', () => {
  assert.match(js, /let confirming = false;/);
  assert.match(js, /if \(settled \|\| confirming\) return;/);
  assert.match(js, /if \(confirming\) return;/);
  assert.match(js, /bindBackdropClose\(overlay, \(\) => \{ if \(!confirming\) close\(\); \}\)/);
  const pick = js.slice(js.indexOf('confirming = true;'));
  assert.ok(pick.indexOf('confirming = true;') < pick.indexOf('await confirmDialog'));
  assert.ok(pick.indexOf('await confirmDialog') < pick.indexOf('if (!accepted) return;'));
  assert.ok(pick.indexOf('if (!accepted) return;') < pick.indexOf('close();'));
  assert.doesNotMatch(css, /backdrop-filter/);
});

test('egress .104: group switches, per-group test, persisted results, picker grouping', () => {
  // green iOS-style switch on every group header, disabled greyed + note
  assert.match(js, /data-egress-group-enabled=/);
  assert.match(js, /已关闭 · 节点不在站点分配里显示/);
  assert.match(css, /\.egress-group-switch input:checked \+ span \{ background: #34c759; \}/);
  assert.match(css, /\.egress-group-card\.is-disabled/);
  // per-group 一键测速, disabled groups skipped everywhere
  assert.match(js, /data-egress-group-test=/);
  assert.match(js, /egressNodeGroupEnabled\(data, node\)/);
  assert.match(js, /所有分组都已关闭/);
  // persisted results seeded from overview, 上次测速时间 shown
  assert.match(js, /function egressSeedTestResults\(data\)/);
  assert.match(js, /上次测速 /);
  assert.match(js, /egressTestedAtLabel/);
  // picker: 本机直连 first, routes, proxy nodes grouped by subscription
  const items = js.slice(js.indexOf('function egressPickerItems'));
  assert.ok(items.indexOf("title: '本机'") < items.indexOf("title: '反代线路'"));
  assert.ok(items.indexOf("title: '反代线路'") < items.indexOf("'代理节点 · '"));
  assert.match(js, /'代理节点 · ' \+ \(group\.sub \? group\.sub\.name : '手动导入'\)/);
  // small current pill after the name
  assert.match(css, /\.egress-picker-check \{[^}]*font-size: 11px;[^}]*border-radius: 999px;/);
  // long node names ellipsize, buttons never squeeze
  assert.match(css, /\.egress-node-name-line \{ overflow: hidden; min-width: 0; \}/);
  assert.match(css, /\.egress-node-actions \{ flex: none; \}/);
  assert.doesNotMatch(css, /backdrop-filter/);
});

test('egress .105: per-group small test button in picker title row', () => {
  assert.match(js, /data-egress-picker-group-test=/);
  assert.match(js, /egress-picker-group-head/);
  assert.match(js, /egressPickerGroupTesting/);
  assert.match(js, /测速中 \$\{egressPickerGroupTesting\.done\}/);
  assert.match(css, /\.egress-picker-group-head \{ display: flex; justify-content: space-between;/);
  assert.match(css, /\.egress-picker-group-test \{[^}]*font-size: 12\.5px;/);
  assert.doesNotMatch(css, /backdrop-filter/);
});

test('site edit .112: egress uses the same picker popup, applies on save', () => {
  const sites = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/pages/sites.js'), 'utf8');
  assert.match(js, /window\.openEgressPickerForForm/);
  assert.match(js, /选完点保存站点生效/);
  assert.match(sites, /id="m-egress-btn"/);
  assert.match(sites, /openEgressPickerForForm/);
  assert.doesNotMatch(sites, /<select[^>]*id="m-egress"/);
});
