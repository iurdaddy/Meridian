let requestLogCategoryFilter = 'all';
let requestLogStatusFilter = 'all';
const requestLogCrawlerKey = 'meridian.requestLogs.crawlers';
// UA filter is not persisted: every page load starts at 全部 UA.
try { localStorage.removeItem('meridian.requestLogs.ua'); } catch { /* optional */ }
function requestLogSavedCrawlerMode() {
  try {
    const mode = localStorage.getItem(requestLogCrawlerKey);
    if (['all', 'hide', 'hide_browser'].includes(mode)) return mode;
  } catch { /* Storage may be unavailable in a private tab. */ }
  return 'hide_browser';
}
let requestLogSearchTimer = null;
let requestLogRefreshTimer = null;
let requestLogLoadGeneration = 0;
let requestLogLoading = false;
let requestLogReloadQueued = false;
let currentRenderedLogs = [];
let requestLogUserInteracting = false;
let requestLogDisplaySettings = { node: true, category: true, status: true, client_ip: true, ua: true, upstream_ua: true, backend_address: true, timeline: true };


let requestLogAccessState = { allow: [], block: [] };

function requestLogParseIPv4(value) {
  const parts = String(value || '').trim().split('.');
  if (parts.length !== 4) return null;
  let result = 0;
  for (const part of parts) {
    if (!/^\d{1,3}$/.test(part)) return null;
    const n = Number(part);
    if (n > 255) return null;
    result = result * 256 + n;
  }
  return result;
}

function requestLogParseIPv6(value) {
  let text = String(value || '').trim().toLowerCase();
  if (!text.includes(':')) return null;
  const v4 = text.match(/(\d+\.\d+\.\d+\.\d+)$/);
  if (v4) {
    const n = requestLogParseIPv4(v4[1]);
    if (n === null) return null;
    text = text.slice(0, -v4[1].length) + Math.floor(n / 65536).toString(16) + ':' + (n % 65536).toString(16);
  }
  const halves = text.split('::');
  if (halves.length > 2) return null;
  const parse = part => part === '' ? [] : part.split(':').map(g => /^[0-9a-f]{1,4}$/.test(g) ? parseInt(g, 16) : NaN);
  let groups;
  if (halves.length === 2) {
    const left = parse(halves[0]), right = parse(halves[1]);
    if (left.length + right.length > 7) return null;
    groups = [...left, ...Array(8 - left.length - right.length).fill(0), ...right];
  } else {
    groups = parse(text);
    if (groups.length !== 8) return null;
  }
  if (groups.some(g => Number.isNaN(g))) return null;
  return groups;
}

function requestLogIPMatches(ip, entry) {
  const target = String(entry || '').trim();
  if (!target) return false;
  const [base, prefixText] = target.split('/');
  const ip4 = requestLogParseIPv4(ip), base4 = requestLogParseIPv4(base);
  if (ip4 !== null && base4 !== null) {
    if (prefixText === undefined) return ip4 === base4;
    const prefix = Number(prefixText);
    if (!Number.isInteger(prefix) || prefix < 0 || prefix > 32) return false;
    if (prefix === 0) return true;
    const divisor = 2 ** (32 - prefix);
    return Math.floor(ip4 / divisor) === Math.floor(base4 / divisor);
  }
  const ip6 = requestLogParseIPv6(ip), base6 = requestLogParseIPv6(base);
  if (ip6 && base6) {
    let prefix = 128;
    if (prefixText !== undefined) {
      prefix = Number(prefixText);
      if (!Number.isInteger(prefix) || prefix < 0 || prefix > 128) return false;
    }
    for (let i = 0; i < 8; i++) {
      const bits = Math.max(0, Math.min(16, prefix - i * 16));
      if (!bits) break;
      const mask = (0xffff << (16 - bits)) & 0xffff;
      if ((ip6[i] & mask) !== (base6[i] & mask)) return false;
    }
    return true;
  }
  return String(ip).trim().toLowerCase() === target.toLowerCase();
}

function requestLogIPAccessState(ip, state, nowSeconds) {
  const now = nowSeconds || Math.floor(Date.now() / 1000);
  if ((state?.allow || []).some(entry => requestLogIPMatches(ip, entry))) return 'allow';
  const blocked = (state?.block || []).some(entry => {
    const expires = Number(entry?.expires_at_unix) || 0;
    return (!expires || expires > now) && requestLogIPMatches(ip, entry?.ip_or_cidr);
  });
  return blocked ? 'blocked' : 'none';
}

function requestLogApplyAccessSettings(settings) {
  let block = [];
  try {
    const parsed = JSON.parse(settings?.ip_blocklist || '[]');
    if (Array.isArray(parsed)) block = parsed.filter(entry => entry && entry.ip_or_cidr);
  } catch (_) { block = []; }
  requestLogAccessState = {
    allow: String(settings?.ip_allowlist || '').split(/[\n,]/).map(v => v.trim()).filter(Boolean),
    block,
  };
  requestLogRefreshBanButtons();
}

function requestLogBanButtonHTML(ip) {
  if (!ip || ip === 'hidden' || ip === 'unknown') return '';
  const state = requestLogIPAccessState(ip, requestLogAccessState);
  if (state === 'allow') return '<span class="request-log-allow-tag">白名单</span>';
  if (state === 'blocked') return `<button type="button" class="request-log-ban-btn is-blocked" data-unban-ip="${esc(ip)}" title="点击解除拉黑">已拉黑</button>`;
  return `<button type="button" class="request-log-ban-btn" data-ban-ip="${esc(ip)}">拉黑</button>`;
}

function requestLogRefreshBanButtons() {
  document.querySelectorAll('[data-ban-ip], [data-unban-ip]').forEach(button => {
    const ip = button.dataset.banIp || button.dataset.unbanIp;
    const holder = document.createElement('span');
    holder.innerHTML = requestLogBanButtonHTML(ip);
    if (holder.firstChild) button.replaceWith(holder.firstChild);
  });
}

function requestLogDateOnlyValue(value) {
  if (typeof meridianDateOnlyValue === 'function') return meridianDateOnlyValue(value);
  const date = value instanceof Date ? value : new Date(value);
  const pad = number => String(number).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

function requestLogParseDateOnly(value, endOfDay) {
  if (typeof meridianParseDateOnly === 'function') return meridianParseDateOnly(value, endOfDay);
  const date = new Date(`${value}T${endOfDay ? '23:59:59.999' : '00:00:00'}`);
  return date.getTime();
}

function requestLogFormatDateTime(timestamp) {
  if (typeof meridianFormatDateTime === 'function') return meridianFormatDateTime(timestamp);
  return new Date(Number(timestamp)).toLocaleString('zh-CN', { hour12: false });
}

function requestLogFormatDate(timestamp) {
  if (typeof meridianFormatDate === 'function') return meridianFormatDate(timestamp);
  return new Date(Number(timestamp)).toLocaleDateString('zh-CN');
}

function requestLogApplyDisplaySettings(settings) {
  requestLogDisplaySettings = {
    node: settings?.log_display_node !== false,
    category: settings?.log_display_category !== false,
    status: settings?.log_display_status !== false,
    client_ip: settings?.log_display_client_ip !== false,
    ua: settings?.log_display_ua !== false,
    upstream_ua: settings?.log_display_upstream_ua !== false,
    backend_address: settings?.log_display_backend_address !== false,
    timeline: settings?.log_display_timeline !== false,
  };
  requestLogApplyColumnVisibility();
}

function requestLogApplyColumnVisibility() {
  document.querySelectorAll('[data-log-field="node"]').forEach(node => { node.hidden = !requestLogDisplaySettings.node; });
  document.querySelectorAll('[data-log-field="category"]').forEach(node => { node.hidden = !requestLogDisplaySettings.category; });
  document.querySelectorAll('[data-log-field="status"]').forEach(node => { node.hidden = !requestLogDisplaySettings.status; });
  document.querySelectorAll('[data-log-field="ip"]').forEach(node => { node.hidden = !requestLogDisplaySettings.client_ip; });
  document.querySelectorAll('[data-log-field="ua"]').forEach(node => { node.hidden = !requestLogDisplaySettings.ua; });
  document.querySelectorAll('[data-log-field="upstream-ua"]').forEach(node => { node.hidden = !requestLogDisplaySettings.upstream_ua; });
  document.querySelectorAll('[data-log-field="backend-address"]').forEach(node => { node.hidden = !requestLogDisplaySettings.backend_address; });
  document.querySelectorAll('[data-log-field="timeline"]').forEach(node => { node.hidden = !requestLogDisplaySettings.timeline; });
  // With only a few columns visible the table fits the viewport width
  // (node names wrap in full, IP column is not clipped); with many
  // columns it keeps a readable minimum width and scrolls sideways.
  const visibleColumns = Object.values(requestLogDisplaySettings).filter(Boolean).length;
  const table = document.querySelector ? document.querySelector('.request-log-table') : null;
  if (table) table.classList.toggle('request-log-table-fit', visibleColumns <= 5);
}

function requestLogDateInputValue(date) {
  return requestLogDateOnlyValue(date);
}

function requestLogRangeMilliseconds(fromValue, toValue) {
  const from = requestLogParseDateOnly(fromValue, false);
  const to = requestLogParseDateOnly(toValue, true);
  return {
    from_ms: Number.isFinite(from) ? from : 0,
    to_ms: Number.isFinite(to) ? to : 0,
  };
}

function requestLogCategoryLabel(category) {
  return ({
    playback: '播放信息',
    playback_sync: '播放状态同步',
    video: '视频流',
    stream: '主视频流',
    manifest: '播放清单',
    segment: '媒体分片',
    image: '图片海报',
    metadata: '媒体元数据',
    subtitle: '字幕',
    asset: '静态资源',
    websocket: 'WebSocket',
    api: '常规 API',
    auth: '用户认证',
  })[category] || '—';
}

function requestLogRelativeTime(timestamp, now) {
  if (!Number(timestamp)) return '—';
  const delta = Math.max(0, (now === undefined ? Date.now() : now) - Number(timestamp || 0));
  const seconds = Math.floor(delta / 1000);
  if (seconds < 60) return '刚刚';
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes} 分钟前`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours} 小时前`;
  const days = Math.floor(hours / 24);
  if (days < 30) return `${days} 天前`;
  return requestLogFormatDate(Number(timestamp || 0));
}

function requestLogStatusClass(status) {
  status = Number(status || 0);
  if (status >= 200 && status < 400) return 'request-log-status-ok';
  if (status >= 400 && status < 500) return 'request-log-status-client';
  return 'request-log-status-server';
}

function renderRequestLogs() {
  const page = document.getElementById('page-request-logs');
  requestLogUserInteracting = false;
  const today = Date.now();
  const yesterday = today - 24 * 60 * 60 * 1000;
  requestLogCategoryFilter = 'all';
  requestLogStatusFilter = 'all';

  page.innerHTML = `

    <section class="request-log-controls fade-up">
      <div class="request-log-search-row">
        <div class="request-log-date-range" role="group" aria-label="日期范围">
          <label class="request-log-date-field">
            <span>开始日期</span>
            <input type="date" class="form-input" id="request-log-from" value="${requestLogDateInputValue(yesterday)}">
          </label>
          <span class="request-log-date-separator" aria-hidden="true">至</span>
          <label class="request-log-date-field">
            <span>结束日期</span>
            <input type="date" class="form-input" id="request-log-to" value="${requestLogDateInputValue(today)}">
          </label>
        </div>
        <label class="request-log-search-field">
          <span class="sr-only">搜索日志</span>
          <input type="search" class="form-input" id="request-log-search" placeholder="搜索节点、IP、UA、路径或状态码" autocomplete="off">
          <svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="11" cy="11" r="7"/><line x1="16.5" y1="16.5" x2="21" y2="21"/></svg>
        </label>
      </div>

      <div class="request-log-filter-row">
        <label class="request-log-filter-label" for="request-log-category">资源类别</label>
        <select class="form-select request-log-filter-select" id="request-log-category">
          <option value="all">全部资源</option>
          <option value="playback">播放信息</option>
          <option value="playback_sync">播放状态同步</option>
          <option value="video">视频与流媒体</option>
          <option value="image">图片海报</option>
          <option value="asset">静态资源</option>
          <option value="api">常规 API</option>
          <option value="auth">用户认证</option>
        </select>
      </div>

      <div class="request-log-filter-row">
        <label class="request-log-filter-label" for="request-log-status">状态</label>
        <select class="form-select request-log-filter-select" id="request-log-status">
          <option value="all">全部状态</option>
          <option value="2xx">正常 2xx</option>
          <option value="3xx">正常 3xx</option>
          <option value="4xx">客户端错误 4xx</option>
          <option value="5xx">服务端错误 5xx</option>
        </select>
      </div>

      <div class="request-log-filter-row request-log-source-filter">
        <label class="request-log-filter-label" for="request-log-crawlers">爬虫筛选</label>
        <select class="form-select request-log-filter-select" id="request-log-crawlers">
          <option value="hide_browser">隐藏浏览器与爬虫</option>
          <option value="hide">仅隐藏疑似爬虫</option>
          <option value="only_browser">只看浏览器与爬虫</option>
          <option value="all">全部请求</option>
        </select>
      </div>

      <div class="request-log-filter-row request-log-source-filter">
        <label class="request-log-filter-label" for="request-log-ua">UA 筛选</label>
        <select class="form-select request-log-filter-select" id="request-log-ua">
          <option value="all">全部 UA</option>
          <option value="senplayer">SenPlayer</option>
          <option value="rex">Rex</option>
          <option value="infuse">Infuse</option>
          <option value="vidhub">VidHub</option>
          <option value="hills">Hills</option>
          <option value="yamby">Yamby</option>
          <option value="fileball">Fileball</option>
          <option value="forward">Forward</option>
          <option value="lenna">Lenna</option>
          <option value="eplayerx">EPlayerX</option>
          <option value="capyplayer">CapyPlayer</option>
          <option value="emby">Emby</option>
          <option value="browser">浏览器</option>
          <option value="other">其它</option>
        </select>
      </div>

      <div class="request-log-filter-row request-log-source-filter">
        <label class="request-log-filter-label" for="request-log-exclude">手动排除</label>
        <input type="search" id="request-log-exclude" class="form-input request-log-filter-select"
          placeholder="IP 或 UA 关键词，逗号分隔" autocomplete="off" autocapitalize="none" spellcheck="false" maxlength="256">
      </div>

      <div class="request-log-actions">
        <button type="button" class="request-log-action danger" id="request-cache-clear">
          <svg viewBox="0 0 24 24"><ellipse cx="12" cy="5" rx="8" ry="3"/><path d="M4 5v6c0 1.7 3.6 3 8 3s8-1.3 8-3V5"/><path d="M4 11v6c0 1.7 3.6 3 8 3s8-1.3 8-3v-6"/><line x1="9" y1="10" x2="15" y2="16"/><line x1="15" y1="10" x2="9" y2="16"/></svg>
          清除缓存
        </button>
        <button type="button" class="request-log-action danger" id="request-log-clear">
          <svg viewBox="0 0 24 24"><polyline points="3 6 5 6 21 6"/><path d="M19 6l-1 14H6L5 6"/><path d="M8 6V4h8v2"/></svg>
          清空日志
        </button>
        <button type="button" class="request-log-action" id="request-log-refresh">
          <svg viewBox="0 0 24 24"><polyline points="23 4 23 10 17 10"/><path d="M20.5 15a9 9 0 1 1-2.1-9.4L23 10"/></svg>
          刷新
        </button>
        <span class="request-log-summary" id="request-log-summary">正在读取日志…</span>
      </div>
    </section>

    <section class="request-log-table-card fade-up" aria-label="请求日志列表">
      <div class="request-log-table-scroll">
        <table class="request-log-table">
          <colgroup>
            <col class="request-log-col-time" data-log-field="timeline"><col class="request-log-col-node" data-log-field="node"><col class="request-log-col-category" data-log-field="category"><col class="request-log-col-status" data-log-field="status">
            <col class="request-log-col-ip" data-log-field="ip"><col class="request-log-col-ua" data-log-field="ua"><col class="request-log-col-upstream-ua" data-log-field="upstream-ua"><col class="request-log-col-backend" data-log-field="backend-address">
          </colgroup>
          <thead><tr>
            <th data-log-field="timeline">时间线</th><th data-log-field="node">节点</th><th data-log-field="category">资源类别</th><th data-log-field="status">状态</th><th data-log-field="ip">客户端 IP</th><th data-log-field="ua">客户端 UA</th><th data-log-field="upstream-ua">上游 UA</th><th data-log-field="backend-address">后端地址</th>
          </tr></thead>
          <tbody id="request-log-body">
            <tr><td colspan="8" class="request-log-empty">正在加载…</td></tr>
          </tbody>
        </table>
      </div>
    </section>
  `;

  const categorySelect = document.getElementById('request-log-category');
  if (categorySelect) categorySelect.onchange = event => {
    requestLogCategoryFilter = event.target.value;
    loadRequestLogs();
  };
  const statusSelect = document.getElementById('request-log-status');
  if (statusSelect) statusSelect.onchange = event => {
    requestLogStatusFilter = event.target.value;
    loadRequestLogs();
  };
  const crawlerSelect = document.getElementById('request-log-crawlers');
  const excludeInput = document.getElementById('request-log-exclude');
  if (crawlerSelect) {
    crawlerSelect.value = requestLogSavedCrawlerMode();
    crawlerSelect.onchange = () => {
      // Review-only mode is temporary. Do not reopen the page showing just bots.
      if (crawlerSelect.value !== 'only_browser') {
        try { localStorage.setItem(requestLogCrawlerKey, crawlerSelect.value); } catch { /* optional */ }
      }
      requestLogLoadGeneration++;
      loadRequestLogs();
    };
  }
  const uaSelect = document.getElementById('request-log-ua');
  if (uaSelect) {
    uaSelect.value = 'all';
    uaSelect.onchange = () => {
      requestLogLoadGeneration++;
      loadRequestLogs();
    };
  }
  document.getElementById('request-log-from').onchange = loadRequestLogs;
  document.getElementById('request-log-to').onchange = loadRequestLogs;
  const scheduleSearch = () => {
    requestLogLoadGeneration++;
    if (requestLogSearchTimer) clearTimeout(requestLogSearchTimer);
    requestLogSearchTimer = setTimeout(loadRequestLogs, 300);
  };
  document.getElementById('request-log-search').oninput = scheduleSearch;
  if (excludeInput) excludeInput.oninput = scheduleSearch;
  document.getElementById('request-log-refresh').onclick = loadRequestLogs;
  document.getElementById('request-log-clear').onclick = clearRequestLogs;
  document.getElementById('request-cache-clear').onclick = clearAssetCache;
  if (API.getSystemSettings) API.getSystemSettings().then(settings => {
    if (typeof meridianSetTimezoneName === 'function' && settings?.schedule_timezone) meridianSetTimezoneName(settings.schedule_timezone);
    if (typeof meridianSetTimezoneOffset === 'function') meridianSetTimezoneOffset(settings?.schedule_timezone_offset);
    requestLogApplyDisplaySettings(settings);
    requestLogApplyAccessSettings(settings);
  }).catch(() => requestLogApplyDisplaySettings(null));
  const scroller = document.querySelector ? document.querySelector('.request-log-table-scroll') : null;
  if (scroller) {
    scroller.addEventListener('mouseenter', () => { requestLogUserInteracting = true; });
    scroller.addEventListener('mouseleave', () => { requestLogUserInteracting = false; });
    // Touch devices never fire mouseenter: without this the 5s refresh
    // re-renders 500 rows under the user's finger (and under the ban
    // dialog's backdrop blur, which hangs iOS compositing).
    let touchResumeTimer = null;
    scroller.addEventListener('touchstart', () => {
      requestLogUserInteracting = true;
      if (touchResumeTimer) clearTimeout(touchResumeTimer);
    }, { passive: true });
    scroller.addEventListener('touchend', () => {
      if (touchResumeTimer) clearTimeout(touchResumeTimer);
      touchResumeTimer = setTimeout(() => { requestLogUserInteracting = false; }, 4000);
    }, { passive: true });
  }
  const logBody = document.getElementById('request-log-body');
  if (logBody && logBody.addEventListener) {
    logBody.addEventListener('click', event => {
      const banButton = event.target.closest ? event.target.closest('[data-ban-ip]') : null;
      if (banButton) {
        event.stopPropagation();
        openRequestLogBanDialog(banButton.dataset.banIp);
        return;
      }
      const unbanButton = event.target.closest ? event.target.closest('[data-unban-ip]') : null;
      if (unbanButton) {
        event.stopPropagation();
        openRequestLogUnbanDialog(unbanButton.dataset.unbanIp);
        return;
      }
      const row = event.target.closest ? event.target.closest('tr[data-log-id]') : null;
      if (!row) return;
      const logId = row.dataset.logId;
      const next = row.nextElementSibling;
      if (next && next.classList && next.classList.contains('log-detail-row')) {
        next.remove();
        row.classList.remove('log-row-expanded');
        return;
      }
      document.querySelectorAll('.log-detail-row').forEach(r => r.remove());
      document.querySelectorAll('.log-row-expanded').forEach(r => r.classList.remove('log-row-expanded'));
      const entry = currentRenderedLogs.find(l => String(l.id) === String(logId));
      if (!entry) return;
      row.classList.add('log-row-expanded');
      const detailTr = document.createElement('tr');
      detailTr.className = 'log-detail-row';
      const exactTime = entry.recorded_at_ms ? requestLogFormatDateTime(Number(entry.recorded_at_ms)) : '未写入时间线';
      detailTr.innerHTML = `
        <td colspan="8">
          <div class="log-detail-card">
            <div class="log-detail-header">
              <span class="log-detail-path-badge">${esc(entry.method || 'GET')} ${esc(entry.path || '/')}</span>
              <button type="button" class="log-detail-copy-btn">复制路径</button>
            </div>
            <div class="log-detail-grid">
              <div class="log-detail-item"><span class="log-detail-label">客户端 IP & 地区</span><span class="log-detail-val">${esc(entry.client_ip || '—')} (${esc(entry.client_region || '未知')})</span></div>
              <div class="log-detail-item"><span class="log-detail-label">后端回源目标</span><span class="log-detail-val">${esc(entry.backend_address || '—')}</span></div>
              <div class="log-detail-item"><span class="log-detail-label">精准时间</span><span class="log-detail-val">${esc(exactTime)}</span></div>
              <div class="log-detail-item"><span class="log-detail-label">客户端完整 UA</span><span class="log-detail-val">${esc(entry.user_agent || '—')}</span></div>
              <div class="log-detail-item"><span class="log-detail-label">改写后上游 UA</span><span class="log-detail-val">${esc(entry.upstream_user_agent || '—')}</span></div>
            </div>
          </div>
        </td>
      `;
      detailTr.querySelector?.('.log-detail-copy-btn')?.addEventListener('click', e => {
        e.stopPropagation();
        if (navigator.clipboard) {
          navigator.clipboard.writeText(entry.path || '/').then(() => Toast.success('路径已复制'));
        }
      });
      if (typeof row.after === 'function') row.after(detailTr);
    });
  }
  requestLogWatchCardBreakpoint();
  loadRequestLogs({ showLoading: true });
  if (requestLogRefreshTimer) clearInterval(requestLogRefreshTimer);
  requestLogRefreshTimer = setInterval(() => {
    if (Router.current === 'request-logs' && !requestLogUserInteracting && !document.querySelector('.log-detail-row') && !document.querySelector('.request-log-ban-overlay')) {
      loadRequestLogs({ showLoading: false });
    }
  }, 5000);
}

function stopRequestLogRefresh() {
  requestLogLoadGeneration += 1;
  if (requestLogRefreshTimer) {
    clearInterval(requestLogRefreshTimer);
    requestLogRefreshTimer = null;
  }
  if (requestLogSearchTimer) {
    clearTimeout(requestLogSearchTimer);
    requestLogSearchTimer = null;
  }
  requestLogReloadQueued = false;
  requestLogUserInteracting = false;
}

function setRequestLogActivePill(containerId, activeButton) {
  document.querySelectorAll(`#${containerId} .request-log-pill`).forEach(button => {
    button.classList.toggle('active', button === activeButton);
  });
}

async function loadRequestLogs(options = {}) {
  const body = document.getElementById('request-log-body');
  if (!body) return;
  if (requestLogLoading) {
    requestLogReloadQueued = true;
    return;
  }
  requestLogReloadQueued = false;
  const from = document.getElementById('request-log-from').value;
  const to = document.getElementById('request-log-to').value;
  const range = requestLogRangeMilliseconds(from, to);
  if (!range.from_ms || !range.to_ms || range.from_ms > range.to_ms) {
    Toast.error('请选择有效的日志日期范围');
    return;
  }
  const generation = ++requestLogLoadGeneration;
  const scroller = body.closest('.request-log-table-scroll');
  const previousScrollTop = scroller ? scroller.scrollTop : 0;
  const previousScrollHeight = scroller ? scroller.scrollHeight : 0;
  const preserveViewport = previousScrollTop > 0;
  // Anchor on the first visible row: replacing tbody collapses scrollTop
  // to 0, and height-delta math drifts when rows change size. Restoring
  // by row identity keeps the exact row under the user's eye.
  let anchorLogId = null, anchorOffset = 0;
  if (scroller && preserveViewport) {
    const scrollerTop = scroller.getBoundingClientRect().top;
    for (const row of body.querySelectorAll('tr[data-log-id]')) {
      const rect = row.getBoundingClientRect();
      if (rect.bottom > scrollerTop) { anchorLogId = row.dataset.logId; anchorOffset = rect.top - scrollerTop; break; }
    }
  }
  requestLogLoading = true;
  if (options.showLoading === true && !body.querySelector('tr[data-log-id]')) {
    body.innerHTML = '<tr><td colspan="8" class="request-log-empty">正在加载…</td></tr>';
  }
  try {
    const response = await API.getRequestLogs({
      ...range,
      category: requestLogCategoryFilter,
      status: requestLogStatusFilter,
      crawlers: document.getElementById('request-log-crawlers')?.value || 'hide_browser',
      ua: document.getElementById('request-log-ua')?.value || 'all',
      exclude: document.getElementById('request-log-exclude')?.value.trim() || '',
      q: document.getElementById('request-log-search').value.trim(),
      limit: 500,
    });
    if (generation !== requestLogLoadGeneration || Router.current !== 'request-logs' || !response) return;
    renderRequestLogRows(response.logs || []);
    if (scroller && preserveViewport) {
      const anchorRow = anchorLogId ? body.querySelector(`tr[data-log-id="${anchorLogId}"]`) : null;
      if (anchorRow) {
        const delta = anchorRow.getBoundingClientRect().top - scroller.getBoundingClientRect().top - anchorOffset;
        scroller.scrollTop += delta;
      } else {
        const addedHeight = Math.max(0, scroller.scrollHeight - previousScrollHeight);
        scroller.scrollTop = previousScrollTop + addedHeight;
      }
    }
    const dropped = Number(response.dropped_logs || 0);
    document.getElementById('request-log-summary').textContent = dropped > 0
      ? `显示 ${response.logs.length} 条，繁忙时已丢弃 ${dropped} 条`
      : `显示 ${response.logs.length} 条（最多 500 条）`;
  } catch (error) {
    if (generation !== requestLogLoadGeneration) return;
    if (!body.querySelector('tr[data-log-id]')) {
      body.innerHTML = '<tr><td colspan="8" class="request-log-empty request-log-error">日志读取失败</td></tr>';
    }
    document.getElementById('request-log-summary').textContent = '筛选失败，请检查条件后重试';
    Toast.error(error.message);
  } finally {
    requestLogLoading = false;
    if (requestLogReloadQueued && Router.current === 'request-logs') {
      requestLogReloadQueued = false;
      loadRequestLogs({ showLoading: false });
    }
  }
}

// Phones get compact cards instead of a horizontally scrolling table:
// every field stays fully visible, one entry per card, no sideways drag.
function requestLogIsMobileCards() {
  return typeof window !== 'undefined' && typeof window.matchMedia === 'function'
    && window.matchMedia('(max-width: 768px)').matches;
}

let requestLogCardMediaQuery = null;
function requestLogWatchCardBreakpoint() {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return;
  const mq = window.matchMedia('(max-width: 768px)');
  if (requestLogCardMediaQuery === mq) return;
  requestLogCardMediaQuery = mq;
  const onChange = () => {
    if (Router.current === 'request-logs' && currentRenderedLogs.length) {
      renderRequestLogRows(currentRenderedLogs);
    }
  };
  if (typeof mq.addEventListener === 'function') mq.addEventListener('change', onChange);
  else if (typeof mq.addListener === 'function') mq.addListener(onChange);
}


// Geo display: city only, in Chinese where we have a mapping. The
// backend region string is "Country · Region · City" (api.ip.sb);
// cards and the desktop table show just the city to save space.
// Unknown cities keep their English name; when no city is present
// the Chinese country name is shown instead.
const requestLogCityNamesZH = {
  // China
  Guangzhou: '广州', Shenzhen: '深圳', Shanghai: '上海', Beijing: '北京',
  Hangzhou: '杭州', Chengdu: '成都', Wuhan: '武汉', "Xi'an": '西安', Xian: '西安',
  Nanjing: '南京', Chongqing: '重庆', Tianjin: '天津', Suzhou: '苏州',
  Dongguan: '东莞', Foshan: '佛山', Zhuhai: '珠海', Zhongshan: '中山',
  Huizhou: '惠州', Shantou: '汕头', Xiamen: '厦门', Fuzhou: '福州',
  Quanzhou: '泉州', Ningbo: '宁波', Wenzhou: '温州', Jiaxing: '嘉兴',
  Shaoxing: '绍兴', Jinhua: '金华', Hefei: '合肥', Zhengzhou: '郑州',
  Luoyang: '洛阳', Changsha: '长沙', Nanchang: '南昌', Kunming: '昆明',
  Guiyang: '贵阳', Nanning: '南宁', Haikou: '海口', Sanya: '三亚',
  Lanzhou: '兰州', Xining: '西宁', Yinchuan: '银川', Hohhot: '呼和浩特',
  Urumqi: '乌鲁木齐', Lhasa: '拉萨', Harbin: '哈尔滨', Changchun: '长春',
  Shenyang: '沈阳', Dalian: '大连', Qingdao: '青岛', Jinan: '济南',
  Yantai: '烟台', Weihai: '威海', Shijiazhuang: '石家庄', Taiyuan: '太原',
  Tangshan: '唐山', Baoding: '保定', Handan: '邯郸', Wuxi: '无锡',
  Changzhou: '常州', Nantong: '南通', Xuzhou: '徐州', Yangzhou: '扬州',
  Yancheng: '盐城', Taizhou: '泰州', Zhenjiang: '镇江', Lianyungang: '连云港',
  'Huai\'an': '淮安', Mianyang: '绵阳', Deyang: '德阳', Leshan: '乐山',
  Yibin: '宜宾', Nanchong: '南充', Dazhou: '达州', Zunyi: '遵义',
  Liuzhou: '柳州', Guilin: '桂林', Beihai: '北海', Wuhu: '芜湖',
  Anqing: '安庆', Bengbu: '蚌埠', 'Ma\'anshan': '马鞍山', Fuyang: '阜阳',
  Yichang: '宜昌', Xiangyang: '襄阳', Jingzhou: '荆州', Huanggang: '黄冈',
  Xiaogan: '孝感', Zhuzhou: '株洲', Xiangtan: '湘潭', Hengyang: '衡阳',
  Yueyang: '岳阳', Changde: '常德', Ganzhou: '赣州', Jiujiang: '九江',
  Shangrao: '上饶', Yichun: '宜春', 'Ji\'an': '吉安', Putian: '莆田',
  Zhangzhou: '漳州', Longyan: '龙岩', Sanming: '三明', Nanping: '南平',
  Ningde: '宁德', Jiangmen: '江门', Zhanjiang: '湛江', Maoming: '茂名',
  Zhaoqing: '肇庆', Jieyang: '揭阳', Chaozhou: '潮州', Meizhou: '梅州',
  Heyuan: '河源', Yangjiang: '阳江', Qingyuan: '清远', Shaoguan: '韶关',
  Shanwei: '汕尾', Yunfu: '云浮', Kaifeng: '开封', Xinxiang: '新乡',
  Nanyang: '南阳', Xuchang: '许昌', Pingdingshan: '平顶山', Anyang: '安阳',
  Jiaozuo: '焦作', Shangqiu: '商丘', Zhoukou: '周口', Zhumadian: '驻马店',
  Xinyang: '信阳', Datong: '大同', Yuncheng: '运城', Linfen: '临汾',
  Jinzhong: '晋中', Changzhi: '长治', Xinzhou: '忻州', Jincheng: '晋城',
  Qinhuangdao: '秦皇岛', Zhangjiakou: '张家口', Chengde: '承德',
  Cangzhou: '沧州', Langfang: '廊坊', Hengshui: '衡水', Xingtai: '邢台',
  Linyi: '临沂', Weifang: '潍坊', Jining: '济宁', 'Tai\'an': '泰安',
  Zibo: '淄博', Dongying: '东营', Dezhou: '德州', Liaocheng: '聊城',
  Binzhou: '滨州', Heze: '菏泽', Zaozhuang: '枣庄', Rizhao: '日照',
  Anshan: '鞍山', Fushun: '抚顺', Benxi: '本溪', Dandong: '丹东',
  Jinzhou: '锦州', Yingkou: '营口', Fuxin: '阜新', Liaoyang: '辽阳',
  Panjin: '盘锦', Tieling: '铁岭', Chaoyang: '朝阳', Huludao: '葫芦岛',
  Jilin: '吉林', Siping: '四平', Liaoyuan: '辽源', Tonghua: '通化',
  Baishan: '白山', Songyuan: '松原', Baicheng: '白城', Yanji: '延吉',
  Qiqihar: '齐齐哈尔', Mudanjiang: '牡丹江', Jiamusi: '佳木斯',
  Daqing: '大庆', Jixi: '鸡西', Hegang: '鹤岗', Shuangyashan: '双鸭山',
  YichunCity: '伊春', Qitaihe: '七台河', Heihe: '黑河', Suihua: '绥化',
  Baotou: '包头', Ordos: '鄂尔多斯', Chifeng: '赤峰', Tongliao: '通辽',
  Bayannur: '巴彦淖尔', Ulanqab: '乌兰察布', Hulunbuir: '呼伦贝尔',
  Wuhai: '乌海', Xilinhot: '锡林浩特', Baoji: '宝鸡', Xianyang: '咸阳',
  Weinan: '渭南', 'Yan\'an': '延安', Hanzhong: '汉中', Yulin: '榆林',
  Ankang: '安康', Shangluo: '商洛', Tianshui: '天水', Wuwei: '武威',
  Zhangye: '张掖', Pingliang: '平凉', Jiuquan: '酒泉', Qingyang: '庆阳',
  Dingxi: '定西', Longnan: '陇南', Baiyin: '白银', Jinchang: '金昌',
  Jiayuguan: '嘉峪关', Golmud: '格尔木', Korla: '库尔勒', Aksu: '阿克苏',
  Kashgar: '喀什', Hotan: '和田', Turpan: '吐鲁番', Hami: '哈密',
  Karamay: '克拉玛依', Yining: '伊宁', Shihezi: '石河子', Dali: '大理',
  Lijiang: '丽江', Yuxi: '玉溪', Qujing: '曲靖', Zhaotong: '昭通',
  'Pu\'er': '普洱', Baoshan: '保山', Lincang: '临沧', Chuxiong: '楚雄',
  Honghe: '红河', Wenshan: '文山', Xishuangbanna: '西双版纳',
  // Taiwan / Hong Kong / Macau
  Taipei: '台北', 'Taipei City': '台北', 'New Taipei': '新北',
  'New Taipei City': '新北', Taichung: '台中', Kaohsiung: '高雄',
  Tainan: '台南', Taoyuan: '桃园', Hsinchu: '新竹', Keelung: '基隆',
  Chiayi: '嘉义', Changhua: '彰化', Yunlin: '云林', Nantou: '南投',
  Yilan: '宜兰', Hualien: '花莲', Taitung: '台东', Pingtung: '屏东',
  Miaoli: '苗栗', 'Hong Kong': '香港', Macau: '澳门', Macao: '澳门',
  // Japan / Korea
  Tokyo: '东京', Osaka: '大阪', Chiba: '千叶', Yokohama: '横滨',
  Nagoya: '名古屋', Fukuoka: '福冈', Kyoto: '京都', Kobe: '神户',
  Sapporo: '札幌', Sendai: '仙台', Hiroshima: '广岛', Kitakyushu: '北九州',
  Kawasaki: '川崎', Saitama: '埼玉', Sakai: '堺', Niigata: '新潟',
  Hamamatsu: '浜松', Kumamoto: '熊本', Sagamihara: '相模原',
  Shizuoka: '静冈', Okayama: '冈山', Funabashi: '船桥', Kagoshima: '鹿儿岛',
  Hachioji: '八王子', Utsunomiya: '宇都宫', Matsuyama: '松山',
  Kanazawa: '金泽', Nagasaki: '长崎', Toyama: '富山', Gifu: '岐阜',
  Asahikawa: '旭川', Nara: '奈良', Wakayama: '和歌山', Takamatsu: '高松',
  Oita: '大分', Miyazaki: '宫崎', Nagano: '长野', Fukuyama: '福山',
  Amagasaki: '尼崎', Akita: '秋田', Morioka: '盛冈', Aomori: '青森',
  Seoul: '首尔', Busan: '釜山', Incheon: '仁川', Daegu: '大邱',
  Daejeon: '大田', Gwangju: '光州', Suwon: '水原', Ulsan: '蔚山',
  Seongnam: '城南', Jeju: '济州', 'Jeju City': '济州',
  // Southeast Asia
  Singapore: '新加坡', 'Kuala Lumpur': '吉隆坡', Penang: '槟城',
  'George Town': '槟城', Johor: '新山', 'Johor Bahru': '新山',
  Bangkok: '曼谷', 'Chiang Mai': '清迈', Phuket: '普吉', Pattaya: '芭提雅',
  'Ho Chi Minh City': '胡志明市', Saigon: '胡志明市', Hanoi: '河内',
  'Da Nang': '岘港', Jakarta: '雅加达', Surabaya: '泗水', Bandung: '万隆',
  Manila: '马尼拉', 'Quezon City': '奎松', Cebu: '宿务', Davao: '达沃',
  'Phnom Penh': '金边', Yangon: '仰光', Vientiane: '万象',
  // North America
  Chicago: '芝加哥', 'Los Angeles': '洛杉矶', 'New York': '纽约',
  Seattle: '西雅图', 'San Jose': '圣何塞', 'San Francisco': '旧金山',
  'San Diego': '圣地亚哥', Dallas: '达拉斯', Houston: '休斯顿',
  Austin: '奥斯汀', Phoenix: '凤凰城', Denver: '丹佛', Atlanta: '亚特兰大',
  Miami: '迈阿密', Boston: '波士顿', Washington: '华盛顿',
  'Washington D.C.': '华盛顿', Philadelphia: '费城', Portland: '波特兰',
  'Las Vegas': '拉斯维加斯', Detroit: '底特律', Minneapolis: '明尼阿波利斯',
  'Kansas City': '堪萨斯城', 'Salt Lake City': '盐湖城', Charlotte: '夏洛特',
  Nashville: '纳什维尔', Columbus: '哥伦布', Indianapolis: '印第安纳波利斯',
  Cleveland: '克利夫兰', Pittsburgh: '匹兹堡', Cincinnati: '辛辛那提',
  'St. Louis': '圣路易斯', 'Saint Louis': '圣路易斯', Baltimore: '巴尔的摩',
  Sacramento: '萨克拉门托', 'Oklahoma City': '俄克拉何马城', Tulsa: '塔尔萨',
  Albuquerque: '阿尔伯克基', Tucson: '图森', Fresno: '弗雷斯诺',
  Mesa: '梅萨', Omaha: '奥马哈', Wichita: '威奇托', Arlington: '阿灵顿',
  Tampa: '坦帕', Orlando: '奥兰多', Jacksonville: '杰克逊维尔',
  Raleigh: '罗利', Richmond: '里士满', Buffalo: '布法罗', Rochester: '罗切斯特',
  Ashburn: '阿什本', Fremont: '弗里蒙特', Irvine: '尔湾', Riverside: '河滨',
  'Santa Clara': '圣克拉拉', Sunnyvale: '森尼韦尔', 'Palo Alto': '帕洛阿尔托',
  'Mountain View': '山景城', Cupertino: '库比蒂诺', Redmond: '雷德蒙德',
  Bellevue: '贝尔维尤', 'East Lansing': '东兰辛', Lansing: '兰辛',
  'Ann Arbor': '安娜堡', 'Morgan Hill': '摩根山', Gilroy: '吉尔罗伊',
  Milpitas: '米尔皮塔斯', 'Menlo Park': '门洛帕克', 'Redwood City': '红木城',
  'San Mateo': '圣马特奥', Berkeley: '伯克利', Oakland: '奥克兰',
  Hayward: '海沃德', 'Union City': '联合城', Newark: '纽瓦克',
  Pleasanton: '普莱森顿', Livermore: '利弗莫尔', 'Walnut Creek': '核桃溪',
  Concord: '康科德', 'Santa Cruz': '圣克鲁斯', Monterey: '蒙特雷',
  Salinas: '萨利纳斯', Modesto: '莫德斯托', Stockton: '斯托克顿',
  Bakersfield: '贝克斯菲尔德', 'Santa Barbara': '圣巴巴拉', Oxnard: '奥克斯纳德',
  Ventura: '文图拉', Pasadena: '帕萨迪纳', 'Long Beach': '长滩',
  Anaheim: '阿纳海姆', 'Santa Ana': '圣安娜', 'Huntington Beach': '亨廷顿海滩',
  'Costa Mesa': '科斯塔梅萨', 'Newport Beach': '纽波特海滩', Oceanside: '欧申赛德',
  'Chula Vista': '丘拉维斯塔', Escondido: '埃斯孔迪多', Carlsbad: '卡尔斯巴德',
  Temecula: '特曼库拉', Fontana: '丰塔纳', 'San Bernardino': '圣贝纳迪诺',
  Lancaster: '兰开斯特', Palmdale: '帕姆代尔', 'Santa Clarita': '圣塔克拉丽塔',
  'Thousand Oaks': '千橡', Burbank: '伯班克', Glendale: '格伦代尔',
  Torrance: '托伦斯', Inglewood: '英格尔伍德', 'Santa Rosa': '圣罗莎',
  Toronto: '多伦多', Vancouver: '温哥华',
  Montreal: '蒙特利尔', Calgary: '卡尔加里', Ottawa: '渥太华',
  Edmonton: '埃德蒙顿', Winnipeg: '温尼伯', 'Quebec City': '魁北克',
  Hamilton: '汉密尔顿', 'Mexico City': '墨西哥城', Guadalajara: '瓜达拉哈拉',
  Monterrey: '蒙特雷',
  // Europe
  London: '伦敦', Paris: '巴黎', Frankfurt: '法兰克福', Amsterdam: '阿姆斯特丹',
  Berlin: '柏林', Munich: '慕尼黑', Hamburg: '汉堡', Cologne: '科隆',
  Stuttgart: '斯图加特', 'Düsseldorf': '杜塞尔多夫', Dusseldorf: '杜塞尔多夫',
  Dortmund: '多特蒙德', Essen: '埃森', Leipzig: '莱比锡', Bremen: '不来梅',
  Dresden: '德累斯顿', Hanover: '汉诺威', Nuremberg: '纽伦堡',
  Madrid: '马德里', Barcelona: '巴塞罗那', Valencia: '瓦伦西亚',
  Seville: '塞维利亚', Rome: '罗马', Milan: '米兰', Naples: '那不勒斯',
  Turin: '都灵', Florence: '佛罗伦萨', Venice: '威尼斯', Bologna: '博洛尼亚',
  Vienna: '维也纳', Zurich: '苏黎世', Geneva: '日内瓦', Basel: '巴塞尔',
  Brussels: '布鲁塞尔', Antwerp: '安特卫普', Rotterdam: '鹿特丹',
  'The Hague': '海牙', Utrecht: '乌得勒支', Stockholm: '斯德哥尔摩',
  Gothenburg: '哥德堡', Oslo: '奥斯陆', Bergen: '卑尔根',
  Copenhagen: '哥本哈根', Helsinki: '赫尔辛基', Dublin: '都柏林',
  Lisbon: '里斯本', Porto: '波尔图', Athens: '雅典', Warsaw: '华沙',
  Krakow: '克拉科夫', Prague: '布拉格', Budapest: '布达佩斯',
  Bucharest: '布加勒斯特', Sofia: '索非亚', Zagreb: '萨格勒布',
  Belgrade: '贝尔格莱德', Bratislava: '布拉迪斯拉发', Ljubljana: '卢布尔雅那',
  Tallinn: '塔林', Riga: '里加', Vilnius: '维尔纽斯', Kyiv: '基辅',
  Kiev: '基辅', Moscow: '莫斯科', 'Saint Petersburg': '圣彼得堡',
  'St Petersburg': '圣彼得堡', Minsk: '明斯克', Istanbul: '伊斯坦布尔',
  Ankara: '安卡拉', Izmir: '伊兹密尔', Manchester: '曼彻斯特',
  Birmingham: '伯明翰', Leeds: '利兹', Glasgow: '格拉斯哥',
  Liverpool: '利物浦', Edinburgh: '爱丁堡', Bristol: '布里斯托',
  Sheffield: '谢菲尔德', Newcastle: '纽卡斯尔', Cardiff: '卡迪夫',
  Belfast: '贝尔法斯特', Marseille: '马赛', Lyon: '里昂',
  Toulouse: '图卢兹', Nice: '尼斯', Nantes: '南特', Strasbourg: '斯特拉斯堡',
  Bordeaux: '波尔多', Lille: '里尔',
  // Oceania / Middle East / South Asia / others
  Sydney: '悉尼', Melbourne: '墨尔本', Brisbane: '布里斯班', Perth: '珀斯',
  Adelaide: '阿德莱德', Canberra: '堪培拉', Auckland: '奥克兰',
  Wellington: '惠灵顿', Christchurch: '基督城', Dubai: '迪拜',
  'Abu Dhabi': '阿布扎比', Doha: '多哈', Riyadh: '利雅得', Jeddah: '吉达',
  'Tel Aviv': '特拉维夫', Jerusalem: '耶路撒冷', Mumbai: '孟买',
  Delhi: '德里', 'New Delhi': '新德里', Bangalore: '班加罗尔',
  Bengaluru: '班加罗尔', Hyderabad: '海得拉巴', Chennai: '金奈',
  Kolkata: '加尔各答', Pune: '浦那', Ahmedabad: '艾哈迈达巴德',
  Karachi: '卡拉奇', Lahore: '拉合尔', Islamabad: '伊斯兰堡',
  Dhaka: '达卡', Colombo: '科伦坡', Kathmandu: '加德满都',
  'Sao Paulo': '圣保罗', 'São Paulo': '圣保罗', 'Rio de Janeiro': '里约热内卢',
  'Buenos Aires': '布宜诺斯艾利斯', Santiago: '圣地亚哥', Lima: '利马',
  Bogota: '波哥大', 'Bogotá': '波哥大', Cairo: '开罗', Lagos: '拉各斯',
  Nairobi: '内罗毕', Johannesburg: '约翰内斯堡', 'Cape Town': '开普敦',
  Casablanca: '卡萨布兰卡', Algiers: '阿尔及尔', Tunis: '突尼斯',
  Tehran: '德黑兰', Baghdad: '巴格达', Kabul: '喀布尔',
};

const requestLogCountryNamesZH = {
  China: '中国', Taiwan: '台湾', 'Hong Kong': '香港', Macau: '澳门',
  Macao: '澳门', Japan: '日本', 'South Korea': '韩国', Korea: '韩国',
  Singapore: '新加坡', Malaysia: '马来西亚', Thailand: '泰国',
  Vietnam: '越南', Indonesia: '印度尼西亚', Philippines: '菲律宾',
  Cambodia: '柬埔寨', Myanmar: '缅甸', Laos: '老挝', Brunei: '文莱',
  'United States': '美国', USA: '美国', Canada: '加拿大', Mexico: '墨西哥',
  'United Kingdom': '英国', UK: '英国', Germany: '德国', France: '法国',
  Netherlands: '荷兰', Spain: '西班牙', Italy: '意大利', Austria: '奥地利',
  Switzerland: '瑞士', Belgium: '比利时', Sweden: '瑞典', Norway: '挪威',
  Denmark: '丹麦', Finland: '芬兰', Ireland: '爱尔兰', Portugal: '葡萄牙',
  Greece: '希腊', Poland: '波兰', 'Czech Republic': '捷克', Czechia: '捷克',
  Hungary: '匈牙利', Romania: '罗马尼亚', Bulgaria: '保加利亚',
  Croatia: '克罗地亚', Serbia: '塞尔维亚', Slovakia: '斯洛伐克',
  Slovenia: '斯洛文尼亚', Estonia: '爱沙尼亚', Latvia: '拉脱维亚',
  Lithuania: '立陶宛', Ukraine: '乌克兰', Russia: '俄罗斯',
  Belarus: '白俄罗斯', Turkey: '土耳其', 'Türkiye': '土耳其',
  Australia: '澳大利亚', 'New Zealand': '新西兰',
  'United Arab Emirates': '阿联酋', Qatar: '卡塔尔',
  'Saudi Arabia': '沙特阿拉伯', Israel: '以色列', India: '印度',
  Pakistan: '巴基斯坦', Bangladesh: '孟加拉国', 'Sri Lanka': '斯里兰卡',
  Nepal: '尼泊尔', Brazil: '巴西', Argentina: '阿根廷', Chile: '智利',
  Peru: '秘鲁', Colombia: '哥伦比亚', Egypt: '埃及', Nigeria: '尼日利亚',
  Kenya: '肯尼亚', 'South Africa': '南非', Morocco: '摩洛哥',
  Algeria: '阿尔及利亚', Tunisia: '突尼斯', Iran: '伊朗', Iraq: '伊拉克',
  Afghanistan: '阿富汗', Mongolia: '蒙古', Kazakhstan: '哈萨克斯坦',
  Uzbekistan: '乌兹别克斯坦', Kyrgyzstan: '吉尔吉斯斯坦',
  Tajikistan: '塔吉克斯坦', Turkmenistan: '土库曼斯坦', Georgia: '格鲁吉亚',
  Armenia: '亚美尼亚', Azerbaijan: '阿塞拜疆', Iceland: '冰岛',
  Luxembourg: '卢森堡', Malta: '马耳他', Cyprus: '塞浦路斯',
};

// Region/state names that appear in the middle slot; a two-part
// "Country · Region" string has no city, so the country is shown.
const requestLogRegionNames = new Set([
  'Guangdong', 'Jiangsu', 'Zhejiang', 'Shandong', 'Sichuan', 'Henan',
  'Hebei', 'Hunan', 'Hubei', 'Anhui', 'Fujian', 'Shaanxi', 'Jiangxi',
  'Liaoning', 'Yunnan', 'Guangxi', 'Shanxi', 'Guizhou', 'Heilongjiang',
  'Jilin', 'Inner Mongolia', 'Xinjiang', 'Gansu', 'Hainan', 'Ningxia',
  'Qinghai', 'Tibet', 'Xizang', 'California', 'Texas', 'New York State',
  'Florida', 'Illinois', 'Washington State', 'Virginia', 'Ohio',
  'Georgia State', 'North Carolina', 'Michigan', 'New Jersey',
  'Arizona', 'Massachusetts', 'Tennessee', 'Indiana', 'Missouri',
  'Maryland', 'Wisconsin', 'Colorado', 'Minnesota', 'South Carolina',
  'Alabama', 'Louisiana', 'Kentucky', 'Oregon', 'Oklahoma',
  'Connecticut', 'Utah', 'Iowa', 'Nevada', 'Arkansas', 'Mississippi',
  'Kansas', 'Nebraska', 'Idaho', 'Hawaii', 'Alaska', 'Ontario',
  'Quebec', 'British Columbia', 'Alberta', 'Manitoba', 'Saskatchewan',
  'Bavaria', 'Baden-Wurttemberg', 'Baden-Württemberg',
  'North Rhine-Westphalia', 'Hesse', 'Saxony', 'Lower Saxony',
  'Rhineland-Palatinate', 'England', 'Scotland', 'Wales',
  'New South Wales', 'Victoria', 'Queensland', 'Western Australia',
  'South Australia', 'Tasmania', 'Kanto', 'Kansai', 'Chubu', 'Kyushu',
  'Hokkaido', 'Tohoku', 'Chugoku', 'Shikoku',
]);

function requestLogCityLabel(region) {
  const raw = String(region || '').trim();
  if (!raw) return '未知';
  if (raw === '未知' || raw === '查询中' || raw === '内网/保留地址') return raw;
  const parts = raw.split('·').map(part => part.trim()).filter(Boolean);
  if (!parts.length) return '未知';
  if (parts.length === 1) {
    return requestLogCityNamesZH[parts[0]]
      || requestLogCountryNamesZH[parts[0]] || parts[0];
  }
  if (parts.length >= 3) {
    const city = parts[parts.length - 1];
    return requestLogCityNamesZH[city] || city;
  }
  const second = parts[1];
  if (requestLogCityNamesZH[second]) return requestLogCityNamesZH[second];
  if (requestLogRegionNames.has(second)) {
    return requestLogCountryNamesZH[parts[0]] || parts[0];
  }
  return second;
}

function requestLogCardHTML(entry) {
  const show = requestLogDisplaySettings;
  const status = Number(entry.status_code || 0);
  const recordedAtMS = Number(entry.recorded_at_ms || 0);
  const exactTime = recordedAtMS ? requestLogFormatDateTime(recordedAtMS) : '未写入时间线';
  const requestTitle = `${String(entry.method || 'GET')} ${String(entry.path || '/')}`;

  // Three columns: time + node on the left (20%), details in the
  // middle, a narrow vertical ban button on the right.
  const left = [];
  if (show.timeline) left.push(`<time class="request-log-time"${recordedAtMS ? ` datetime="${new Date(recordedAtMS).toISOString()}"` : ''} title="${esc(exactTime)}">${esc(requestLogRelativeTime(recordedAtMS))}</time>`);
  if (show.node) left.push(`<span class="request-log-card-node">${esc(entry.site_name || '—')}</span>`);

  const lines = [];
  const meta = [];
  if (show.status) meta.push(`<span class="request-log-status ${requestLogStatusClass(status)}">${status || '—'}</span>`);
  if (show.category) meta.push(`<span class="request-log-category">${esc(requestLogCategoryLabel(entry.resource_category))}</span>`);
  if (meta.length) lines.push(`<div class="request-log-card-line">${meta.join('')}</div>`);
  // IP gets its own line pinned to the middle column's left edge, so
  // it sits at the exact same position in every card regardless of
  // badge/category widths.
  if (show.client_ip) {
    const clientIP = String(entry.client_ip || '—');
    const city = esc(requestLogCityLabel(entry.client_region));
    if (clientIP.includes(':')) {
      // IPv6 is too long to share a line with the city: the address
      // gets its own line (smaller, ellipsis as last resort) and the
      // city moves to the following line, so the card never overflows.
      lines.push(`<div class="request-log-card-line request-log-card-ipline is-ipv6"><span class="request-log-ip mono is-ipv6" title="${esc(clientIP)}">${esc(clientIP)}</span></div>`);
      lines.push(`<div class="request-log-card-line request-log-card-regionline"><span class="request-log-card-region">${city}</span></div>`);
    } else {
      lines.push(`<div class="request-log-card-line request-log-card-ipline"><span class="request-log-ip mono">${esc(clientIP)}</span><span class="request-log-card-region">${city}</span></div>`);
    }
  }

  // UA line: identical client/upstream UA shows once; upstream only
  // appears on its own line when it actually differs (rewritten UA).
  const clientUA = String(entry.user_agent || '');
  const upstreamUA = String(entry.upstream_user_agent || '');
  if (show.ua && clientUA) {
    lines.push(`<div class="request-log-card-line request-log-card-ua"><span class="request-log-card-label">客户端</span>${esc(clientUA)}</div>`);
  }
  if (show.upstream_ua && upstreamUA && (upstreamUA !== clientUA || !show.ua)) {
    lines.push(`<div class="request-log-card-line request-log-card-ua"><span class="request-log-card-label">上游</span>${esc(upstreamUA)}</div>`);
  }

  if (show.backend_address && entry.backend_address) {
    lines.push(`<div class="request-log-card-line request-log-card-backend"><span class="request-log-card-label">后端</span><span class="request-log-backend mono">${esc(entry.backend_address)}</span></div>`);
  }

  const ban = show.client_ip ? requestLogBanButtonHTML(entry.client_ip) : '';
  const leftHTML = left.length ? `<div class="request-log-card-left">${left.join('')}</div>` : '';
  const rightHTML = ban ? `<div class="request-log-card-right">${ban}</div>` : '';
  return `
      <tr data-log-id="${esc(entry.id || '')}" title="${esc(requestTitle)}">
        <td colspan="8" class="request-log-card-cell"><div class="request-log-card">${leftHTML}<div class="request-log-card-mid">${lines.join('')}</div>${rightHTML}</div></td>
      </tr>
    `;
}

function renderRequestLogRows(logs) {
  const body = document.getElementById('request-log-body');
  if (!body) return;
  currentRenderedLogs = Array.isArray(logs) ? logs : [];
  if (!logs.length) {
    body.innerHTML = '<tr><td colspan="8" class="request-log-empty">当前条件下暂无日志</td></tr>';
    return;
  }
  if (requestLogIsMobileCards()) {
    body.innerHTML = logs.map(requestLogCardHTML).join('');
    // A horizontal offset retained from the wide-table layout (or
    // restored by the browser) would push the cards' left column
    // off-screen and leave empty space on the right. Cards are
    // full-width, so the scroller must always start at x=0.
    const scroller = typeof body.closest === 'function'
      ? body.closest('.request-log-table-scroll') : null;
    if (scroller) scroller.scrollLeft = 0;
    return;
  }
  body.innerHTML = logs.map(entry => {
    const status = Number(entry.status_code || 0);
    const recordedAtMS = Number(entry.recorded_at_ms || 0);
    const exactTime = recordedAtMS ? requestLogFormatDateTime(recordedAtMS) : '未写入时间线';
    const requestTitle = `${String(entry.method || 'GET')} ${String(entry.path || '/')}`;
    return `
      <tr data-log-id="${esc(entry.id || '')}" title="${esc(requestTitle)}">
        <td data-log-field="timeline"><time class="request-log-time"${recordedAtMS ? ` datetime="${new Date(recordedAtMS).toISOString()}"` : ''} title="${esc(exactTime)}">${esc(requestLogRelativeTime(recordedAtMS))}</time></td>
        <td data-log-field="node"><span class="request-log-node">${esc(entry.site_name || '—')}</span></td>
        <td data-log-field="category"><span class="request-log-category">${esc(requestLogCategoryLabel(entry.resource_category))}</span></td>
        <td data-log-field="status"><span class="request-log-status ${requestLogStatusClass(status)}">${status || '—'}</span></td>
        <td data-log-field="ip"><span class="request-log-ip mono">${esc(entry.client_ip || '—')}</span><small class="request-log-region">${esc(requestLogCityLabel(entry.client_region))}</small>${requestLogBanButtonHTML(entry.client_ip)}</td>
        <td data-log-field="ua"><span class="request-log-ua">${esc(entry.user_agent || '—')}</span></td>
        <td data-log-field="upstream-ua"><span class="request-log-ua">${esc(entry.upstream_user_agent || '—')}</span></td>
        <td data-log-field="backend-address"><span class="request-log-backend mono">${esc(entry.backend_address || '—')}</span></td>
      </tr>
    `;
  }).join('');
  requestLogApplyColumnVisibility();
}

async function clearRequestLogs() {
  if (!confirm('确认清空全部请求日志？该操作不可撤销。')) return;
  try {
    await API.clearRequestLogs();
    Toast.success('请求日志已清空');
    loadRequestLogs();
  } catch (error) {
    Toast.error(error.message);
  }
}

async function clearAssetCache() {
  if (!confirm('确认清除所有站点的图片与静态资源缓存？站点配置和请求日志不会受到影响。')) return;
  try {
    await API.clearAssetCache();
    Toast.success('资产缓存已清除');
  } catch (error) {
    Toast.error(error.message);
  }
}

let requestLogBanSavedScroll = null;

function requestLogCaptureBanScroll() {
  const scroller = document.querySelector('.request-log-table-scroll');
  requestLogBanSavedScroll = {
    windowY: window.scrollY || 0,
    scrollerTop: scroller ? scroller.scrollTop : 0,
    scrollerLeft: scroller ? scroller.scrollLeft : 0,
  };
  // Keep auto-refresh paused through the dialog and a grace period after
  // it closes, so the list never re-renders under the dialog or jumps
  // right after confirm/cancel.
  requestLogUserInteracting = true;
}

function closeRequestLogBanOverlay(overlay) {
  if (!overlay || overlay.dataset.scrollLockReleased) return;
  overlay.dataset.scrollLockReleased = '1';
  overlay.remove();
  document.documentElement.classList.remove('ban-dialog-open');
  document.body.classList.remove('ban-dialog-open');
  // Restore exact positions instantly: cancel/confirm must leave the
  // user on the same row, not back at the top of the list.
  const saved = requestLogBanSavedScroll;
  requestLogBanSavedScroll = null;
  if (saved) {
    const scroller = document.querySelector('.request-log-table-scroll');
    if (scroller) { scroller.scrollTop = saved.scrollerTop; scroller.scrollLeft = saved.scrollerLeft; }
    window.scrollTo({ top: saved.windowY, left: 0, behavior: 'instant' });
  }
  setTimeout(() => { if (!document.querySelector('.request-log-ban-overlay')) requestLogUserInteracting = false; }, 6000);
}

// Mount a ban/unban overlay with buttons already wired, a light scroll
// lock (no body position:fixed), and an overlay-tap escape hatch. Any
// failure cleans up and toasts instead of leaving a frozen overlay.
function requestLogMountBanOverlay(overlay) {
  overlay.addEventListener('click', event => { if (event.target === overlay) closeRequestLogBanOverlay(overlay); });
  overlay.addEventListener('touchmove', event => {
    if (event.target === overlay) event.preventDefault();
  }, { passive: false });
  requestLogCaptureBanScroll();
  document.documentElement.classList.add('ban-dialog-open');
  document.body.classList.add('ban-dialog-open');
  document.body.appendChild(overlay);
}

function openRequestLogBanDialog(ip) {
  try {
  closeRequestLogBanOverlay(document.querySelector('.request-log-ban-overlay'));
  const overlay = document.createElement('div');
  overlay.className = 'request-log-ban-overlay';
  overlay.innerHTML = `<div class="request-log-ban-dialog" role="dialog" aria-label="拉黑 IP">
    <h3>拉黑 ${esc(ip)}</h3>
    <p>拉黑后该 IP 访问 Emby 站点和后台面板都会被拒绝，白名单里的 IP 不受影响。</p>
    <label class="settings-field"><span>拉黑时长</span><div><select class="form-select" id="request-log-ban-duration">
      <option value="3600">1 小时</option><option value="86400">1 天</option>
      <option value="604800">7 天</option><option value="0" selected>永久</option>
    </select></div></label>
    <div class="settings-save-bar">
      <button type="button" class="telegram-btn" id="request-log-ban-cancel">取消</button>
      <button type="button" class="telegram-btn danger danger-filled" id="request-log-ban-confirm">确认拉黑</button>
    </div>
  </div>`;
  overlay.querySelector('#request-log-ban-cancel').onclick = () => closeRequestLogBanOverlay(overlay);
  overlay.querySelector('#request-log-ban-confirm').onclick = async () => {
    const button = overlay.querySelector('#request-log-ban-confirm');
    button.disabled = true;
    try {
      const duration = Number(overlay.querySelector('#request-log-ban-duration').value) || 0;
      await API.blockIP({ ip, duration_seconds: duration, note: '请求日志一键拉黑' });
      requestLogAccessState.block = requestLogAccessState.block.filter(entry => entry.ip_or_cidr !== ip);
      requestLogAccessState.block.push({ ip_or_cidr: ip, expires_at_unix: duration ? Math.floor(Date.now() / 1000) + duration : 0, note: '请求日志一键拉黑', created_at: Math.floor(Date.now() / 1000) });
      requestLogRefreshBanButtons();
      Toast.success(`已拉黑 ${ip}`);
      closeRequestLogBanOverlay(overlay);
    } catch (error) {
      Toast.error('拉黑失败：' + error.message);
      button.disabled = false;
    }
  };
  requestLogMountBanOverlay(overlay);
  } catch (error) {
    document.querySelectorAll('.request-log-ban-overlay').forEach(el => el.remove());
    document.documentElement.classList.remove('ban-dialog-open');
    document.body.classList.remove('ban-dialog-open');
    Toast.error('打开拉黑弹窗失败：' + error.message);
  }
}

function openRequestLogUnbanDialog(ip) {
  try {
  closeRequestLogBanOverlay(document.querySelector('.request-log-ban-overlay'));
  const covering = requestLogAccessState.block.filter(entry => {
    const expires = Number(entry.expires_at_unix) || 0;
    return (!expires || expires > Math.floor(Date.now() / 1000)) && requestLogIPMatches(ip, entry.ip_or_cidr);
  });
  const viaRange = covering.some(entry => String(entry.ip_or_cidr).includes('/'));
  const overlay = document.createElement('div');
  overlay.className = 'request-log-ban-overlay';
  overlay.innerHTML = `<div class="request-log-ban-dialog" role="dialog" aria-label="解除拉黑">
    <h3>解除拉黑 ${esc(ip)}？</h3>
    <p>${viaRange ? '这个 IP 是被网段规则拉黑的，解除会同时移除整条网段规则。' : '解除后该 IP 可以重新访问 Emby 站点和后台面板。'}</p>
    <div class="settings-save-bar">
      <button type="button" class="telegram-btn" id="request-log-unban-cancel">取消</button>
      <button type="button" class="telegram-btn primary" id="request-log-unban-confirm">确认解除</button>
    </div>
  </div>`;
  overlay.querySelector('#request-log-unban-cancel').onclick = () => closeRequestLogBanOverlay(overlay);
  overlay.querySelector('#request-log-unban-confirm').onclick = async () => {
    const button = overlay.querySelector('#request-log-unban-confirm');
    button.disabled = true;
    try {
      const settings = await API.getSystemSettings();
      let entries = [];
      try { entries = JSON.parse(settings.ip_blocklist || '[]'); } catch (_) { entries = []; }
      settings.ip_blocklist = JSON.stringify((Array.isArray(entries) ? entries : []).filter(entry => !requestLogIPMatches(ip, entry?.ip_or_cidr)));
      await API.saveSystemSettings(settings);
      requestLogApplyAccessSettings(settings);
      Toast.success(`已解除拉黑 ${ip}`);
      closeRequestLogBanOverlay(overlay);
    } catch (error) {
      Toast.error('解除失败：' + error.message);
      button.disabled = false;
    }
  };
  requestLogMountBanOverlay(overlay);
  } catch (error) {
    document.querySelectorAll('.request-log-ban-overlay').forEach(el => el.remove());
    document.documentElement.classList.remove('ban-dialog-open');
    document.body.classList.remove('ban-dialog-open');
    Toast.error('打开解除弹窗失败：' + error.message);
  }
}
