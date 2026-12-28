const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

function loadRequestLogHelpers() {
  const sandbox = { console, Date, Number, String, Math };
  vm.createContext(sandbox);
  vm.runInContext(
    fs.readFileSync(path.join(__dirname, '..', 'web', 'static', 'js', 'pages', 'request-logs.js'), 'utf8'),
    sandbox,
  );
  return sandbox;
}

test('request log table keeps P2 fields without COLO columns', () => {
  const source = fs.readFileSync(
    path.join(__dirname, '..', 'web', 'static', 'js', 'pages', 'request-logs.js'),
    'utf8',
  );
  for (const heading of ['节点', '资源类别', '状态', '客户端 IP', '客户端 UA', '上游 UA', '后端地址', '时间线']) {
    assert.match(source, new RegExp(`<th[^>]*>${heading}</th>`));
  }
  assert.doesNotMatch(source, /<th>入站机房<\/th>/);
  assert.doesNotMatch(source, /<th>出站机房<\/th>/);
  assert.match(source, /class="request-log-table"/);
});

test('global log write settings cover every visible request log column', () => {
  const source = fs.readFileSync(
    path.join(__dirname, '..', 'web', 'static', 'js', 'pages', 'global-settings.js'),
    'utf8',
  );
  for (const [id, property] of [
    ['setting-write-node', 'log_write_node'],
    ['setting-write-category', 'log_write_category'],
    ['setting-write-status', 'log_write_status'],
    ['setting-write-ip', 'log_write_client_ip'],
    ['setting-write-ua', 'log_write_ua'],
    ['setting-write-upstream-ua', 'log_write_upstream_ua'],
    ['setting-write-backend-address', 'log_write_backend_address'],
    ['setting-write-timeline', 'log_write_timeline'],
  ]) {
    assert.match(source, new RegExp(id));
    assert.match(source, new RegExp(`s\\.${property} = checkedSetting`));
  }
});

test('global log resource settings cover the complete request taxonomy', () => {
  const source = fs.readFileSync(
    path.join(__dirname, '..', 'web', 'static', 'js', 'pages', 'global-settings.js'),
    'utf8',
  );
  for (const [id, property] of [
    ['setting-write-playback', 'log_write_playback'],
    ['setting-write-video', 'log_write_video'],
    ['setting-write-image', 'log_write_image'],
    ['setting-write-metadata', 'log_write_metadata'],
    ['setting-write-subtitle', 'log_write_subtitle'],
    ['setting-write-asset', 'log_write_asset'],
    ['setting-write-websocket', 'log_write_websocket'],
    ['setting-write-api', 'log_write_api'],
    ['setting-write-auth', 'log_write_auth'],
  ]) {
    assert.match(source, new RegExp(id));
    assert.match(source, new RegExp(`s\\.${property} = checkedSetting`));
  }
});

test('global settings rendering stays scoped to the active page and keeps cached content visible', () => {
  const source = fs.readFileSync(
    path.join(__dirname, '..', 'web', 'static', 'js', 'pages', 'global-settings.js'),
    'utf8',
  );
  assert.match(source, /function bindGlobalSettingsNav\(root = document\)/);
  assert.match(source, /if \(globalSettingsCache\) paintGlobalSettings\(page\);/);
  assert.match(source, /const content = page\.querySelector\('\.settings-content'\);/);
  assert.match(source, /const nav = page\.querySelector\('\.settings-section-nav'\);/);
  assert.doesNotMatch(source, /const content = document\.querySelector\('\.settings-content'\);/);
  assert.match(source, /generation !== globalSettingsLoadGeneration/);
});

test('request log helpers map categories and status colors', () => {
  const sandbox = loadRequestLogHelpers();
  assert.equal(sandbox.requestLogCategoryLabel('playback'), '播放信息');
  assert.equal(sandbox.requestLogCategoryLabel('playback_sync'), '播放状态同步');
  assert.equal(sandbox.requestLogCategoryLabel('video'), '视频流');
  assert.equal(sandbox.requestLogCategoryLabel('stream'), '主视频流');
  assert.equal(sandbox.requestLogCategoryLabel('manifest'), '播放清单');
  assert.equal(sandbox.requestLogCategoryLabel('segment'), '媒体分片');
  assert.equal(sandbox.requestLogCategoryLabel('image'), '图片海报');
  assert.equal(sandbox.requestLogCategoryLabel('metadata'), '媒体元数据');
  assert.equal(sandbox.requestLogCategoryLabel('subtitle'), '字幕');
  assert.equal(sandbox.requestLogCategoryLabel('asset'), '静态资源');
  assert.equal(sandbox.requestLogCategoryLabel('websocket'), 'WebSocket');
  assert.equal(sandbox.requestLogCategoryLabel('api'), '常规 API');
  assert.equal(sandbox.requestLogCategoryLabel('auth'), '用户认证');
  assert.equal(sandbox.requestLogCategoryLabel(''), '—');
  assert.equal(sandbox.requestLogStatusClass(200), 'request-log-status-ok');
  assert.equal(sandbox.requestLogStatusClass(404), 'request-log-status-client');
  assert.equal(sandbox.requestLogStatusClass(503), 'request-log-status-server');
});

test('request log panel exposes only concrete resource-category filters and live refresh', () => {
  const source = fs.readFileSync(
    path.join(__dirname, '..', 'web', 'static', 'js', 'pages', 'request-logs.js'),
    'utf8',
  );
  for (const category of ['playback', 'playback_sync', 'video', 'image', 'asset', 'api', 'auth']) {
    assert.match(source, new RegExp(`value="${category}"`));
  }
  assert.match(source, /value="2xx"/);
  assert.match(source, /value="3xx"/);
  assert.match(source, /value="4xx"/);
  assert.match(source, /value="5xx"/);
  assert.doesNotMatch(source, /request-log-category-pills|request-log-status-pills/);
  assert.match(source, /requestLogRefreshTimer = setInterval/);
  assert.match(source, /Router\.current === 'request-logs'/);
  assert.match(source, /class="request-log-ip mono"/);
  assert.match(source, /class="request-log-region"/);
  assert.match(source, /requestLogLoading/);
  assert.match(source, /function renderRequestLogs\(\) \{\s*const page = document\.getElementById\('page-request-logs'\);\s*requestLogUserInteracting = false;/);
  assert.match(source, /requestLogReloadQueued = false;\s*requestLogUserInteracting = false;/);
  assert.match(source, /previousScrollTop/);
  assert.match(source, /previousScrollTop \+ addedHeight/);
  assert.doesNotMatch(source, /if \(Router\.current === 'request-logs'\) loadRequestLogs\(\);/);
  assert.match(source, /id="request-cache-clear"/);
  assert.match(source, /API\.clearAssetCache\(\)/);
});

test('node-name search is retried with the latest value after an automatic refresh is in flight', async () => {
  const page = { innerHTML: '' };
  const body = {
    innerHTML: '',
    closest() { return scroller; },
    querySelector() { return null; },
  };
  const scroller = { scrollTop: 0, scrollHeight: 0 };
  const elements = {
    'page-request-logs': page,
    'request-log-from': { value: '2026-08-05' },
    'request-log-to': { value: '2026-08-06' },
    'request-log-search': { value: '', oninput: null },
    'request-log-body': body,
    'request-log-summary': { textContent: '' },
    'request-log-refresh': { onclick: null },
    'request-log-clear': { onclick: null },
    'request-cache-clear': { onclick: null },
  };
  const timers = [];
  const calls = [];
  let resolveInitial;
  const initial = new Promise(resolve => { resolveInitial = resolve; });
  let callCount = 0;
  const sandbox = {
    console,
    Date,
    Number,
    String,
    Math,
    document: {
      getElementById(id) { return elements[id] || null; },
      querySelectorAll() { return []; },
    },
    Router: { current: 'request-logs' },
    API: {
      getRequestLogs(filters) {
        calls.push({ ...filters });
        callCount += 1;
        return callCount === 1 ? initial : Promise.resolve({ logs: [], dropped_logs: 0 });
      },
      clearRequestLogs() { return Promise.resolve(); },
      clearAssetCache() { return Promise.resolve(); },
    },
    Toast: { error() {}, success() {} },
    esc(value) { return String(value); },
    confirm() { return true; },
    setTimeout(callback) { timers.push(callback); return timers.length; },
    clearTimeout() {},
    setInterval() { return 1; },
    clearInterval() {},
  };
  vm.createContext(sandbox);
  vm.runInContext(
    fs.readFileSync(path.join(__dirname, '..', 'web', 'static', 'js', 'pages', 'request-logs.js'), 'utf8'),
    sandbox,
  );

  vm.runInContext('renderRequestLogs()', sandbox);
  await Promise.resolve();
  assert.equal(calls.length, 1);
  assert.equal(calls[0].q, '');

  elements['request-log-search'].value = 'edge-renamed';
  elements['request-log-search'].oninput();
  assert.equal(timers.length, 1);
  timers.shift()();

  resolveInitial({ logs: [], dropped_logs: 0 });
  await new Promise(resolve => setImmediate(resolve));
  await Promise.resolve();

  assert.equal(calls.length, 2);
  assert.equal(calls[1].q, 'edge-renamed');
});

test('request log date range covers the selected local days', () => {
  const sandbox = loadRequestLogHelpers();
  const range = sandbox.requestLogRangeMilliseconds('2026-08-04', '2026-08-05');
  assert.ok(Number.isFinite(range.from_ms));
  assert.ok(Number.isFinite(range.to_ms));
  assert.equal(range.to_ms - range.from_ms, (2 * 24 * 60 * 60 * 1000) - 1);
});

test('hidden log columns stay aligned after each row refresh', () => {
  const fields = ['node', 'category', 'status', 'ip', 'ua', 'upstream-ua', 'backend-address', 'timeline'];
  const fixedNodes = fields.flatMap(field => [{ field, hidden: false }, { field, hidden: false }]);
  let cells = [];
  const body = {
    set innerHTML(value) {
      cells = Array.from(value.matchAll(/<td data-log-field="([^"]+)"/g), match => ({ field: match[1], hidden: false }));
    },
  };
  const sandbox = loadRequestLogHelpers();
  sandbox.document = {
    getElementById() { return body; },
    querySelectorAll(selector) {
      const field = selector.match(/data-log-field="([^"]+)"/)[1];
      return [...fixedNodes, ...cells].filter(node => node.field === field);
    },
  };
  sandbox.esc = value => String(value);
  sandbox.requestLogApplyDisplaySettings({ log_display_upstream_ua: false, log_display_backend_address: false });
  for (let refresh = 0; refresh < 2; refresh += 1) {
    sandbox.renderRequestLogRows([{ id: refresh + 1, site_name: 'demo', status_code: 200 }]);
    assert.equal(cells.length, 8);
    for (const node of [...fixedNodes, ...cells]) {
      assert.equal(node.hidden, ['upstream-ua', 'backend-address'].includes(node.field), node.field);
    }
  }
});

test('request log timeline heading aligns with timeline values', () => {
  const source = fs.readFileSync(
    path.join(__dirname, '..', 'web', 'static', 'css', 'style.css'),
    'utf8',
  );
  assert.match(source, /\.request-log-table th\[data-log-field="timeline"\],\s*\.request-log-table td\[data-log-field="timeline"\]\s*\{\s*text-align:\s*center;\s*\}/);
});

test('request log UA columns are fixed and cannot be resized', () => {
  const source = fs.readFileSync(
    path.join(__dirname, '..', 'web', 'static', 'js', 'pages', 'request-logs.js'),
    'utf8',
  );
  assert.doesNotMatch(source, /request-log-ua-width|requestLogUAWidth/);
  assert.match(source, /class="request-log-table"/);
});

test('request log UA columns stay 220px and show full text', () => {
  const source = fs.readFileSync(
    path.join(__dirname, '..', 'web', 'static', 'css', 'style.css'),
    'utf8',
  );
  assert.doesNotMatch(source, /request-log-ua-width-control|--request-log-ua-width/);
  assert.match(source, /\.request-log-table col\.request-log-col-ua \{\s*width:\s*220px;/);
  assert.match(source, /\.request-log-table col\.request-log-col-upstream-ua \{\s*width:\s*220px;/);
  assert.match(source, /\.request-log-ua\s*\{[^}]*overflow:\s*visible;[^}]*white-space:\s*normal;[^}]*overflow-wrap:\s*anywhere;/s);
  assert.match(source, /\.request-log-table td\[data-log-field="ua"\],\s*\.request-log-table td\[data-log-field="upstream-ua"\]\s*\{[^}]*overflow:\s*visible;/s);
});

test('request log filters use labelled selectors that fit their grid', () => {
  const css = fs.readFileSync(path.join(__dirname, '..', 'web/static/css/style.css'), 'utf8');
  const source = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/pages/request-logs.js'), 'utf8');
  assert.match(source, /<select[^>]+class="form-select request-log-filter-select"/);
  assert.match(css, /\.request-log-filter-row\s*\{[^}]*min-width:\s*0;/);
  assert.match(css, /\.request-log-filter-select\s*\{[^}]*width:\s*100%;/);
});

test('request logs keep fixed columns inside a horizontally scrollable table', () => {
  const css = fs.readFileSync(path.join(__dirname, '..', 'web/static/css/style.css'), 'utf8');
  assert.match(css, /\.request-log-table-scroll\s*\{[^}]*width:\s*100%;[^}]*overflow:\s*auto;/);
  assert.match(css, /\.request-log-table\s*\{[^}]*min-width:\s*1080px;[^}]*table-layout:\s*fixed;/);
  for (const column of ['node', 'category', 'status', 'ip', 'time']) {
    assert.match(css, new RegExp('\\.request-log-col-' + column + '\\s*\\{[^}]*width:\\s*\\d+px;'));
  }
  assert.match(css, /\.request-log-status\s*\{[^}]*white-space:\s*nowrap;/);
  // Node names wrap in full instead of truncating with an ellipsis.
  assert.match(css, /\.request-log-node\s*\{[^}]*white-space:\s*normal;[^}]*overflow-wrap:\s*anywhere;/);
  assert.doesNotMatch(css, /\.request-log-table tbody tr\s*\{\s*height:/);
});

test('request log timeline uses concise Chinese relative time', () => {
  const sandbox = loadRequestLogHelpers();
  const now = Date.parse('2026-08-05T12:00:00Z');
  assert.equal(sandbox.requestLogRelativeTime(0, now), '—');
  assert.equal(sandbox.requestLogRelativeTime(now - 30_000, now), '刚刚');
  assert.equal(sandbox.requestLogRelativeTime(now - 5 * 60_000, now), '5 分钟前');
  assert.equal(sandbox.requestLogRelativeTime(now - 2 * 60 * 60_000, now), '2 小时前');
  assert.equal(sandbox.requestLogRelativeTime(now - 3 * 24 * 60 * 60_000, now), '3 天前');
  // Timezone regression: an event two minutes old in UTC+8 must not gain
  // the panel offset and become hours old. Relative time is epoch-only;
  // only the absolute clock is rendered in the panel timezone.
  const panelNow = Date.parse('2026-12-28T16:07:00+08:00');
  assert.equal(sandbox.requestLogRelativeTime(panelNow - 2 * 60_000, panelNow), '2 分钟前');
  sandbox.meridianFormatDateTime = timestamp =>
    new Date(timestamp + 8 * 60 * 60_000).toISOString().slice(0, 19).replace('T', ' ');
  assert.equal(sandbox.requestLogAbsoluteTime(panelNow - 2 * 60_000), '16:05:00');
  sandbox.esc = value => String(value ?? '');
  const html = sandbox.requestLogTimeHTML(panelNow - 2 * 60_000, '2026-12-28 16:05:00');
  assert.match(html, /request-log-relative-time[^<]*<\/span>/);
  assert.match(html, /request-log-absolute-time">16:05:00<\/span>/);
  const source = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/pages/request-logs.js'), 'utf8');
  assert.equal((source.match(/requestLogTimeHTML\(recordedAtMS, exactTime\)/g) || []).length, 2);
});

test('other panel times use epoch plus panel timezone, not browser or raw UTC', () => {
  const settings = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/pages/global-settings.js'), 'utf8');
  assert.match(settings, /raw\.replace\(' ', 'T'\) \+ 'Z'/);
  assert.match(settings, /meridianFormatDateTime\(timestamp\)/);
  assert.match(settings, /function accessBlockTimeLabel\(unixSeconds\)/);
  assert.doesNotMatch(settings, /function accessBlockCreatedLabel[\s\S]*?d\.getHours\(\)/);
  const dashboard = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/pages/dashboard.js'), 'utf8');
  assert.match(dashboard, /meridianFormatDateTime\(Date\.now\(\)\)\.slice\(11, 19\)/);
  assert.doesNotMatch(dashboard, /now\.getHours\(\)/);
});

test('log source selection persists, review is temporary and manual exclusions survive live refresh', async () => {
  const sandbox = loadRequestLogHelpers();
  const controls = Object.fromEntries(['page-request-logs', 'request-log-body', 'request-log-summary',
    'request-log-from', 'request-log-to', 'request-log-category', 'request-log-status', 'request-log-crawlers',
    'request-log-search', 'request-log-exclude', 'request-log-refresh', 'request-log-clear', 'request-cache-clear',
  ].map(id => [id, { value: '', closest() { return null; }, querySelector() { return null; } }]));
  controls['request-log-from'].value = '2026-11-01';
  controls['request-log-to'].value = '2026-11-02';
  const calls = [];
  const saved = new Map();
  let refresh, delayed;
  Object.assign(sandbox, {
    Router: { current: 'request-logs' },
    document: { getElementById: id => controls[id], querySelectorAll: () => [], querySelector: () => null },
    API: { async getRequestLogs(filters) { calls.push(filters); return { logs: [] }; } },
    localStorage: { getItem: key => saved.get(key), setItem: (key, value) => saved.set(key, value) },
    setTimeout(callback) { delayed = callback; return 1; }, clearTimeout() {},
    setInterval(callback) { refresh = callback; return 1; }, clearInterval() {},
    Toast: { error: assert.fail },
  });
  const tick = () => new Promise(resolve => setImmediate(resolve));
  sandbox.renderRequestLogs();
  await tick();
  assert.equal(calls[0].crawlers, 'hide_browser');
  assert.equal(calls[0].status, 'all');
  const mode = controls['request-log-crawlers'];
  mode.value = 'hide';
  mode.onchange();
  await tick();
  const exclude = controls['request-log-exclude'];
  exclude.value = 'SampleAgent, 192.0.2.9';
  exclude.oninput();
  delayed();
  await tick();
  refresh();
  await tick();
  assert.equal(calls.at(-1).exclude, exclude.value);
  assert.equal(calls.at(-1).crawlers, 'hide');
  mode.value = 'only_browser';
  mode.onchange();
  await tick();
  assert.equal(calls.at(-1).crawlers, 'only_browser');
  assert.equal(sandbox.requestLogSavedCrawlerMode(), 'hide');
  mode.value = 'all';
  mode.onchange();
  await tick();
  assert.equal(sandbox.requestLogSavedCrawlerMode(), 'all');
  assert.deepEqual(Array.from(saved.values()), ['all']);
});

test('log ban state distinguishes allowlist, blocked, expired and CIDR entries', () => {
  const helpers = loadRequestLogHelpers();
  const now = 1700000000;
  const state = {
    allow: ['198.51.100.0/24', '2001:db8::1'],
    block: [
      { ip_or_cidr: '203.0.113.99', expires_at_unix: 0 },
      { ip_or_cidr: '192.0.2.0/24', expires_at_unix: now + 3600 },
      { ip_or_cidr: '203.0.113.100', expires_at_unix: now - 10 },
      { ip_or_cidr: '198.51.100.7', expires_at_unix: 0 },
      { ip_or_cidr: '2001:db8:1::/48', expires_at_unix: 0 },
    ],
  };
  assert.equal(helpers.requestLogIPAccessState('203.0.113.99', state, now), 'blocked');
  assert.equal(helpers.requestLogIPAccessState('192.0.2.55', state, now), 'blocked');
  assert.equal(helpers.requestLogIPAccessState('203.0.113.100', state, now), 'none');
  assert.equal(helpers.requestLogIPAccessState('198.51.100.7', state, now), 'allow');
  assert.equal(helpers.requestLogIPAccessState('2001:db8::1', state, now), 'allow');
  assert.equal(helpers.requestLogIPAccessState('2001:db8:1::5', state, now), 'blocked');
  assert.equal(helpers.requestLogIPAccessState('203.0.113.1', state, now), 'none');
});

test('log ban dialog defaults to permanent with filled confirm button', () => {
  const source = fs.readFileSync(path.join(__dirname, '..', 'web', 'static', 'js', 'pages', 'request-logs.js'), 'utf8');
  assert.match(source, /<option value="0" selected>永久<\/option>/);
  assert.match(source, /danger danger-filled/);
  const settings = fs.readFileSync(path.join(__dirname, '..', 'web', 'static', 'js', 'pages', 'global-settings.js'), 'utf8');
  assert.match(settings, /<option value="0" selected>永久<\/option>/);
});

test('ban dialog pauses refresh and preserves scroll position on close', () => {
  const source = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/pages/request-logs.js'), 'utf8');
  const css = fs.readFileSync(path.join(__dirname, '..', 'web/static/css/style.css'), 'utf8');
  // Auto-refresh must not re-render rows under the open ban dialog.
  assert.match(source, /!document\.querySelector\('\.request-log-ban-overlay'\)/);
  // Touch scrolling pauses refresh too (no mouseenter on iOS).
  assert.match(source, /addEventListener\('touchstart'/);
  // Cancel/confirm restore the exact scroller + window position instantly.
  assert.match(source, /scroller\.scrollTop = saved\.scrollerTop/);
  assert.match(source, /behavior: 'instant'/);
  // Refresh re-render anchors on the first visible row instead of height math only.
  assert.match(source, /anchorLogId/);
  // Ban dialog is deliberately plain: no blur, no animation (iOS tap freeze).
  const dialogBlock = css.match(/\.request-log-ban-dialog \{[^}]*backdrop-filter: none[^}]*\}/)[0];
  assert.match(dialogBlock, /backdrop-filter: none/);
  assert.match(dialogBlock, /animation: none/);
  assert.match(dialogBlock, /rgba\(24, 28, 36, 0\.92\)/);
  // Light scroll lock only; body position:fixed lock must not be used here.
  assert.match(source, /ban-dialog-open/);
  assert.doesNotMatch(source, /lockBodyScroll\(\)/);
  // Buttons wired before mount; overlay tap is an escape hatch.
  assert.ok(source.indexOf("request-log-ban-cancel').onclick") < source.indexOf('  requestLogMountBanOverlay(overlay);'));
  assert.match(source, /event\.target === overlay/);
});

test('log node names wrap in full and few-column table fits viewport', () => {
  const css = fs.readFileSync(path.join(__dirname, '..', 'web/static/css/style.css'), 'utf8');
  const nodeBlock = css.match(/\.request-log-node \{[^}]*\}/)[0];
  assert.match(nodeBlock, /white-space: normal/);
  assert.match(nodeBlock, /overflow-wrap: anywhere/);
  assert.doesNotMatch(nodeBlock, /ellipsis|nowrap/);
  assert.match(css, /\.request-log-table\.request-log-table-fit \{\s*min-width: 0;/);
  const source = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/pages/request-logs.js'), 'utf8');
  assert.match(source, /classList\.toggle\('request-log-table-fit', visibleColumns <= 5\)/);
});

test('timeline column is leftmost and log cells are compact and centered', () => {
  const source = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/pages/request-logs.js'), 'utf8');
  const css = fs.readFileSync(path.join(__dirname, '..', 'web/static/css/style.css'), 'utf8');
  const fields = ['timeline', 'node', 'category', 'status', 'ip', 'ua', 'upstream-ua', 'backend-address'];
  for (const tag of ['col', 'th', 'td']) {
    const order = Array.from(source.matchAll(new RegExp(`<${tag}[^>]*data-log-field="([^"]+)"`, 'g')), m => m[1]);
    assert.deepEqual(order, fields, tag);
  }
  assert.match(css, /\.request-log-table th,\s*\.request-log-table td \{[^}]*padding: 8px 10px;[^}]*text-align: center;[^}]*vertical-align: middle;/s);
  assert.match(css, /\.request-log-table td \{[^}]*line-height: 1\.35;/s);
  assert.match(css, /\.request-log-ban-btn \{ margin-top: 4px; \}/);
  // Mobile tap target for the ban button stays at least 36px tall.
  assert.match(css, /@media \(max-width: 768px\) \{[\s\S]*?\.request-log-ban-btn,[\s\S]*?min-height: 36px;/);
});

test('mobile rear log columns are narrower and backend wraps', () => {
  const css = fs.readFileSync(path.join(__dirname, '..', 'web/static/css/style.css'), 'utf8');
  const mobile = css.slice(css.indexOf('@media (max-width: 768px)'));
  assert.match(mobile, /\.request-log-table \{\s*min-width: 640px;/);
  assert.match(mobile, /col\.request-log-col-ua,\s*\.request-log-table col\.request-log-col-upstream-ua \{\s*width: 150px;/);
  assert.match(mobile, /\.request-log-col-backend \{\s*width: 190px;/);
  const backendBlock = css.match(/\.request-log-backend \{[^}]*\}/)[0];
  assert.match(backendBlock, /white-space: normal/);
  assert.match(backendBlock, /overflow-wrap: anywhere/);
  assert.doesNotMatch(backendBlock, /ellipsis|nowrap/);
});

test('mobile log cards show full content without horizontal scrolling', () => {
  const sandbox = loadRequestLogHelpers();
  sandbox.esc = value => String(value ?? '');
  sandbox.window = { matchMedia: () => ({ matches: true }) };
  const body = { innerHTML: '' };
  sandbox.document = {
    getElementById() { return body; },
    querySelectorAll() { return []; },
    querySelector() { return null; },
  };
  const entry = {
    id: 7, site_name: 'SNTP守候-路径后缀', resource_category: 'playback_sync',
    status_code: 409, client_ip: '203.0.113.9', client_region: 'China · Guangdong · Guangzhou',
    user_agent: 'SenPlayer/6.4.3', upstream_user_agent: 'SenPlayer/6.4.3',
    backend_address: 'https://example.com:443', recorded_at_ms: Date.now() - 20 * 60000,
    method: 'GET', path: '/Sessions/Playing',
  };
  sandbox.renderRequestLogRows([entry]);
  assert.match(body.innerHTML, /request-log-card/);
  assert.match(body.innerHTML, /SNTP守候-路径后缀/);
  assert.match(body.innerHTML, /20 分钟前/);
  assert.match(body.innerHTML, /播放状态同步/);
  assert.match(body.innerHTML, /203\.0\.113\.9/);
  assert.match(body.innerHTML, /data-ban-ip="203\.0\.113\.9"/);
  assert.match(body.innerHTML, /广州/);
  assert.doesNotMatch(body.innerHTML, /China|Guangdong|Guangzhou/);
  // City-only label: domestic (mainland/Taiwan/HK/Macau) cities in
  // Chinese, foreign cities keep the original English name.
  assert.equal(sandbox.requestLogCityLabel('China · Guangdong · Guangzhou'), '广州');
  assert.equal(sandbox.requestLogCityLabel('Taiwan · Taipei'), '台北');
  assert.equal(sandbox.requestLogCityLabel('Taiwan · New Taipei City · Xindian District'), '新店');
  assert.equal(sandbox.requestLogCityLabel('Hong Kong · Hong Kong'), '香港');
  assert.equal(sandbox.requestLogCityLabel('China · Guangdong'), '中国');
  assert.equal(sandbox.requestLogCityLabel('China · Guangdong · Nowhereville'), 'Nowhereville');
  assert.equal(sandbox.requestLogCityLabel('Japan · Chiba · Chiba'), 'Chiba');
  assert.equal(sandbox.requestLogCityLabel('United States · Illinois · Chicago'), 'Chicago');
  assert.equal(sandbox.requestLogCityLabel('United States · Michigan · East Lansing'), 'East Lansing');
  assert.equal(sandbox.requestLogCityLabel('United States · Georgia · Marietta'), 'Marietta');
  assert.equal(sandbox.requestLogCityLabel('United States · California'), 'United States');
  assert.equal(sandbox.requestLogCityLabel(''), '未知');
  assert.equal(sandbox.requestLogCityLabel('查询中'), '归属地查询中…');
  // IPv6: IP + ban button on one line, city on the following line.
  sandbox.requestLogApplyDisplaySettings({});
  sandbox.renderRequestLogRows([{ ...entry, client_ip: '2001:db8:1:516::26b:6e', client_region: 'United States · Michigan · East Lansing' }]);
  assert.match(body.innerHTML, /request-log-card-ipline is-ipv6"><span class="request-log-ip mono is-ipv6"[^>]*>2001:db8:1:516::26b:6e<\/span><button[^>]*data-ban-ip="2001:db8:1:516::26b:6e"[^>]*>拉黑<\/button><\/div><div class="request-log-card-line request-log-card-regionline"><span class="request-log-card-region">East Lansing<\/span>/);
  // IPv4: IP + ban button on one line, city below in Chinese.
  sandbox.renderRequestLogRows([entry]);
  assert.match(body.innerHTML, /request-log-card-ipline"><span class="request-log-ip mono">203\.0\.113\.9<\/span><button[^>]*data-ban-ip="203\.0\.113\.9"[^>]*>拉黑<\/button><\/div><div class="request-log-card-line request-log-card-regionline"><span class="request-log-card-region">广州<\/span>/);
  assert.doesNotMatch(body.innerHTML, /request-log-card-right/);
  const leftAt = body.innerHTML.indexOf('request-log-card-left');
  const midAt = body.innerHTML.indexOf('request-log-card-mid');
  assert.ok(leftAt > -1 && leftAt < midAt, 'card columns in left/mid order');
  // Status badge + category chip live in the left cell with time/node.
  const leftHTML = body.innerHTML.slice(leftAt, midAt);
  assert.match(leftHTML, /request-log-status[^>]*>409<\/span>/);
  assert.match(leftHTML, /request-log-category[^>]*>播放状态同步<\/span>/);
  assert.doesNotMatch(body.innerHTML.slice(midAt), /request-log-category/);
  // Identical client/upstream UA shows once, no separate upstream line.
  assert.equal((body.innerHTML.match(/SenPlayer\/6\.4\.3/g) || []).length, 1);
  assert.doesNotMatch(body.innerHTML, /上游/);
  // Rewritten upstream UA appears separately.
  sandbox.renderRequestLogRows([{ ...entry, upstream_user_agent: 'Other/1.0' }]);
  assert.match(body.innerHTML, /上游/);
  assert.match(body.innerHTML, /Other\/1\.0/);
  // Display toggles omit hidden fields in card layout too.
  sandbox.requestLogApplyDisplaySettings({ log_display_ua: false, log_display_upstream_ua: false, log_display_backend_address: false });
  sandbox.renderRequestLogRows([entry]);
  assert.doesNotMatch(body.innerHTML, /SenPlayer/);
  assert.doesNotMatch(body.innerHTML, /example\.com/);
  assert.match(body.innerHTML, /data-ban-ip/);
  const css = fs.readFileSync(path.join(__dirname, '..', 'web/static/css/style.css'), 'utf8');
  const mobile = css.slice(css.indexOf('@media (max-width: 768px)', css.indexOf('Mobile request-log cards')));
  // Regression: the card list must not inherit the wide table's
  // minimum width or a stale horizontal scroll offset, which pushed
  // the left time/node column off-screen with empty space right.
  assert.match(mobile, /\.request-log-table-card,\s*\.request-log-table-scroll,\s*\.request-log-table,\s*\.request-log-table tbody,\s*\.request-log-table tr,\s*\.request-log-table td \{[^}]*box-sizing: border-box;[^}]*width: 100%;[^}]*max-width: 100%;[^}]*min-width: 0;/s);
  assert.match(mobile, /\.request-log-table-scroll \{[^}]*overflow-x: hidden;[^}]*overflow-y: auto;/s);
  assert.match(mobile, /\.request-log-table \{[^}]*display: block;[^}]*table-layout: auto;/s);
  assert.match(mobile, /\.request-log-table tbody,\s*\.request-log-table tr,\s*\.request-log-table td \{\s*display: block;/);
  assert.match(mobile, /\.request-log-card \{[^}]*box-sizing: border-box;[^}]*width: 100%;[^}]*max-width: 100%;[^}]*min-width: 0;/s);
  const logSource = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/pages/request-logs.js'), 'utf8');
  assert.match(logSource, /scroller\.scrollLeft = 0;/);
  assert.match(mobile, /\.request-log-table thead,\s*\.request-log-table colgroup \{ display: none; \}/);
  // Two columns: time+node+status+category left 26% center-aligned,
  // details fill the rest; ban button inline after the IP.
  assert.match(mobile, /\.request-log-card \{[^}]*display: flex;/s);
  assert.match(mobile, /\.request-log-card \{[^}]*padding: 14px 10px;/s);
  assert.match(mobile, /\.request-log-card \.request-log-ip \{[^}]*font-size: 16px;[^}]*white-space: nowrap;/s);
  assert.match(mobile, /\.request-log-card-mid \{[^}]*font-size: 14\.5px;/s);
  assert.match(mobile, /\.request-log-card-region \{[^}]*white-space: nowrap;/s);
  assert.match(mobile, /\.request-log-card \.request-log-ip\.is-ipv6 \{[^}]*font-size: 14\.5px;[^}]*overflow: hidden;[^}]*text-overflow: ellipsis;/s);
  assert.match(mobile, /\.request-log-card-ipline \{[^}]*min-width: 0;[^}]*max-width: 100%;/s);
  assert.match(mobile, /\.request-log-card-left \{[^}]*width: 26%;[^}]*flex: 0 0 26%;[^}]*align-items: center;[^}]*text-align: center;/s);
  assert.match(mobile, /\.request-log-card-left \{[^}]*border-right:/s);
  assert.doesNotMatch(mobile, /request-log-card-right/);
  assert.match(mobile, /\.request-log-card-ipline \.request-log-ban-btn,[\s\S]*?margin: 0 0 0 auto;/);
  assert.match(mobile, /\.request-log-card-region \{[^}]*color: #5eb1ef;[^}]*font-size: 13\.5px;[^}]*font-weight: 500;[^}]*text-overflow: ellipsis;/s);
  assert.match(mobile, /td\.request-log-card-cell \{ padding: 4px 10px; \}/);
});

test('dashboard site rows link to site-filtered request logs', () => {
  const dash = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/pages/dashboard.js'), 'utf8');
  assert.match(dash, /data-site-logs="\$\{Number\(s\.id\)\}"/);
  assert.match(dash, /requestLogSetPendingSite\(button\.dataset\.siteLogs\)/);
  assert.match(dash, /Router\.navigate\('request-logs'\)/);
  const logs = fs.readFileSync(path.join(__dirname, '..', 'web/static/js/pages/request-logs.js'), 'utf8');
  assert.match(logs, /id="request-log-site"/);
  assert.match(logs, /<option value="all">全部站点<\/option>/);
  assert.match(logs, /site_id: document\.getElementById\('request-log-site'\)\?\.value \|\| 'all'/);
  assert.match(logs, /function requestLogSetPendingSite\(siteId\)/);
  assert.match(logs, /requestLogPendingSiteId = 'all';/);
  const css = fs.readFileSync(path.join(__dirname, '..', 'web/static/css/style.css'), 'utf8');
  assert.match(dash, /dashboard-site-name-link/);
  assert.doesNotMatch(dash, /dashboard-site-logs-btn/);
  assert.match(dash, /dashboard-site-chevron/);
  assert.match(css, /\.dashboard-site-name-link \{[^}]*color: #5eb1ef;/s);
  assert.match(css, /\.dashboard-site-chevron \{[^}]*position: sticky;[^}]*right: 0;/s);
});
