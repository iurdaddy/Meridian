'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const ROOT = path.join(__dirname, '..');
const read = rel => fs.readFileSync(path.join(ROOT, rel), 'utf8');
const css = read('web/static/css/style.css');
const dashboard = read('web/static/js/pages/dashboard.js');
const sites = read('web/static/js/pages/sites.js');
const globalSettings = read('web/static/js/pages/global-settings.js');
const panelSettings = read('web/static/js/pages/panel-settings.js');
const telegram = read('web/static/js/pages/telegram-report.js');
const diag = read('web/static/js/pages/diag.js');
const api = read('web/static/js/api.js');
const p3Go = read('cmd/meridian/ux_audit_p3.go');

test('secondary text contrast tokens are raised', () => {
  assert.match(css, /--white-60: #aab4c4;/);
  assert.match(css, /--white-38: #8d97a9;/);
  assert.doesNotMatch(dashboard, /#64748b/);
});

test('site cards show quota percent, remaining and nearest expiry', () => {
  assert.match(sites, /site-quota-pct/);
  assert.match(sites, /剩余 \$\{formatBytes\(Math\.max\(0, s\.traffic_quota - quotaUsed\)\)\}/);
  assert.match(sites, /function siteCardExpiryRow\(/);
  assert.match(sites, /最近账号到期/);
  assert.match(p3Go, /nearestAccountExpiryBySite/);
});

test('test-all explains itself and naming matches content', () => {
  assert.match(sites, /全部测速 = 探测各站回源延迟，结果在卡片上/);
  assert.match(sites, /全部测速中 \$\{done\}\/\$\{buttons\.length\}/);
  assert.match(sites, />到期提醒记录<\/button>/);
  assert.match(sites, /<h2>到期提醒记录<\/h2>/);
  assert.match(sites, /到期提醒：全部账号/);
  assert.match(sites, /不筛选站点卡片/);
});

test('dashboard site table sorts, searches and shows quota bars', () => {
  assert.match(dashboard, /id="dashboard-table-search"/);
  assert.match(dashboard, /data-dashboard-sort/);
  assert.match(dashboard, /function dashboardVisibleSites\(/);
  assert.match(dashboard, /function dashboardQuotaMarkup\(/);
  assert.match(dashboard, /配额不限/);
  assert.match(dashboard, /没有匹配/);
});

test('domain binding uses tag input, DNS check and sensitive toggle', () => {
  assert.match(globalSettings, /id="domain-tag-entry"/);
  assert.match(globalSettings, /data-domain-tag-remove/);
  assert.match(globalSettings, /id="domain-dns-check"/);
  assert.match(globalSettings, /API\.resolveDomains/);
  assert.match(globalSettings, /settings-sensitive-badge/);
  assert.match(globalSettings, /'同时开放后台面板'.*true\)/s);
  assert.match(api, /\/api\/domain-binding\/resolve/);
  assert.match(p3Go, /handleDomainResolve/);
});

test('access control blacklist is a table and auto-ban is a unit form', () => {
  assert.match(globalSettings, /access-block-table/);
  assert.match(globalSettings, /<th>IP \/ 网段<\/th><th>备注（归属）<\/th><th>拉黑时间<\/th><th>到期<\/th><th>来源<\/th><th>操作<\/th>/);
  assert.match(globalSettings, /function accessBlockSourceLabel\(/);
  assert.match(globalSettings, /settingsNumber\('setting-auto-ban-threshold', '失败次数阈值', .* 3, 20, '次'/);
  assert.match(globalSettings, /settingsNumber\('setting-auto-ban-minutes', '拉黑时长', .* 5, 10080, '分钟'/);
  assert.match(globalSettings, /id="access-auto-summary"/);
});

test('egress routes show status and reference count, add opens sheet', () => {
  assert.match(globalSettings, /egress-status-badge/);
  assert.match(globalSettings, /个站点引用/);
  assert.match(globalSettings, /未被引用/);
  assert.match(globalSettings, /id="egress-route-add"/);
  assert.match(globalSettings, /＋ 新增线路/);
  assert.doesNotMatch(globalSettings, /egress-route-add-details/);
});

test('log settings show storage usage', () => {
  assert.match(globalSettings, /id="log-stats-grid"/);
  assert.match(globalSettings, /日志占用（约，含索引）/);
  assert.match(api, /\/api\/log-stats/);
  assert.match(p3Go, /handleLogStats/);
});

test('TLS page has steps, front expiry banner and saved notice', () => {
  assert.match(panelSettings, /class="tls-steps"/);
  assert.match(panelSettings, /function tlsExpiryBannerHTML\(/);
  assert.match(panelSettings, /证书将在 \$\{days\} 天后到期/);
  assert.match(panelSettings, /meridian\.tlsSavedNotice/);
  assert.match(panelSettings, /设置已保存但尚未应用/);
});

test('telegram failures show a reason area with hints', () => {
  assert.match(telegram, /id="telegram-error-area"/);
  assert.match(telegram, /function showTelegramError\(/);
  assert.match(telegram, /function telegramErrorHint\(/);
  assert.match(telegram, /校验未通过/);
  assert.match(telegram, /Bot 连接异常/);
});

test('backup shows password strength and history', () => {
  assert.match(globalSettings, /id="backup-strength-fill"/);
  assert.match(globalSettings, /function backupPasswordStrength\(/);
  assert.match(globalSettings, /id="backup-history-list"/);
  assert.match(api, /\/api\/backup\/history/);
  assert.match(p3Go, /recordBackupHistory/);
  const sandbox = { console };
  vm.createContext(sandbox);
  const start = globalSettings.indexOf('function backupPasswordStrength(');
  const end = globalSettings.indexOf('function updateBackupStrength(');
  vm.runInContext(globalSettings.slice(start, end), sandbox);
  assert.equal(vm.runInContext("backupPasswordStrength('abc').label", sandbox), '太短（至少 6 个字符）');
  assert.equal(vm.runInContext("backupPasswordStrength('Abcdef123456!xyz').label", sandbox), '强');
});

test('diagnostics previews its checklist before running', () => {
  assert.match(diag, /diag-checklist/);
  assert.match(diag, /主回源健康/);
  assert.match(diag, /只读探测，不改配置/);
});
