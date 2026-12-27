'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const ROOT = path.join(__dirname, '..');
const read = rel => fs.readFileSync(path.join(ROOT, rel), 'utf8');
const globalSettings = read('web/static/js/pages/global-settings.js');
const router = read('web/static/js/router.js');
const panelSettings = read('web/static/js/pages/panel-settings.js');
const telegram = read('web/static/js/pages/telegram-report.js');
const logs = read('web/static/js/pages/request-logs.js');
const formValidation = read('web/static/js/form-validation.js');
const api = read('web/static/js/api.js');
const css = read('web/static/css/style.css');
const requestLogsGo = read('cmd/meridian/request_logs.go');

function loadHelpers(rel) {
  const sandbox = { console, Date, Number, String, Math, JSON, Set, Map };
  vm.createContext(sandbox);
  vm.runInContext(read(rel), sandbox);
  return sandbox;
}

test('settings sub-pages and egress tabs deep-link via URL hash', () => {
  assert.match(router, /this\.subpath = segments\.slice\(1\)/);
  assert.match(router, /replaceHash\(path\)/);
  assert.match(globalSettings, /function settingsHashFor\(/);
  assert.match(globalSettings, /'global-settings\/' \+ section/);
  assert.match(globalSettings, /function applySettingsHash\(\)/);
  assert.match(globalSettings, /Router\.navigate\(settingsHashFor\(section\)\)/);
  assert.match(globalSettings, /Router\.navigate\(settingsHashFor\('egress', button\.dataset\.egressTab\)\)/);
  assert.match(globalSettings, /Router\.replaceHash\(settingsHashFor\(\)\)/);
  // Leaving a dirty section through the hash still confirms and restores.
  assert.match(router, /leavingSettings/);
  assert.match(router, /location\.hash = previousHash \|\| previous/);
});

test('help text is short with prominent constraint alerts', () => {
  assert.match(css, /\.settings-alert \{/);
  assert.match(globalSettings, /settings-alert" role="alert">只能按「域名\/后缀」访问/);
  assert.match(globalSettings, /不要打开「申请证书时包含绑定域名」/);
  assert.match(globalSettings, /没走 Cloudflare 的直连访问判断不了地区，会直接放行/);
  assert.match(globalSettings, /出口不通时直接报错，不会回落本机直连/);
  assert.match(globalSettings, /开启地区限制前，先把自己常用的 IP 加进白名单/);
  assert.match(panelSettings, /检查通过不代表云防火墙或外部转发已放行/);
});

test('domain list validates per item with a parse preview', () => {
  const sandbox = loadHelpers('web/static/js/form-validation.js');
  const items = vm.runInContext(
    "parseDomainList('emby.example.com, bad_domain, https://x.example.com, emby.example.com')",
    sandbox,
  );
  assert.equal(items.length, 4);
  assert.equal(items[0].error, '');
  assert.notEqual(items[1].error, '');
  assert.notEqual(items[2].error, '');
  assert.equal(items[3].duplicate, true);
  assert.match(globalSettings, /function domainBindingPreviewHTML\(/);
  assert.match(globalSettings, /id="domain-binding-preview"/);
  assert.match(globalSettings, /https:\/\/\$\{esc\(item\.host\)\}\/&lt;后缀&gt;/);
});

test('allowlist and geo codes validate format with counts', () => {
  const sandbox = loadHelpers('web/static/js/form-validation.js');
  const ips = vm.runInContext(
    "parseIPList('203.0.113.10\\n203.0.113.0/24\\n999.1.1.1\\n2001:db8::/64\\n10.0.0.0/33')",
    sandbox,
  );
  assert.deepEqual([...ips.map(item => item.error === '')], [true, true, false, true, false]);
  assert.equal(ips[2].line, 3);
  const codes = vm.runInContext("parseGeoCodes('GB, de, XYZ, C1')", sandbox);
  assert.deepEqual([...codes.map(item => item.error === '')], [true, true, false, false]);
  assert.match(globalSettings, /id="allowlist-count"/);
  assert.match(globalSettings, /id="geo-count"/);
  assert.match(globalSettings, /已选 \$\{total\} 个地区/);
  // Numeric settings carry a range hint.
  assert.match(globalSettings, /可填 \$\{min\}–\$\{max\} \$\{unit\}/);
});

test('blacklist search, node latency column and in-use badges', () => {
  assert.match(globalSettings, /id="access-block-search"/);
  assert.match(globalSettings, /let accessBlockSearch = ''/);
  assert.match(globalSettings, /匹配 \$\{rows\.querySelectorAll\('\.access-block-row'\)\.length\} \/ 共/);
  assert.match(globalSettings, /class="egress-node-latency/);
  assert.match(globalSettings, /未测速/);
  assert.match(globalSettings, /被 \$\{node\.site_count\} 个站点引用/);
  assert.match(globalSettings, /被 \$\{route\.site_count\} 个站点引用/);
  // Delete-in-use warning retained.
  assert.match(globalSettings, /个站点在使用这个节点，删除会被拒绝/);
  // Searchable egress assignment.
  assert.match(globalSettings, /id="egress-assign-search"/);
  assert.match(globalSettings, /function egressFilteredAssignments\(/);
});

test('dates are YYYY-MM-DD 24h and file pickers are Chinese', () => {
  const sandbox = loadHelpers('web/static/js/api.js');
  const formatted = vm.runInContext('meridianFormatDate(Date.UTC(2026, 0, 5, 16, 0, 0))', sandbox);
  assert.equal(formatted, '2026-01-06');
  assert.doesNotMatch(panelSettings, /toLocaleString/);
  assert.doesNotMatch(logs, /toLocaleString|toLocaleDateString/);
  assert.match(formValidation, /function filePickerHTML\(/);
  assert.match(formValidation, /选择文件/);
  assert.match(formValidation, /未选择文件/);
  assert.match(globalSettings, /filePickerHTML\('restore-file'/);
  assert.match(panelSettings, /filePickerHTML\('p-certificate-file'/);
  assert.match(panelSettings, /filePickerHTML\('p-private-key-file'/);
  assert.match(telegram, /type="time" id="telegram-schedule-time"[^>]*lang="zh-CN"/);
});

test('space: narrow forms, collapsible log filters, quick ranges, hidden count', () => {
  assert.match(css, /\.settings-panel-narrow \{ max-width: 860px; \}/);
  assert.match(globalSettings, /settings-panel settings-panel-narrow/);
  assert.match(logs, /<details class="request-log-filters" id="request-log-filters">/);
  assert.match(logs, /data-quick-range="hour">近 1 小时/);
  assert.match(logs, /data-quick-range="today">今天/);
  assert.match(logs, /data-quick-range="week">近 7 天/);
  assert.match(logs, /id="request-log-reset">重置筛选/);
  assert.match(logs, /已隐藏 \$\{hidden\} 条/);
  assert.match(requestLogsGo, /HiddenLogs int64 `json:"hidden_logs"`/);
  assert.match(requestLogsGo, /func \(d \*DB\) ListRequestLogsWithHidden/);
  // Compact geo chips.
  assert.match(css, /\.access-geo-chip \{ min-height: 32px;/);
});

test('quick range bounds cover hour, today and week', () => {
  const sandbox = loadHelpers('web/static/js/pages/request-logs.js');
  const now = Date.UTC(2026, 11, 28, 4, 0, 0);
  const hour = vm.runInContext(`requestLogQuickRangeBounds('hour', ${now})`, sandbox);
  assert.equal(hour.to_ms - hour.from_ms, 60 * 60 * 1000);
  const week = vm.runInContext(`requestLogQuickRangeBounds('week', ${now})`, sandbox);
  assert.ok(week.to_ms - week.from_ms > 6 * 24 * 60 * 60 * 1000);
  assert.match(week.fromValue, /^\d{4}-\d{2}-\d{2}$/);
  assert.equal(vm.runInContext("requestLogQuickRangeBounds('nope')", sandbox), null);
});

test('disabled buttons explain why and update page shows version state', () => {
  assert.match(formValidation, /function setDisabledReason\(/);
  assert.match(css, /\[data-disabled-reason\]:hover::after/);
  assert.match(telegram, /function updateTelegramDisabledReasons\(/);
  assert.match(telegram, /先填写 Bot Token 才能发送/);
  assert.match(telegram, /先填写接收 Chat ID 才能发送/);
  assert.match(panelSettings, /先保存域名与端口/);
  assert.match(globalSettings, /id="update-current-version"/);
  assert.match(globalSettings, /id="update-last-checked"/);
  assert.match(globalSettings, /meridian\.updateLastChecked/);
  assert.match(globalSettings, /<summary>更新日志<\/summary>/);
});
