'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const ROOT = path.join(__dirname, '..');
const read = rel => fs.readFileSync(path.join(ROOT, rel), 'utf8');
const sites = read('web/static/js/pages/sites.js');
const globalSettings = read('web/static/js/pages/global-settings.js');
const router = read('web/static/js/router.js');
const panelSettings = read('web/static/js/pages/panel-settings.js');
const telegram = read('web/static/js/pages/telegram-report.js');
const diag = read('web/static/js/pages/diag.js');
const logs = read('web/static/js/pages/request-logs.js');
const dashboard = read('web/static/js/pages/dashboard.js');
const formValidation = read('web/static/js/form-validation.js');
const css = read('web/static/css/style.css');

function loadHelpers(rel) {
  const sandbox = { console, Date, Number, String, Math, JSON, Set, Map };
  vm.createContext(sandbox);
  vm.runInContext(read(rel), sandbox);
  return sandbox;
}

test('site search shows empty state, clear button and match count', () => {
  assert.match(sites, /id="sites-search-empty"/);
  assert.match(sites, /无匹配站点/);
  assert.match(sites, /id="sites-search-clear">清除筛选</);
  assert.match(sites, /匹配 <strong>\$\{matched\}<\/strong> \/ 共 \$\{cards\.length\} 个站点/);
});

test('settings dirty state marks save button and guards navigation', () => {
  assert.match(globalSettings, /function settingsFormSnapshot\(page\)/);
  assert.match(globalSettings, /有未保存修改/);
  assert.match(globalSettings, /classList\.toggle\('is-dirty', settingsDirty\)/);
  assert.match(globalSettings, /function confirmLeaveSettings\(\)/);
  assert.match(globalSettings, /beforeunload/);
  assert.match(router, /confirmLeaveSettings\(\)/);
  assert.match(css, /#settings-save:not\(\.is-dirty\)/);
  assert.match(css, /\.settings-nav-item\.has-unsaved::after/);
});

test('egress assignment confirms and reverts on cancel', () => {
  assert.match(globalSettings, /data-egress-picker=/);
  assert.match(globalSettings, /切换立即生效，站点会自动重启/);
  assert.match(globalSettings, /if \(value === previous\)/);
});

test('danger actions are red with impact-aware confirmation', () => {
  assert.match(sites, /danger-filled" id="delete-confirm">确认删除</);
  assert.match(sites, /访问地址立即失效/);
  assert.match(globalSettings, /access-unblock-btn danger" data-egress-route-delete/);
  assert.match(globalSettings, /access-unblock-btn danger" data-egress-node-delete/);
  assert.match(globalSettings, /个站点在使用这条线路/);
  assert.match(globalSettings, /个站点在使用这个节点/);
  assert.match(logs, /request-log-action danger danger-filled" id="request-log-clear"/);
  assert.match(logs, /id="request-log-ban-confirm"/);
  assert.match(css, /\.request-log-action\.danger \{[^}]*color: var\(--red\)/);
});

test('sensitive fields are masked with show/hide toggles', () => {
  assert.match(panelSettings, /id="p-acme-token" type="password"/);
  assert.match(panelSettings, /secretToggleButton\('p-acme-token'/);
  assert.match(telegram, /type="password" id="telegram-bot-token"/);
  assert.match(telegram, /secretToggleButton\('telegram-bot-token'/);
  assert.match(globalSettings, /id="egress-sub-url" type="password"/); // .93 subscription editor, masked list
  assert.match(formValidation, /function bindSecretToggles\(root = document\)/);
});

test('loading skeleton is shared and diag disables controls while running', () => {
  assert.match(formValidation, /function loadingSkeletonHTML\(label\)/);
  assert.match(css, /@keyframes skeleton-shimmer/);
  assert.match(diag, /id="btn-scan" disabled/);
  assert.match(diag, /btn\.disabled = true;\s*\n\s*select\.disabled = true;/);
  assert.match(diag, /btn\.disabled = false;\s*\n\s*select\.disabled = false;/);
});

test('geo pending label stays pending while queued (old logs are not timed out)', () => {
  const sandbox = loadHelpers('web/static/js/pages/request-logs.js');
  const fresh = vm.runInContext("requestLogCityLabel('查询中', Date.now())", sandbox);
  assert.equal(fresh, '归属地查询中…');
  const stale = vm.runInContext("requestLogCityLabel('查询中', Date.now() - 300000)", sandbox);
  assert.equal(stale, '归属地查询中…');
});

test('request logs paginate and show a truncated path column', () => {
  assert.match(logs, /<th>路径<\/th>/);
  assert.match(logs, /class="request-log-path mono" title=/);
  assert.match(css, /\.request-log-path \{[^}]*text-overflow: ellipsis/);
  const sandbox = loadHelpers('web/static/js/pages/request-logs.js');
  const slice = vm.runInContext(
    'requestLogPage = 3; requestLogPageSlice(Array.from({length: 120}, (_, i) => i))',
    sandbox,
  );
  assert.equal(slice.rows.length, 20);
  assert.equal(slice.start, 100);
  assert.equal(slice.totalPages, 3);
  const clamped = vm.runInContext(
    'requestLogPage = 99; requestLogPageSlice([1, 2, 3]).page',
    sandbox,
  );
  assert.equal(clamped, 1);
});

test('dashboard trend scale has a minimum step and peak marker', () => {
  const sandbox = loadHelpers('web/static/js/pages/dashboard.js');
  const speed = vm.runInContext("dashboardRequestScale(30, 'speed')", sandbox);
  assert.equal(speed.step, 1024);
  assert.equal(speed.max, 6144);
  const requests = vm.runInContext("dashboardRequestScale(0, 'requests')", sandbox);
  assert.equal(requests.step, 1);
  assert.match(dashboard, /峰值 \$\{dashboardTrendValueLabel\(peak\.value, metric\)\}/);
});

test('dashboard live badge and metric calibers are labeled', () => {
  assert.match(dashboard, /实时 · \$\{clock\} 更新/);
  assert.match(dashboard, /已断开，重连中…/);
  assert.match(dashboard, /请求 · 累计/);
  assert.match(dashboard, /全部站点自 Meridian 进程启动以来累计/);
  assert.match(dashboard, /Meridian 运行时长/);
  assert.match(dashboard, /服务重启后重新计时/);
});
