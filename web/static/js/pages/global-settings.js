// Global settings pages
let globalSettingsCache = null;
let globalSettingsSection = 'system-ui';
let globalSettingsLoadGeneration = 0;
let settingsDirty = false;
let settingsSnapshot = '';

const SETTINGS_SECTIONS = ['system-ui', 'domains', 'access', 'logs', 'updates'];
const EGRESS_TABS = ['routes', 'nodes', 'assign'];

// Deep link: #global-settings/<section>, so a refresh or a shared
// link lands on the same settings sub-page. 出口线路 is its own
// top-level page since .119 (#egress[/<tab>]).
function settingsHashFor(section = globalSettingsSection) {
  return 'global-settings/' + section;
}

function applySettingsHash() {
  const [section] = (typeof Router !== 'undefined' && Router.subpath) || [];
  if (SETTINGS_SECTIONS.includes(section)) globalSettingsSection = section;
}

// Snapshot of every control in the current settings form, used to mark
// unsaved changes. Sections without a 保存设置 bar (egress, updates)
// save through their own buttons and never count as dirty here.
function settingsFormSnapshot(page) {
  const content = page && page.querySelector('.settings-content');
  if (!content || !content.querySelector('#settings-save')) return null;
  const parts = [];
  content.querySelectorAll('input, select, textarea').forEach(control => {
    if (['access-block-ip', 'access-block-note', 'access-block-duration', 'domain-tag-entry'].includes(control.id)) return;
    parts.push(control.id + '=' + (control.type === 'checkbox' ? String(control.checked) : control.value));
  });
  content.querySelectorAll('.settings-choice button.active').forEach(button => {
    parts.push('choice=' + button.dataset.settingChoice);
  });
  if (globalSettingsSection === 'access') parts.push('blocklist=' + JSON.stringify(accessBlockEntries));
  return parts.join('\n');
}

function refreshSettingsDirty(page = document.getElementById('page-global-settings')) {
  const snapshot = settingsFormSnapshot(page);
  settingsDirty = snapshot !== null && settingsSnapshot !== '' && snapshot !== settingsSnapshot;
  const button = page && page.querySelector('#settings-save');
  if (button) button.classList.toggle('is-dirty', settingsDirty);
  const hint = page && page.querySelector('#settings-dirty-hint');
  if (hint) hint.hidden = !settingsDirty;
  const navItem = page && page.querySelector(`[data-settings-section="${globalSettingsSection}"]`);
  if (navItem) navItem.classList.toggle('has-unsaved', settingsDirty);
  return settingsDirty;
}

function bindSettingsDirty(page) {
  settingsSnapshot = settingsFormSnapshot(page) || '';
  settingsDirty = false;
  refreshSettingsDirty(page);
  const content = page && page.querySelector('.settings-content');
  if (!content || content._dirtyBound) return;
  content._dirtyBound = true;
  const onEdit = () => refreshSettingsDirty(page);
  content.addEventListener('input', onEdit);
  content.addEventListener('change', onEdit);
  content.addEventListener('click', onEdit);
  if (!window._settingsBeforeUnloadBound) {
    window._settingsBeforeUnloadBound = true;
    window.addEventListener('beforeunload', event => {
      if (settingsDirty) { event.preventDefault(); event.returnValue = ''; }
    });
  }
}

async function confirmLeaveSettings() {
  if (!settingsDirty) return true;
  return confirmDialog({ title: '未保存的修改', body: '当前设置有未保存的修改，离开将丢失这些修改。确定离开吗？', confirmText: '离开', danger: true });
}

function applySystemUISettings(settings) {
  if (!settings) return;
  if (typeof meridianSetTimezoneName === 'function' && settings.schedule_timezone) meridianSetTimezoneName(settings.schedule_timezone);
  if (typeof meridianSetTimezoneOffset === 'function') meridianSetTimezoneOffset(settings.schedule_timezone_offset);
  document.documentElement.style.setProperty('--ui-radius', '24px');
}

async function loadAppliedSystemSettings() {
  try {
    const settings = await API.getSystemSettings();
    if (settings) {
      globalSettingsCache = settings;
      applySystemUISettings(settings);
    }
  } catch (_) {}
}

function globalSettingsNav(active) {
  const button = (id, label) => `<button type="button" class="settings-nav-item ${active === id ? 'active' : ''}" data-settings-section="${id}">${label}</button>`;
  return `<aside class="settings-section-nav">
    ${button('system-ui', '系统设置')}${button('domains', '多域名绑定')}${button('access', '访问控制')}${button('logs', '日志设置')}${button('updates', '版本更新')}
    <a href="#settings-tls" class="settings-nav-item ${active === 'tls' ? 'active' : ''}">TLS 设置</a>
    <a href="#telegram-report" class="settings-nav-item ${active === 'telegram' ? 'active' : ''}">Telegram Bot</a>
    <a href="#backup-restore" class="settings-nav-item ${active === 'backup' ? 'active' : ''}">备份与恢复</a>
  </aside>`;
}

function backupPasswordField(id, label) {
  return `<label class="settings-field"><span>${label}</span><div class="secret-input-wrap"><input class="form-input" id="${id}" type="password" minlength="6" maxlength="128" autocomplete="new-password" placeholder="至少 6 个字符">${secretToggleButton(id, label)}</div></label>`;
}

function renderBackupRestore() {
  const page = document.getElementById('page-backup-restore');
  if (!page) return;
  page.innerHTML = `<div class="settings-layout fade-up">${globalSettingsNav('backup')}<main class="settings-content backup-restore-content">
    <section class="settings-panel"><header><h2>数据备份</h2><b>密码加密</b></header>
      <p class="settings-panel-help">包含站点、账户、流量、日志、全局设置与 Telegram 配置；不含缓存与部署密钥。</p>
      <div class="settings-grid">${backupPasswordField('backup-password', '备份密码')}${backupPasswordField('backup-password-confirm', '确认备份密码')}</div>
      <div class="backup-strength" aria-live="polite"><span>密码强度</span><span class="backup-strength-track"><span class="backup-strength-fill" id="backup-strength-fill" style="display:block"></span></span><strong id="backup-strength-label">未填写</strong></div>
      <p class="settings-panel-help">建议至少 12 个字符，混合字母、数字和符号；密码只用于加密这份备份，服务器不保存。</p>
      ${settingsCheck('backup-include-tls', '包含 TLS 设置与证书', false, '勾选后包含域名、端口、证书和 ACME 账户；恢复时会覆盖目标服务器的 TLS 配置。')}
      <div class="settings-alert settings-alert-danger" role="alert">备份含账户和凭据，请妥善保管；忘记备份密码将无法恢复。</div>
      <div class="settings-save-bar"><button class="telegram-btn primary" type="button" id="backup-download">下载加密备份</button></div>
    </section>
    <section class="settings-panel"><header><h2>备份历史</h2><b>最近 50 次</b></header>
      <p class="settings-panel-help">只记录在本机创建的备份（时间、大小、是否含 TLS），备份文件本身保存在你下载的位置，服务器不留副本。</p>
      <ul class="backup-history-list" id="backup-history-list"><li>正在读取…</li></ul>
    </section>
    <section class="settings-panel backup-restore-danger"><header><h2>数据恢复</h2><b>自动重启</b></header>
      <p class="settings-panel-help">恢复会覆盖当前数据并重启；备份未含 TLS 时保留现有证书。</p>
      <div class="settings-grid">
        <label class="settings-field"><span>Meridian 备份文件</span><div>${filePickerHTML('restore-file', '.mrbak,application/octet-stream')}</div></label>
        ${backupPasswordField('restore-password', '备份密码')}
      </div>
      <label class="settings-field backup-confirm-field"><span>输入“恢复”确认</span><div><input class="form-input" id="restore-confirm" type="text" autocomplete="off" placeholder="恢复"></div><small>恢复前建议先备份当前数据。</small></label>
      <div class="settings-alert settings-alert-danger" role="alert">恢复后当前登录失效，需用备份中的管理员账号重新登录。</div>
      <div class="settings-save-bar"><button class="telegram-btn danger" type="button" id="backup-restore-submit">校验并恢复</button></div>
    </section>
  </main></div>`;
  bindGlobalSettingsNav(page);
  bindSecretToggles(page);
  bindFilePickers(page);
  document.getElementById('backup-download').onclick = downloadMeridianBackup;
  document.getElementById('backup-restore-submit').onclick = restoreMeridianBackup;
  const passwordInput = document.getElementById('backup-password');
  if (passwordInput) passwordInput.addEventListener('input', () => updateBackupStrength(passwordInput.value));
  loadBackupHistory();
}

function backupPasswordStrength(password) {
  const value = String(password || '');
  if (!value) return { score: 0, label: '未填写', cls: '' };
  let score = 0;
  if (value.length >= 6) score++;
  if (value.length >= 12) score++;
  if (/[a-z]/.test(value) && /[A-Z]/.test(value)) score++;
  if (/\d/.test(value)) score++;
  if (/[^A-Za-z0-9]/.test(value)) score++;
  if (value.length >= 20) score++;
  const label = value.length < 6 ? '太短（至少 6 个字符）' : score <= 2 ? '弱' : score <= 4 ? '中' : '强';
  return { score, label, cls: score <= 2 ? '' : score <= 4 ? 'is-weak' : 'is-good' };
}

function updateBackupStrength(password) {
  const fill = document.getElementById('backup-strength-fill');
  const label = document.getElementById('backup-strength-label');
  if (!fill || !label) return;
  const strength = backupPasswordStrength(password);
  fill.style.width = Math.round(strength.score / 6 * 100) + '%';
  fill.className = 'backup-strength-fill ' + strength.cls;
  label.textContent = strength.label;
}

async function loadBackupHistory() {
  const list = document.getElementById('backup-history-list');
  if (!list || !API.getBackupHistory) return;
  try {
    const entries = await API.getBackupHistory();
    if (!list.isConnected) return;
    if (!entries || !entries.length) {
      list.innerHTML = '<li>暂无备份记录，在上方创建第一份备份后会显示在这里。</li>';
      return;
    }
    list.innerHTML = entries.map(entry => `<li><strong>${esc(backupHistoryTimeLabel(entry.created_at))}</strong><span>${formatBytes(entry.size_bytes || 0)}</span><span>${entry.include_tls ? '含 TLS' : '不含 TLS'}</span>${entry.app_version ? `<span class="mono">${esc(entry.app_version)}</span>` : ''}</li>`).join('');
  } catch (error) {
    if (list.isConnected) list.innerHTML = `<li>读取备份历史失败：${esc(error.message)}</li>`;
  }
}

function backupHistoryTimeLabel(value) {
  const raw = String(value || '').trim();
  if (!raw) return '';
  // SQLite CURRENT_TIMESTAMP is UTC without a zone suffix. Parse it as
  // UTC epoch first, then format in the configured panel timezone;
  // displaying the raw string would be eight hours behind in UTC+8.
  const normalized = /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/.test(raw)
    ? raw.replace(' ', 'T') + 'Z' : raw;
  const timestamp = Date.parse(normalized);
  if (!Number.isFinite(timestamp)) return raw;
  return typeof meridianFormatDateTime === 'function'
    ? meridianFormatDateTime(timestamp)
    : new Date(timestamp).toISOString().slice(0, 19).replace('T', ' ');
}

function backupFilename(disposition) {
  const match = String(disposition || '').match(/filename="?([^";]+)"?/i);
  return match ? match[1] : `meridian-backup-${new Date().toISOString().slice(0, 10)}.mrbak`;
}

async function downloadMeridianBackup() {
  const password = document.getElementById('backup-password').value;
  const confirmation = document.getElementById('backup-password-confirm').value;
  if (password.length < 6) return Toast.error('备份密码至少需要 6 个字符');
  if (password !== confirmation) return Toast.error('两次输入的备份密码不一致');
  const button = document.getElementById('backup-download');
  button.disabled = true;
  button.textContent = '正在创建备份…';
  try {
    const result = await API.exportBackup(password, document.getElementById('backup-include-tls').checked);
    if (!result) return;
    const url = URL.createObjectURL(result.blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = backupFilename(result.disposition);
    document.body.appendChild(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    Toast.success('加密备份已创建，请妥善保存');
    loadBackupHistory();
  } catch (error) {
    Toast.error(error.message);
  } finally {
    if (button.isConnected) {
      button.disabled = false;
      button.textContent = '下载加密备份';
    }
  }
}

async function restoreMeridianBackup() {
  const fileInput = document.getElementById('restore-file');
  const password = document.getElementById('restore-password').value;
  const confirmation = document.getElementById('restore-confirm').value.trim();
  if (!fileInput.files || !fileInput.files[0]) return Toast.error('请选择 Meridian 备份文件');
  if (password.length < 6) return Toast.error('请输入正确的备份密码');
  if (confirmation !== '恢复') return Toast.error('请输入“恢复”确认操作');
  const button = document.getElementById('backup-restore-submit');
  button.disabled = true;
  button.textContent = '正在校验备份…';
  try {
    const result = await API.restoreBackup(fileInput.files[0], password, confirmation);
    if (!result) return;
    Toast.success(result.message || '恢复已开始，Meridian 正在重启');
    button.textContent = '正在重启…';
    setTimeout(() => window.location.reload(), 5000);
  } catch (error) {
    Toast.error(error.message);
    button.disabled = false;
    button.textContent = '校验并恢复';
  }
}

function settingsNumber(id, label, value, min, max, unit, help) {
  const rangeHint = `可填 ${min}–${max} ${unit}`;
  const hint = help ? `${help}（${rangeHint}）` : rangeHint;
  return `<label class="settings-field"><span>${label}</span><div><input class="form-input" id="${id}" type="number" min="${min}" max="${max}" step="1" inputmode="numeric" required value="${value}"><em>${unit}</em></div><small>${hint}</small></label>`;
}

function settingsText(id, label, value, placeholder, help) {
  const safe = String(value || '').replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;');
  return `<label class="settings-field"><span>${label}</span><div><input class="form-input" id="${id}" type="text" autocomplete="off" spellcheck="false" placeholder="${placeholder}" value="${safe}"></div>${help ? `<small>${help}</small>` : ''}</label>`;
}

function settingsSecretText(id, label, value, placeholder, help) {
  const safe = String(value || '').replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;');
  return `<label class="settings-field"><span>${label}</span><div class="secret-input-wrap"><input class="form-input" id="${id}" type="password" autocomplete="off" spellcheck="false" placeholder="${placeholder}" value="${safe}">${secretToggleButton(id, label)}</div>${help ? `<small>${help}</small>` : ''}</label>`;
}

function trafficResetDaySelect(value) {
  const selected = Number(value);
  const options = ['<option value="0">不重置（累计流量）</option>'];
  for (let day = 1; day <= 31; day++) options.push(`<option value="${day}" ${selected === day ? 'selected' : ''}>每月 ${day} 日</option>`);
  if (selected === 0) options[0] = '<option value="0" selected>不重置（累计流量）</option>';
  return `<label class="settings-field"><span>流量周期</span><div><select class="form-select settings-reset-select" id="setting-traffic-reset-day">${options.join('')}</select></div><small>短月按最后一天重置；选择不重置时使用累计流量。</small></label>`;
}

const COMMON_TIMEZONES = [
  ['UTC', 'UTC'], ['Asia/Shanghai', '中国标准时间（上海）'], ['Asia/Tokyo', '日本标准时间（东京）'], ['Asia/Seoul', '韩国标准时间（首尔）'],
  ['Asia/Singapore', '新加坡标准时间'], ['Asia/Hong_Kong', '香港时间'], ['Asia/Bangkok', '曼谷时间'], ['Asia/Kolkata', '印度标准时间'], ['Asia/Dubai', '海湾标准时间'],
  ['Europe/London', '英国时间（含夏令时）'], ['Europe/Paris', '中欧时间（含夏令时）'], ['Europe/Berlin', '德国时间（含夏令时）'], ['Europe/Moscow', '莫斯科时间'],
  ['America/New_York', '美国东部时间（含夏令时）'], ['America/Chicago', '美国中部时间（含夏令时）'], ['America/Denver', '美国山地时间（含夏令时）'], ['America/Los_Angeles', '美国太平洋时间（含夏令时）'],
  ['Australia/Sydney', '澳大利亚东部时间（含夏令时）'], ['Pacific/Auckland', '新西兰时间（含夏令时）'],
];

function timezoneSelect(value, legacyOffset) {
  const selected = String(value || 'Asia/Shanghai');
  const numericOffset = Number(legacyOffset);
  const offset = Number.isFinite(numericOffset) ? Math.trunc(numericOffset) : 480;
  const options = COMMON_TIMEZONES.map(([name, label]) => `<option value="${name}" ${name === selected ? 'selected' : ''}>${label} · ${name}</option>`);
  return `<label class="settings-field"><span>时区</span><div><select class="form-select" id="setting-schedule-timezone">${options.join('')}</select><input type="hidden" id="setting-schedule-timezone-offset" value="${offset}"></div><small>用于流量重置、日志时间和定时通知。</small></label>`;
}

function settingsCheck(id, label, checked, help, sensitive) {
  return `<label class="settings-check${sensitive ? ' is-sensitive' : ''}"><input id="${id}" type="checkbox" ${checked ? 'checked' : ''}><span class="settings-check-copy"><strong>${label}${sensitive ? '<span class="settings-sensitive-badge">敏感</span>' : ''}</strong>${help ? `<small>${help}</small>` : ''}</span></label>`;
}

function settingsRange(id, label, value, min, max, step, unit, help) {
  return `<label class="settings-range"><span>${label}</span><div><input id="${id}" type="range" min="${min}" max="${max}" step="${step}" value="${value}"><output id="${id}-value">${value} ${unit}</output></div>${help ? `<small>${help}</small>` : ''}</label>`;
}

function renderGlobalSettings() {
  const page = document.getElementById('page-global-settings');
  if (!page) return;
  applySettingsHash();
  if (typeof Router !== 'undefined' && Router.replaceHash) Router.replaceHash(settingsHashFor());
  page.innerHTML = `<div class="settings-layout fade-up">${globalSettingsNav(globalSettingsSection)}<main class="settings-content">${loadingSkeletonHTML('正在读取设置…')}</main></div>`;
  bindGlobalSettingsNav(page);
  if (globalSettingsCache) paintGlobalSettings(page);
  loadGlobalSettings(page);
}

function scrollSettingsNavToActive(root = document) {
  const nav = root.querySelector('.settings-section-nav');
  const active = nav && nav.querySelector('.settings-nav-item.active');
  if (!nav || !active || nav.scrollWidth <= nav.clientWidth) return;
  const navRect = nav.getBoundingClientRect();
  const itemRect = active.getBoundingClientRect();
  nav.scrollLeft += itemRect.left - navRect.left - (nav.clientWidth - itemRect.width) / 2;
}

function bindGlobalSettingsNav(root = document) {
  bindFieldValidation(root);
  scrollSettingsNavToActive(root);
  if (typeof requestAnimationFrame === 'function') requestAnimationFrame(() => scrollSettingsNavToActive(root));
  root.querySelectorAll('[data-settings-section]').forEach(button => {
    button.onclick = () => {
      button.blur();
      const section = button.dataset.settingsSection;
      if (Router.current === 'global-settings' && section === globalSettingsSection) return;
      // Hash navigation: Router confirms unsaved edits and the URL
      // keeps the section across refresh.
      Router.navigate(settingsHashFor(section));
    };
  });
}

async function loadGlobalSettings(page = document.getElementById('page-global-settings')) {
  const generation = ++globalSettingsLoadGeneration;
  try {
    globalSettingsCache = await API.getSystemSettings();
    if (generation !== globalSettingsLoadGeneration || Router.current !== 'global-settings' || !globalSettingsCache || !page) return;
    applySystemUISettings(globalSettingsCache);
    if (!settingsDirty) paintGlobalSettings(page);
  } catch (error) {
    if (generation !== globalSettingsLoadGeneration || Router.current !== 'global-settings' || !page) return;
    if (globalSettingsCache) return;
    const content = page.querySelector('.settings-content');
    if (content) content.innerHTML = `<div class="settings-loading request-log-error">读取设置失败：${esc(error.message)}</div>`;
  }
}

function paintGlobalSettings(page = document.getElementById('page-global-settings')) {
  if (!globalSettingsCache || !page) return;
  const nav = page.querySelector('.settings-section-nav');
  if (nav) nav.outerHTML = globalSettingsNav(globalSettingsSection);
  bindGlobalSettingsNav(page);
  const content = page.querySelector('.settings-content');
  if (!content) return;
  content.innerHTML = globalSettingsSection === 'updates' ? renderUpdateSettings() : globalSettingsSection === 'logs'
    ? renderLogSettingsForm(globalSettingsCache)
    : globalSettingsSection === 'domains'
      ? renderDomainBindingForm(globalSettingsCache)
      : globalSettingsSection === 'access'
        ? renderAccessControlForm(globalSettingsCache)
        : renderSystemUIForm(globalSettingsCache);
  bindUpdateSettings(page);
  bindAccessControl(page);
  bindDomainBinding(page);
  if (globalSettingsSection === 'logs') loadLogStats(page);
  const saveButton = page.querySelector('#settings-save');
  if (saveButton) saveButton.onclick = saveGlobalSettings;
  bindSettingsDirty(page);
  page.querySelectorAll('[data-setting-choice]').forEach(button => {
    button.onclick = () => {
      const group = button.closest('.settings-choice');
      group.querySelectorAll('button').forEach(item => item.classList.toggle('active', item === button));
    };
  });
}

function renderSystemUIForm(s) {
  return `<section class="settings-panel settings-panel-narrow"><header><h2>流量与时间</h2></header>
    <span class="settings-label">计费方向</span><div class="settings-choice" id="traffic-billing-mode-choice"><button data-setting-choice="outbound" class="${s.traffic_billing_mode === 'outbound' ? 'active' : ''}">单向（仅下载）</button><button data-setting-choice="bidirectional" class="${s.traffic_billing_mode !== 'outbound' ? 'active' : ''}">双向（下载 + 上传）</button></div>
    <div class="settings-grid settings-system-fields">
    ${settingsNumber('setting-global-traffic-quota', '全局流量额度', (Number(s.global_traffic_quota) || 0) / 1073741824, 0, 8388607, 'GB', '0 为不限；所有站点共享，达额后拒绝新请求。建议预留其他流量。')}
    ${trafficResetDaySelect(s.traffic_reset_day == null ? 1 : s.traffic_reset_day)}
    ${timezoneSelect(s.schedule_timezone, s.schedule_timezone_offset)}
    </div>
  </section>${settingsSaveBar()}`;
}

function renderDomainBindingForm(s) {
  return `<section class="settings-panel settings-panel-narrow"><header><h2>多域名绑定</h2></header>
    <p class="settings-panel-help">绑定的域名与后台面板域名共用同一套路径后缀：绑 example.com 后，example.com/msky 与面板域名/msky 是同一个站。可绑多个，留空关闭，保存后立即生效。</p>
    <div class="settings-alert" role="alert">只能按「域名/后缀」访问，不能整站给某个 Emby 站；域名须先解析或反代到本面板端口，且不能与面板域名、站点域名重复。</div>
    <div class="settings-grid settings-system-fields">
    <label class="settings-field"><span>绑定的入口域名</span><div>
      <div class="domain-tag-input" id="domain-tag-input">
        <span id="domain-tags"></span>
        <input class="domain-tag-entry" id="domain-tag-entry" type="text" autocomplete="off" autocapitalize="none" spellcheck="false" placeholder="输入域名后回车添加，如 emby.example.com" aria-label="添加绑定域名">
      </div>
      <input type="hidden" id="setting-path-ingress-hosts" value="${esc(s.path_ingress_hosts || '')}">
    </div><small>回车或逗号添加一个域名，点 × 删除；最多 16 个。粘贴多个域名会自动拆分。</small></label>
    ${settingsCheck('setting-path-ingress-panel', '同时开放后台面板', !!s.path_ingress_panel, '打开后绑定域名根路径可进面板登录页，等于多开一个面板入口；带后缀仍进对应 Emby 站。不需要就保持关闭。', true)}
    ${settingsCheck('setting-path-ingress-cert', '申请证书时包含绑定域名', !!s.path_ingress_cert, '申请/续期证书时一并包含上面绑定的域名。')}
    </div>
    <div class="settings-save-bar"><button type="button" class="telegram-btn" id="domain-dns-check">检测 DNS 解析</button></div>
    <p class="settings-panel-help" id="domain-dns-hint">检测从本服务器查询每个绑定域名的解析结果，确认已指向本机或反代入口；走 CDN/优选时显示的是 CDN 地址，属正常。</p>
    <div class="settings-alert" role="alert">绑定域名的 DNS 不在同一个 Cloudflare 账号时，不要打开「申请证书时包含绑定域名」，否则证书申请会失败。</div>
    <div id="domain-binding-preview" class="domain-binding-preview" aria-live="polite"></div>
  </section>${settingsSaveBar()}`;
}

// Live per-domain validation + how each bound domain will resolve.
function domainBindingPreviewHTML(raw, panelOpen) {
  const items = parseDomainList(raw);
  if (!items.length) return '<p class="settings-preview-empty">未绑定域名：路径后缀站点只能通过后台面板域名访问。</p>';
  const rows = items.map(item => item.error && !item.duplicate
    ? `<li class="is-invalid"><span class="mono">${esc(item.value)}</span><span>${esc(item.error)}</span></li>`
    : `<li><span class="mono">https://${esc(item.host)}/&lt;后缀&gt;</span><span>${item.duplicate ? '重复，保存时自动去重' : '进对应 Emby 站'}${panelOpen ? '；根路径进后台面板' : '；根路径不开放面板'}</span><span class="domain-dns-result" data-domain-dns="${esc(item.host)}"></span></li>`).join('');
  const valid = items.filter(item => !item.error || item.duplicate).length;
  return `<p class="settings-preview-count">共 ${items.length} 个域名，${valid} 个可用${items.length > 16 ? '；超过上限 16 个' : ''}</p><ul class="settings-preview-list">${rows}</ul>`;
}

function bindDomainBinding(page) {
  const input = page.querySelector('#setting-path-ingress-hosts');
  const preview = page.querySelector('#domain-binding-preview');
  if (!input || !preview) return;
  const panelToggle = page.querySelector('#setting-path-ingress-panel');
  const tagBox = page.querySelector('#domain-tags');
  const entry = page.querySelector('#domain-tag-entry');
  const hosts = () => parseDomainList(input.value).map(item => item.value);
  const renderTags = () => {
    if (!tagBox) return;
    tagBox.innerHTML = parseDomainList(input.value).map((item, index) =>
      `<span class="domain-tag${item.error && !item.duplicate ? ' is-invalid' : ''}" title="${esc(item.error || item.host)}">${esc(item.value)}<button type="button" class="domain-tag-remove" data-domain-tag-remove="${index}" aria-label="删除 ${esc(item.value)}">×</button></span>`).join(' ');
    tagBox.querySelectorAll('[data-domain-tag-remove]').forEach(button => {
      button.onclick = () => {
        const list = hosts();
        list.splice(Number(button.dataset.domainTagRemove), 1);
        setHosts(list);
      };
    });
  };
  const refresh = () => {
    renderTags();
    preview.innerHTML = domainBindingPreviewHTML(input.value, !!(panelToggle && panelToggle.checked));
    const items = parseDomainList(input.value);
    const invalid = items.find(item => item.error && !item.duplicate);
    if (entry) setFieldError(entry, invalid ? `「${invalid.value}」${invalid.error}` : items.length > 16 ? '最多绑定 16 个域名' : '');
  };
  const setHosts = list => {
    input.value = list.join(', ');
    input.dispatchEvent(new Event('input', { bubbles: true }));
    refresh();
  };
  const addEntry = () => {
    const raw = entry.value.trim();
    if (!raw) return;
    const additions = raw.split(/[,;\s]+/).filter(Boolean);
    entry.value = '';
    setHosts([...hosts(), ...additions]);
  };
  if (entry) {
    entry.addEventListener('keydown', event => {
      if (event.key === 'Enter' || event.key === ',') { event.preventDefault(); addEntry(); }
      else if (event.key === 'Backspace' && !entry.value) {
        const list = hosts();
        if (list.length) { list.pop(); setHosts(list); }
      }
    });
    entry.addEventListener('blur', addEntry);
    entry.addEventListener('paste', event => {
      const text = (event.clipboardData || window.clipboardData)?.getData('text') || '';
      if (/[,;\s]/.test(text.trim())) {
        event.preventDefault();
        entry.value = text;
        addEntry();
      }
    });
  }
  const tagInput = page.querySelector('#domain-tag-input');
  if (tagInput && entry) tagInput.addEventListener('click', event => {
    if (event.target === tagInput || event.target === tagBox) entry.focus();
  });
  if (panelToggle) panelToggle.addEventListener('change', refresh);
  const dnsButton = page.querySelector('#domain-dns-check');
  if (dnsButton) dnsButton.onclick = async () => {
    const valid = parseDomainList(input.value).filter(item => !item.error).map(item => item.host);
    if (!valid.length) return Toast.error('先添加至少一个有效域名再检测');
    dnsButton.disabled = true;
    dnsButton.textContent = '检测中…';
    valid.forEach(host => {
      const cell = preview.querySelector(`[data-domain-dns="${CSS.escape(host)}"]`);
      if (cell) { cell.textContent = 'DNS 检测中…'; cell.className = 'domain-dns-result'; }
    });
    try {
      const results = await API.resolveDomains(valid);
      let okCount = 0;
      (results || []).forEach(result => {
        const cell = preview.querySelector(`[data-domain-dns="${CSS.escape(result.host)}"]`);
        if (!cell) return;
        if (result.error) {
          cell.textContent = 'DNS：' + result.error;
          cell.className = 'domain-dns-result is-bad';
        } else {
          okCount++;
          cell.textContent = `DNS：${result.cname ? 'CNAME ' + result.cname + ' → ' : ''}${(result.addresses || []).join('、')}`;
          cell.className = 'domain-dns-result is-ok';
        }
      });
      Toast.success(`DNS 检测完成：${okCount}/${valid.length} 个域名有解析记录`);
    } catch (error) {
      Toast.error('DNS 检测失败：' + error.message);
    } finally {
      if (dnsButton.isConnected) { dnsButton.disabled = false; dnsButton.textContent = '检测 DNS 解析'; }
    }
  };
  refresh();
}

function renderLogSettingsForm(s) {
  return `<section class="settings-panel settings-panel-narrow"><header><h2>日志占用</h2></header>
    <div class="log-stats-grid" id="log-stats-grid" aria-live="polite">
      <div class="log-stat"><strong>—</strong><span>日志条数</span></div>
      <div class="log-stat"><strong>—</strong><span>日志占用（约）</span></div>
      <div class="log-stat"><strong>—</strong><span>数据库文件</span></div>
      <div class="log-stat"><strong>—</strong><span>最早一条</span></div>
    </div>
    <p class="settings-panel-help" id="log-stats-note" style="margin-top:10px">正在读取日志占用…</p>
  </section>
  <section class="settings-panel settings-panel-narrow"><header><h2>日志设置</h2></header>
    ${settingsCheck('setting-log-enabled', '开启日志记录与查询', s.log_enabled)}
    ${settingsCheck('setting-report-hide-crawlers', 'Telegram 日报隐藏浏览器与疑似爬虫', s.report_hide_crawlers !== false, '仅影响客户端排名。请求总数、流量和原始日志保持不变。')}
    <span class="settings-label">日志写入模式</span><div class="settings-choice" id="log-level-choice"><button data-setting-choice="info" class="${s.log_level === 'info' ? 'active' : ''}">INFO（常规记录）</button><button data-setting-choice="error" class="${s.log_level === 'error' ? 'active' : ''}">ERROR（仅异常错误）</button></div>
  </section>
  <section class="settings-panel settings-panel-narrow"><header><h2>日志保留</h2></header>
    <div class="settings-grid">
      ${settingsNumber('setting-log-retention', '保存周期', s.log_retention_days, 1, 365, '天', '超过设定天数的历史记录将被自动清理。')}
    </div>
  </section>
  <section class="settings-panel settings-panel-narrow"><header><h2>记录请求类别</h2></header>
    <div class="settings-check-grid">
      ${settingsCheck('setting-write-playback', '播放与串流信息', s.log_write_playback !== false)}
      ${settingsCheck('setting-write-video', '主视频流与分片', s.log_write_video !== false)}
      ${settingsCheck('setting-write-api', '常规系统与 API', s.log_write_api !== false)}
      ${settingsCheck('setting-write-auth', '用户认证登录', s.log_write_auth !== false)}
      ${settingsCheck('setting-write-asset', '前端与静态资源', s.log_write_asset !== false)}
    </div>
  </section>
  <details class="settings-panel settings-advanced-details" style="margin-top:14px;cursor:pointer;">
    <summary style="font-size:.88rem;font-weight:600;color:var(--white-87);padding:4px 0;">高级日志设置</summary>
    <div style="margin-top:16px;">
      <h3 style="font-size:12px;margin:12px 0 8px;color:var(--white-60);">高级存储队列参数</h3>
      <div class="settings-grid">
        ${settingsNumber('setting-log-batch', '单批写入大小', s.log_batch_size, 1, 100, '条')}
        ${settingsNumber('setting-log-retries', '写入重试次数', s.log_retry_count, 0, 10, '次')}
        ${settingsNumber('setting-log-backoff', '重试退避', s.log_retry_backoff_ms, 0, 5000, 'ms')}
      </div>
      <h3 style="font-size:12px;margin:16px 0 8px;color:var(--white-60);">更多请求类别</h3>
      <div class="settings-check-grid">
        ${settingsCheck('setting-write-image', '图片海报', s.log_write_image === true)}
        ${settingsCheck('setting-write-metadata', '媒体元数据', s.log_write_metadata === true)}
        ${settingsCheck('setting-write-subtitle', '字幕文件', s.log_write_subtitle !== false)}
        ${settingsCheck('setting-write-websocket', 'WebSocket 长连接', s.log_write_websocket !== false)}
      </div>
      <div class="settings-two-column" style="margin-top:16px;">
        <div style="background:rgba(255,255,255,0.03);padding:14px;border-radius:12px;">
          <h4 style="font-size:12px;margin:0 0 10px;color:var(--white-87);">写入数据库的字段</h4>
          <div class="settings-check-grid">
            ${settingsCheck('setting-write-node', '节点', s.log_write_node !== false)}
            ${settingsCheck('setting-write-status', '状态码', s.log_write_status !== false)}
            ${settingsCheck('setting-write-ip', '客户端 IP', s.log_write_client_ip !== false)}
            ${settingsCheck('setting-write-ua', '客户端 UA', s.log_write_ua !== false)}
            ${settingsCheck('setting-write-backend-address', '后端地址', s.log_write_backend_address !== false)}
            ${settingsCheck('setting-write-category', '资源类别', s.log_write_category !== false)}
            ${settingsCheck('setting-write-upstream-ua', '上游 UA', s.log_write_upstream_ua !== false)}
            ${settingsCheck('setting-write-timeline', '时间线', s.log_write_timeline !== false)}
          </div>
        </div>
        <div style="background:rgba(255,255,255,0.03);padding:14px;border-radius:12px;">
          <h4 style="font-size:12px;margin:0 0 10px;color:var(--white-87);">日志列表展示的列</h4>
          <div class="settings-check-grid">
            ${settingsCheck('setting-display-node', '节点', s.log_display_node !== false)}
            ${settingsCheck('setting-display-status', '状态码', s.log_display_status !== false)}
            ${settingsCheck('setting-display-ip', '客户端 IP', s.log_display_client_ip !== false)}
            ${settingsCheck('setting-display-ua', '客户端 UA', s.log_display_ua !== false)}
            ${settingsCheck('setting-display-backend-address', '后端地址', s.log_display_backend_address !== false)}
            ${settingsCheck('setting-display-category', '资源类别', s.log_display_category !== false)}
            ${settingsCheck('setting-display-upstream-ua', '上游 UA', s.log_display_upstream_ua !== false)}
            ${settingsCheck('setting-display-timeline', '时间线', s.log_display_timeline !== false)}
          </div>
        </div>
      </div>
    </div>
  </details>
  ${settingsSaveBar()}`;
}

async function loadLogStats(page) {
  const grid = page.querySelector('#log-stats-grid');
  const note = page.querySelector('#log-stats-note');
  if (!grid || !API.getLogStats) return;
  try {
    const stats = await API.getLogStats();
    if (!grid.isConnected) return;
    const oldest = stats.oldest_ms ? meridianFormatDateTime(stats.oldest_ms) : '暂无日志';
    grid.innerHTML = `
      <div class="log-stat"><strong>${formatNumber(stats.count || 0)}</strong><span>日志条数</span></div>
      <div class="log-stat"><strong>${formatBytes(stats.approx_bytes || 0)}</strong><span>日志占用（约，含索引）</span></div>
      <div class="log-stat"><strong>${stats.db_bytes ? formatBytes(stats.db_bytes) : '—'}</strong><span>数据库文件（含 WAL）</span></div>
      <div class="log-stat"><strong style="font-size:13px">${esc(oldest)}</strong><span>最早一条</span></div>`;
    if (note) note.textContent = `保存周期到期后自动清理旧日志；占用为估算值，清理后文件空间由 SQLite 复用。${stats.dropped ? `本次运行已丢弃 ${formatNumber(stats.dropped)} 条写入失败的日志。` : ''}`;
  } catch (error) {
    if (note && note.isConnected) note.textContent = '读取日志占用失败：' + error.message;
  }
}

function settingsSaveBar() { return '<div class="settings-save-bar settings-save-bar-dirty"><span class="settings-dirty-hint" id="settings-dirty-hint" hidden>● 有未保存修改</span><button class="telegram-btn primary" type="button" id="settings-save">保存设置</button></div>'; }

function activeSettingChoice(id, fallback) {
  const active = document.querySelector(`#${id} button.active`);
  return active ? active.dataset.settingChoice : fallback;
}

function numericSetting(id, fallback) {
  const input = document.getElementById(id);
  return input ? Number(input.value) : fallback;
}

function checkedSetting(id, fallback) {
  const input = document.getElementById(id);
  return input ? input.checked : fallback;
}

async function saveGlobalSettings() {
  const button = document.getElementById('settings-save');
  if (button.disabled || !validateFields(document.getElementById('page-global-settings'))) return;
  if (globalSettingsSection === 'domains') {
    const input = document.getElementById('setting-path-ingress-hosts');
    const items = parseDomainList(input ? input.value : '');
    const invalid = items.find(item => item.error && !item.duplicate);
    const entry = document.getElementById('domain-tag-entry') || input;
    if (invalid) return rejectField(entry, `「${invalid.value}」${invalid.error}`);
    if (items.length > 16) return rejectField(entry, '最多绑定 16 个域名');
  }
  if (globalSettingsSection === 'access') {
    const allowlist = document.getElementById('setting-ip-allowlist');
    const items = parseIPList(allowlist ? allowlist.value : '');
    const invalid = items.find(item => item.error);
    if (invalid) return rejectField(allowlist, `第 ${invalid.line} 行「${invalid.value}」${invalid.error}`);
    if (items.length > 256) return rejectField(allowlist, '白名单最多 256 条');
    const geoExtra = document.getElementById('setting-geo-extra');
    const badCode = parseGeoCodes(geoExtra ? geoExtra.value : '').find(item => item.error);
    if (badCode) return rejectField(geoExtra, `「${badCode.value}」${badCode.error}`);
    const geoMode = document.getElementById('setting-geo-mode')?.value || 'off';
    const geoTotal = new Set([
      ...[...document.querySelectorAll('[data-geo-country]:checked')].map(input => input.dataset.geoCountry),
      ...parseGeoCodes(geoExtra ? geoExtra.value : '').map(item => item.code),
    ]).size;
    if (geoMode !== 'off' && geoTotal === 0) return Toast.error('开启地区限制时至少选择一个地区');
  }
  const s = { ...globalSettingsCache };
  if (globalSettingsSection === 'system-ui') {
    s.traffic_billing_mode = activeSettingChoice('traffic-billing-mode-choice', s.traffic_billing_mode || 'bidirectional');
    s.traffic_reset_day = numericSetting('setting-traffic-reset-day', s.traffic_reset_day == null ? 1 : s.traffic_reset_day);
    s.global_traffic_quota = Math.round(numericSetting('setting-global-traffic-quota', (Number(s.global_traffic_quota) || 0) / 1073741824) * 1073741824);
    const timezoneInput = document.getElementById('setting-schedule-timezone');
    s.schedule_timezone = timezoneInput ? timezoneInput.value : (s.schedule_timezone || 'Asia/Shanghai');
    s.schedule_timezone_offset = numericSetting('setting-schedule-timezone-offset', s.schedule_timezone_offset);
  } else if (globalSettingsSection === 'access') {
    s.ip_allowlist = document.getElementById('setting-ip-allowlist')?.value.trim() || '';
    s.ip_blocklist = JSON.stringify(accessBlockEntries);
    s.geo_restriction_mode = document.getElementById('setting-geo-mode')?.value || 'off';
    const codes = [...document.querySelectorAll('[data-geo-country]:checked')].map(input => input.dataset.geoCountry);
    const extra = (document.getElementById('setting-geo-extra')?.value || '').split(/[\s,;]+/).filter(Boolean);
    s.geo_countries = [...new Set([...codes, ...extra.map(code => code.toUpperCase())])].join(',');
    s.auto_ban_panel_enabled = checkedSetting('setting-auto-ban-enabled', s.auto_ban_panel_enabled !== false);
    s.auto_ban_panel_threshold = numericSetting('setting-auto-ban-threshold', s.auto_ban_panel_threshold || 5);
    s.auto_ban_panel_window_minutes = numericSetting('setting-auto-ban-window', s.auto_ban_panel_window_minutes || 10);
    s.auto_ban_panel_minutes = numericSetting('setting-auto-ban-minutes', s.auto_ban_panel_minutes || 60);
  } else if (globalSettingsSection === 'domains') {
    const pathHostsInput = document.getElementById('setting-path-ingress-hosts');
    if (pathHostsInput) s.path_ingress_hosts = pathHostsInput.value.trim();
    s.path_ingress_panel = checkedSetting('setting-path-ingress-panel', !!s.path_ingress_panel);
    s.path_ingress_cert = checkedSetting('setting-path-ingress-cert', !!s.path_ingress_cert);
  } else {
    s.log_enabled = checkedSetting('setting-log-enabled', s.log_enabled);
    s.report_hide_crawlers = checkedSetting('setting-report-hide-crawlers', s.report_hide_crawlers !== false);
    s.log_level = activeSettingChoice('log-level-choice', s.log_level);
    s.log_retention_days = numericSetting('setting-log-retention', s.log_retention_days);
    s.log_batch_size = numericSetting('setting-log-batch', s.log_batch_size);
    s.log_retry_count = numericSetting('setting-log-retries', s.log_retry_count);
    s.log_retry_backoff_ms = numericSetting('setting-log-backoff', s.log_retry_backoff_ms);
    s.log_write_image = checkedSetting('setting-write-image', false);
    s.log_write_playback = checkedSetting('setting-write-playback', true);
    s.log_write_metadata = checkedSetting('setting-write-metadata', false);
    s.log_write_video = checkedSetting('setting-write-video', true);
    s.log_write_subtitle = checkedSetting('setting-write-subtitle', true);
    s.log_write_asset = checkedSetting('setting-write-asset', true);
    s.log_write_websocket = checkedSetting('setting-write-websocket', true);
    s.log_write_api = checkedSetting('setting-write-api', true);
    s.log_write_auth = checkedSetting('setting-write-auth', true);
    s.log_write_node = checkedSetting('setting-write-node', true);
    s.log_write_category = checkedSetting('setting-write-category', true);
    s.log_write_status = checkedSetting('setting-write-status', true);
    s.log_write_client_ip = checkedSetting('setting-write-ip', true);
    s.log_write_colo = checkedSetting('setting-write-colo', s.log_write_colo);
    s.log_write_ua = checkedSetting('setting-write-ua', true);
    s.log_write_upstream_ua = checkedSetting('setting-write-upstream-ua', true);
    s.log_write_backend_address = checkedSetting('setting-write-backend-address', true);
    s.log_write_timeline = checkedSetting('setting-write-timeline', true);
    s.log_display_client_ip = checkedSetting('setting-display-ip', true);
    s.log_display_colo = checkedSetting('setting-display-colo', s.log_display_colo);
    s.log_display_ua = checkedSetting('setting-display-ua', true);
    s.log_display_upstream_ua = checkedSetting('setting-display-upstream-ua', true);
    s.log_display_backend_address = checkedSetting('setting-display-backend-address', true);
    s.log_display_node = checkedSetting('setting-display-node', true);
    s.log_display_category = checkedSetting('setting-display-category', true);
    s.log_display_status = checkedSetting('setting-display-status', true);
    s.log_display_timeline = checkedSetting('setting-display-timeline', true);
    // Search mode is intentionally kept at its server default; the log page uses one simple search box.
  }
  button.disabled = true;
  button.textContent = '保存中…';
  try {
    globalSettingsCache = await API.saveSystemSettings(s);
    applySystemUISettings(globalSettingsCache);
    Toast.success('全局设置已保存');
    paintGlobalSettings(document.getElementById('page-global-settings'));
  } catch (error) {
    Toast.error('保存失败：' + error.message);
  } finally {
    if (button.isConnected) {
      button.disabled = false;
      button.textContent = '保存设置';
      refreshSettingsDirty();
    }
  }
}


const GEO_COMMON_COUNTRIES = [['CN', '大陆'], ['TW', '台湾'], ['HK', '香港'], ['MO', '澳门'], ['JP', '日本'], ['KR', '韩国'], ['SG', '新加坡'], ['US', '美国']];
let accessBlockEntries = [];
let accessBlockSearch = '';

function parseAccessBlocklist(raw) {
  try {
    const entries = JSON.parse(raw || '[]');
    return Array.isArray(entries) ? entries.filter(entry => entry && entry.ip_or_cidr) : [];
  } catch (_) { return []; }
}

function accessBlockTimeLabel(unixSeconds) {
  const timestamp = Number(unixSeconds) * 1000;
  if (!Number.isFinite(timestamp) || timestamp <= 0) return '—';
  if (typeof meridianFormatDateTime === 'function') {
    const formatted = meridianFormatDateTime(timestamp);
    const currentYear = meridianFormatDateTime(Date.now()).slice(0, 4);
    return formatted.startsWith(currentYear + '-') ? formatted.slice(5, 16) : formatted.slice(0, 16);
  }
  const d = new Date(timestamp);
  const pad = n => String(n).padStart(2, '0');
  const year = d.getFullYear() === new Date().getFullYear() ? '' : d.getFullYear() + '-';
  return `${year}${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function accessBlockExpiryLabel(entry) {
  const expires = Number(entry.expires_at_unix) || 0;
  if (!expires) return '永久';
  return `至 ${accessBlockTimeLabel(expires)}`;
}

function accessBlockSourceLabel(entry) {
  if (entry.source === 'auto_ban') return ['自动拉黑', true];
  if (entry.source === 'log') return ['请求日志', false];
  if (entry.source === 'manual') return ['手动添加', false];
  // Entries created before source tracking: infer from the note.
  if (String(entry.note || '').includes('自动拉黑')) return ['自动拉黑', true];
  if (String(entry.note || '').includes('请求日志')) return ['请求日志', false];
  return ['手动添加', false];
}

function accessBlockCreatedLabel(entry) {
  const created = Number(entry.created_at) || 0;
  if (!created) return '—';
  return accessBlockTimeLabel(created);
}

function renderAccessBlockRows() {
  if (!accessBlockEntries.length) return '<p class="access-empty">黑名单为空，也可以在请求日志里点「拉黑」添加。</p>';
  const keyword = accessBlockSearch.trim().toLowerCase();
  const visible = accessBlockEntries
    .map((entry, index) => ({ entry, index }))
    .filter(({ entry }) => !keyword
      || String(entry.ip_or_cidr).toLowerCase().includes(keyword)
      || String(entry.note || '').toLowerCase().includes(keyword)
      || accessBlockSourceLabel(entry)[0].includes(keyword));
  if (!visible.length) return `<p class="access-empty">没有匹配「${esc(accessBlockSearch.trim())}」的黑名单条目。</p>`;
  const rows = visible.map(({ entry, index }) => {
    const [source, isAuto] = accessBlockSourceLabel(entry);
    return `<tr class="access-block-row">
    <td class="mono" title="${esc(entry.ip_or_cidr)}">${esc(entry.ip_or_cidr)}</td>
    <td class="access-block-note-cell" title="${esc(entry.note || '')}">${esc(entry.note || '—')}</td>
    <td>${esc(accessBlockCreatedLabel(entry))}</td>
    <td>${esc(accessBlockExpiryLabel(entry))}</td>
    <td><span class="access-source-badge${isAuto ? ' is-auto' : ''}">${source}</span></td>
    <td><button type="button" class="access-unblock-btn" data-access-unblock="${index}">解除</button></td>
  </tr>`;
  }).join('');
  return `<div class="access-block-table-wrap"><table class="access-block-table">
    <thead><tr><th>IP / 网段</th><th>备注（归属）</th><th>拉黑时间</th><th>到期</th><th>来源</th><th>操作</th></tr></thead>
    <tbody>${rows}</tbody></table></div>`;
}

const ACCESS_SECTION_STATE_KEY = 'meridian.accessSections.v1';
function accessSectionOpen(key, defaultOpen) {
  try {
    const state = JSON.parse(localStorage.getItem(ACCESS_SECTION_STATE_KEY) || '{}');
    if (typeof state[key] === 'boolean') return state[key];
  } catch (_) { /* storage optional */ }
  return defaultOpen;
}
function saveAccessSectionOpen(key, open) {
  try {
    const state = JSON.parse(localStorage.getItem(ACCESS_SECTION_STATE_KEY) || '{}');
    state[key] = open;
    localStorage.setItem(ACCESS_SECTION_STATE_KEY, JSON.stringify(state));
  } catch (_) { /* storage optional */ }
}

// Collapsible access-control section: header carries a one-line summary so a
// collapsed section still shows its current setting.
function accessSection(key, title, summary, body, defaultOpen) {
  const open = accessSectionOpen(key, defaultOpen);
  return `<section class="settings-panel access-panel${open ? '' : ' is-collapsed'}" data-access-section="${key}">
    <button type="button" class="access-section-head" data-access-toggle="${key}" aria-expanded="${open}">
      <h2>${title}</h2>
      <span class="access-section-summary" data-access-summary="${key}">${esc(summary)}</span>
      <span class="access-section-chevron" aria-hidden="true">›</span>
    </button>
    <div class="access-section-body">${body}</div>
  </section>`;
}

function renderAccessControlForm(s) {
  accessBlockEntries = parseAccessBlocklist(s.ip_blocklist);
  const selected = new Set(String(s.geo_countries || '').split(',').map(code => code.trim().toUpperCase()).filter(Boolean));
  const commonCodes = new Set(GEO_COMMON_COUNTRIES.map(([code]) => code));
  const extra = [...selected].filter(code => !commonCodes.has(code)).join(', ');
  const mode = s.geo_restriction_mode || 'off';
  const allowCount = String(s.ip_allowlist || '').split('\n').map(line => line.trim()).filter(Boolean).length;
  const geoSummary = mode === 'off' ? '关闭'
    : `${mode === 'allow' ? '仅允许' : '拦截'} ${[...selected].join(', ') || '（未选地区）'}`;
  const autoBanOn = s.auto_ban_panel_enabled !== false;
  const autoSummary = autoBanOn
    ? `开启 · ${s.auto_ban_panel_threshold || 5} 次/${s.auto_ban_panel_window_minutes || 10} 分钟封 ${s.auto_ban_panel_minutes || 60} 分钟`
    : '关闭';
  return accessSection('allow', 'IP 白名单', `${allowCount} 条`, `
    <p class="settings-panel-help">白名单 IP 永远放行，不受黑名单与地区限制影响。每行一个 IP 或网段，如 203.0.113.10、203.0.113.0/24；首次登录已自动加入服务器与首次登录 IP，可删除。</p>
    <div class="settings-alert" role="alert">开启地区限制前，先把自己常用的 IP 加进白名单，避免把自己挡在外面。</div>
    <label class="settings-field"><span>白名单</span><div><textarea class="form-input" id="setting-ip-allowlist" rows="3" spellcheck="false" placeholder="每行一个 IP 或网段">${esc(s.ip_allowlist || '')}</textarea></div></label>
    <p class="settings-count-line" id="allowlist-count" aria-live="polite"></p>`, true)
  + accessSection('block', 'IP 黑名单', `${accessBlockEntries.length} 条`, `
    <p class="settings-panel-help">黑名单 IP 访问 Emby 站点与后台面板都会被拒绝；到期自动解除，改动后记得点保存。</p>
    <div class="access-block-toolbar">
      <input type="search" class="form-input access-block-search" id="access-block-search" placeholder="搜索黑名单（IP / 网段 / 备注）" value="${esc(accessBlockSearch)}" spellcheck="false" aria-label="搜索黑名单">
      <span class="settings-count-line" id="access-block-count"></span>
    </div>
    <div id="access-block-rows" class="access-block-list">${renderAccessBlockRows()}</div>
    <button type="button" class="access-add-toggle" id="access-block-add-toggle" aria-expanded="false">＋ 手动添加</button>
    <div id="access-block-add-form" hidden>
      <div class="access-add-grid">
        ${settingsText('access-block-ip', 'IP 或网段', '', '如 203.0.113.99', '')}
        <label class="settings-field"><span>拉黑时长</span><div><select class="form-select" id="access-block-duration">
          <option value="3600">1 小时</option><option value="86400">1 天</option>
          <option value="604800">7 天</option><option value="0" selected>永久</option>
        </select></div></label>
        ${settingsText('access-block-note', '备注', '', '可选', '')}
      </div>
      <div class="settings-save-bar"><button class="telegram-btn" type="button" id="access-block-add">加入黑名单</button></div>
    </div>`, true)
  + accessSection('auto', '自动拉黑', autoSummary, `
    <p class="settings-panel-help">同一 IP 多次登录后台失败将自动拉黑；白名单不受影响，登录成功后计数清零。已配置 Telegram 时会发通知。</p>
    <div class="settings-grid access-auto-grid">
    ${settingsCheck('setting-auto-ban-enabled', '自动拉黑后台登录失败', autoBanOn, '默认开启；自己输错多次也会被拉黑，常用 IP 先加白名单。')}
    ${settingsNumber('setting-auto-ban-threshold', '失败次数阈值', s.auto_ban_panel_threshold || 5, 3, 20, '次', '同一 IP 失败达到此次数即拉黑')}
    ${settingsNumber('setting-auto-ban-window', '统计窗口', s.auto_ban_panel_window_minutes || 10, 1, 60, '分钟', '只统计窗口内的失败次数')}
    ${settingsNumber('setting-auto-ban-minutes', '拉黑时长', s.auto_ban_panel_minutes || 60, 5, 10080, '分钟', '60=1 小时，1440=1 天，10080=7 天')}
    </div>
    <p class="access-auto-summary" id="access-auto-summary" aria-live="polite"></p>`, false)
  + accessSection('geo', '地区限制', geoSummary, `
    <p class="settings-panel-help">按 Cloudflare 判断的访客地区限制 Emby 站点，后台面板不受影响。</p>
    <div class="settings-alert" role="alert">没走 Cloudflare 的直连访问判断不了地区，会直接放行。</div>
    <label class="settings-field access-geo-mode"><span>限制方式</span><div><select class="form-select" id="setting-geo-mode">
      <option value="off" ${mode === 'off' ? 'selected' : ''}>关闭</option>
      <option value="allow" ${mode === 'allow' ? 'selected' : ''}>仅允许所选地区</option>
      <option value="block" ${mode === 'block' ? 'selected' : ''}>拦截所选地区</option>
    </select></div></label>
    <div class="access-geo-chips">
      ${GEO_COMMON_COUNTRIES.map(([code, label]) => `<label class="access-geo-chip"><input type="checkbox" data-geo-country="${code}" ${selected.has(code) ? 'checked' : ''}><span>${label} ${code}</span></label>`).join('')}
    </div>
    <div class="access-geo-extra">${settingsText('setting-geo-extra', '其他地区代码', extra, '如 GB, DE', '两位字母代码，逗号分隔。')}</div>
    <p class="settings-count-line" id="geo-count" aria-live="polite"></p>`, false)
  + settingsSaveBar();
}

function bindAccessControl(page) {
  const rows = page.querySelector('#access-block-rows');
  if (!rows) return;
  page.querySelectorAll('[data-access-toggle]').forEach(head => {
    head.onclick = () => {
      const section = head.closest('[data-access-section]');
      const open = section.classList.toggle('is-collapsed') === false;
      head.setAttribute('aria-expanded', String(open));
      saveAccessSectionOpen(head.dataset.accessToggle, open);
    };
  });
  const refreshBlockSummary = () => {
    const summary = page.querySelector('[data-access-summary="block"]');
    if (summary) summary.textContent = `${accessBlockEntries.length} 条`;
    const count = page.querySelector('#access-block-count');
    if (count) {
      const keyword = accessBlockSearch.trim();
      count.textContent = keyword
        ? `匹配 ${rows.querySelectorAll('.access-block-row').length} / 共 ${accessBlockEntries.length} 条`
        : `共 ${accessBlockEntries.length} 条`;
    }
  };
  const blockSearch = page.querySelector('#access-block-search');
  if (blockSearch) blockSearch.oninput = () => {
    accessBlockSearch = blockSearch.value;
    rows.innerHTML = renderAccessBlockRows();
    refreshBlockSummary();
  };
  refreshBlockSummary();
  // Live format checks with counts; save re-validates before submit.
  const allowlist = page.querySelector('#setting-ip-allowlist');
  const allowCount = page.querySelector('#allowlist-count');
  const refreshAllowlist = () => {
    if (!allowlist) return;
    const items = parseIPList(allowlist.value);
    const invalid = items.filter(item => item.error);
    if (allowCount) allowCount.textContent = `共 ${items.length} 条${invalid.length ? `，${invalid.length} 条格式有误（第 ${invalid.map(item => item.line).join('、')} 行）` : ''}${items.length > 256 ? '，超过上限 256 条' : ''}`;
    setFieldError(allowlist, invalid.length
      ? `第 ${invalid[0].line} 行「${invalid[0].value}」${invalid[0].error}`
      : items.length > 256 ? '白名单最多 256 条' : '');
  };
  if (allowlist) { allowlist.addEventListener('input', refreshAllowlist); refreshAllowlist(); }
  const geoExtra = page.querySelector('#setting-geo-extra');
  const geoCount = page.querySelector('#geo-count');
  const refreshGeo = () => {
    const checked = page.querySelectorAll('[data-geo-country]:checked').length;
    const extraItems = parseGeoCodes(geoExtra ? geoExtra.value : '');
    const invalid = extraItems.filter(item => item.error);
    const total = new Set([
      ...[...page.querySelectorAll('[data-geo-country]:checked')].map(input => input.dataset.geoCountry),
      ...extraItems.filter(item => !item.error).map(item => item.code),
    ]).size;
    if (geoCount) geoCount.textContent = `已选 ${total} 个地区（常用 ${checked} 个${extraItems.length ? `，其他 ${extraItems.length} 个` : ''}）${invalid.length ? `，${invalid.length} 个代码格式有误` : ''}`;
    if (geoExtra) setFieldError(geoExtra, invalid.length ? `「${invalid[0].value}」${invalid[0].error}` : '');
  };
  page.querySelectorAll('[data-geo-country]').forEach(input => input.addEventListener('change', refreshGeo));
  if (geoExtra) geoExtra.addEventListener('input', refreshGeo);
  refreshGeo();
  const autoSummary = page.querySelector('#access-auto-summary');
  const refreshAutoSummary = () => {
    if (!autoSummary) return;
    const on = page.querySelector('#setting-auto-ban-enabled')?.checked;
    const threshold = page.querySelector('#setting-auto-ban-threshold')?.value;
    const windowMin = page.querySelector('#setting-auto-ban-window')?.value;
    const minutes = Number(page.querySelector('#setting-auto-ban-minutes')?.value) || 0;
    const duration = minutes >= 1440 ? `${(minutes / 1440).toFixed(minutes % 1440 ? 1 : 0)} 天` : minutes >= 60 ? `${(minutes / 60).toFixed(minutes % 60 ? 1 : 0)} 小时` : `${minutes} 分钟`;
    autoSummary.textContent = on
      ? `当前规则：同一 IP 在 ${windowMin} 分钟内登录后台失败 ${threshold} 次，自动拉黑 ${duration}。`
      : '自动拉黑已关闭：登录失败不会自动拉黑，仍可手动拉黑。';
  };
  ['setting-auto-ban-enabled', 'setting-auto-ban-threshold', 'setting-auto-ban-window', 'setting-auto-ban-minutes']
    .forEach(id => page.querySelector('#' + id)?.addEventListener('input', refreshAutoSummary));
  refreshAutoSummary();
  rows.onclick = event => {
    const button = event.target.closest('[data-access-unblock]');
    if (!button) return;
    accessBlockEntries.splice(Number(button.dataset.accessUnblock), 1);
    rows.innerHTML = renderAccessBlockRows();
    refreshBlockSummary();
  };
  const addToggle = page.querySelector('#access-block-add-toggle');
  const addForm = page.querySelector('#access-block-add-form');
  if (addToggle && addForm) addToggle.onclick = () => {
    const show = addForm.hidden;
    addForm.hidden = !show;
    addToggle.setAttribute('aria-expanded', String(show));
    addToggle.textContent = show ? '收起' : '＋ 手动添加';
    if (show) page.querySelector('#access-block-ip')?.focus();
  };
  const add = page.querySelector('#access-block-add');
  if (add) add.onclick = () => {
    const ip = page.querySelector('#access-block-ip').value.trim();
    if (!ip) return Toast.error('请填写要拉黑的 IP 或网段');
    const ipError = validateIPOrCIDR(ip);
    if (ipError) return Toast.error(`「${ip}」${ipError}`);
    const duration = Number(page.querySelector('#access-block-duration').value) || 0;
    accessBlockEntries = accessBlockEntries.filter(entry => entry.ip_or_cidr !== ip);
    accessBlockEntries.push({
      ip_or_cidr: ip,
      expires_at_unix: duration ? Math.floor(Date.now() / 1000) + duration : 0,
      note: page.querySelector('#access-block-note').value.trim(),
      created_at: Math.floor(Date.now() / 1000),
      source: 'manual',
    });
    rows.innerHTML = renderAccessBlockRows();
    refreshBlockSummary();
    rows.scrollTop = rows.scrollHeight;
    page.querySelector('#access-block-ip').value = '';
    page.querySelector('#access-block-note').value = '';
    Toast.success('已加入黑名单，点保存设置后生效');
  };
}

const UPDATE_LAST_CHECKED_KEY = 'meridian.updateLastChecked';

function updateLastCheckedLabel() {
  try {
    const raw = Number(localStorage.getItem(UPDATE_LAST_CHECKED_KEY));
    if (raw > 0) return typeof meridianFormatDateTime === 'function'
      ? meridianFormatDateTime(raw) : new Date(raw).toISOString().slice(0, 19).replace('T', ' ');
  } catch (_) { /* storage optional */ }
  return '从未检查';
}

function renderUpdateSettings() {
  const current = (document.getElementById('sidebar-version') || {}).textContent || '未知';
  return `<section class="settings-panel settings-panel-narrow" id="system-update-panel">
    <header><h2>版本更新</h2></header>
    <p class="settings-panel-help">更新前自动备份，启动失败时自动回滚。</p>
    <div class="update-meta">
      <span>当前版本 <strong class="mono" id="update-current-version">${esc(current.trim())}</strong></span>
      <span>上次检查 <strong id="update-last-checked">${esc(updateLastCheckedLabel())}</strong></span>
    </div>
    <div id="update-summary" class="form-help" role="status"></div>
    <div class="settings-save-bar"><button type="button" class="telegram-btn" id="update-check">检查更新</button><button type="button" class="telegram-btn primary" id="update-install" hidden>更新并重启</button></div>
    <details id="update-notes"><summary>更新日志</summary><pre class="update-release-notes">点击「检查更新」后显示最新版本的更新日志。</pre><a target="_blank" rel="noopener noreferrer" hidden>在 GitHub 查看发布内容</a></details>
  </section>`;
}

function bindUpdateSettings(page) {
  const panel = page.querySelector('#system-update-panel');
  if (!panel) return;
  const check = panel.querySelector('#update-check'), install = panel.querySelector('#update-install');
  const summary = panel.querySelector('#update-summary'), notes = panel.querySelector('#update-notes');
  let release = null, polling = false;
  const poll = async () => {
    if (polling) return;
    polling = true; check.disabled = true; install.disabled = true;
    setDisabledReason(check, '更新进行中'); setDisabledReason(install, '更新进行中');
    const deadline = Date.now() + 32 * 60 * 1000;
    while (panel.isConnected && Router.current === 'global-settings' && globalSettingsSection === 'updates' && Date.now() < deadline) {
      try {
        const status = await API.systemUpdateStatus();
        summary.textContent = status.message;
        if (status.state !== 'running') {
          polling = false; check.disabled = false; setDisabledReason(check, '');
          if (status.state === 'completed') { Toast.success('更新完成'); window.location.reload(); }
          else if (status.state === 'failed') { Toast.error(status.message); install.hidden = true; }
          return;
        }
      } catch (_) { summary.textContent = '服务正在重启，等待重新连接…'; }
      await new Promise(resolve => setTimeout(resolve, 2000));
    }
    polling = false;
    if (panel.isConnected) { summary.textContent = '等待超时，请刷新查看服务状态。'; check.disabled = false; }
  };
  check.onclick = async () => {
    if (check.disabled) return;
    check.disabled = true; check.textContent = '检查中…'; install.hidden = true;
    setDisabledReason(check, '正在检查更新…');
    try {
      release = await API.checkSystemUpdate();
      if (!panel.isConnected) return;
      try { localStorage.setItem(UPDATE_LAST_CHECKED_KEY, String(Date.now())); } catch (_) { /* optional */ }
      const lastChecked = panel.querySelector('#update-last-checked');
      if (lastChecked) lastChecked.textContent = updateLastCheckedLabel();
      const currentVersion = panel.querySelector('#update-current-version');
      if (currentVersion && release.current_version) currentVersion.textContent = release.current_version;
      summary.textContent = `当前 ${release.current_version} · 最新 ${release.latest_version}。${release.update_available ? '有新版本可用。' : '当前无需更新。'}${release.update_supported ? '' : release.unsupported_reason || ''}`;
      install.hidden = !(release.update_available && release.update_supported);
      install.disabled = false;
      setDisabledReason(install, '');
      notes.querySelector('pre').textContent = release.notes || '该版本没有附带更新日志。';
      const notesLink = notes.querySelector('a');
      notesLink.hidden = !release.release_url;
      if (release.release_url) notesLink.href = release.release_url;
    } catch (error) { summary.textContent = '检查失败：' + error.message; }
    finally { if (check.isConnected) { check.disabled = false; check.textContent = '检查更新'; setDisabledReason(check, ''); } }
  };
  install.onclick = async () => {
    if (!release || install.disabled) return;
    if (!await confirmDialog({ title: '更新面板', body: `更新到 ${release.latest_version}？面板与站点会短暂重启，现有配置会保留。`, confirmText: '更新' })) return;
    install.disabled = true; check.disabled = true;
    try { await API.startSystemUpdate(release.latest_version); await poll(); }
    catch (error) { summary.textContent = error.message; install.disabled = false; check.disabled = false; }
  };
  API.systemUpdateStatus().then(status => {
    if (!panel.isConnected) return;
    if (status.state === 'running') { summary.textContent = status.message; poll(); }
    else if (status.state === 'failed') summary.textContent = status.message;
  }).catch(() => {});
}

// --- 出口线路 (egress routing) ---
let egressOverviewCache = null;
let egressEditingRouteID = 0;
let egressActiveTab = 'routes';
let egressNodeSearch = '';
let egressNodeLatency = {}; // node id -> {ok, latency_ms, error}
let egressRouteLatency = {}; // route id -> host probe （线路本身）
let egressChainLatency = {}; // type:id:siteId -> full-chain probe to Emby upstream
let egressRouteType = 'fixed'; // new-route form type: fixed | prefix (| suffix when editing legacy)
let egressPickerSiteID = 0;
let egressNodeSortByLatency = false;
let egressAssignSearch = '';
let egressCollapsedGroups = null; // Set of group keys ('sub:<id>' | 'manual'); null = defaults
let egressSubscriptionEditorOpen = false;
let egressNodeImportOpen = false;
const EGRESS_COLLAPSED_GROUPS_KEY = 'meridian-egress-collapsed-groups';
function egressLoadCollapsedGroups() {
  if (egressCollapsedGroups !== null) return;
  try {
    const stored = JSON.parse(localStorage.getItem(EGRESS_COLLAPSED_GROUPS_KEY) || 'null');
    if (Array.isArray(stored)) egressCollapsedGroups = new Set(stored.filter(key => typeof key === 'string'));
  } catch (e) { /* private mode: fall back to defaults */ }
}
function egressSaveCollapsedGroups() {
  try { localStorage.setItem(EGRESS_COLLAPSED_GROUPS_KEY, JSON.stringify([...(egressCollapsedGroups || [])])); } catch (e) {}
}

// Persisted speed-test results (.104): probes run on the server, the
// overview carries the last result + time for every route/node/chain.
// Merge by tested_at so a just-finished local probe is never rolled
// back by a stale overview paint.
function egressSeedTestResults(data) {
  (data.test_results || []).forEach(record => {
    const probe = { ok: !!record.ok, latency_ms: record.latency_ms, error: record.error || '', tested_at: record.tested_at, mode: record.mode };
    let map, key;
    if (record.mode === 'chain') { map = egressChainLatency; key = egressChainKey(record.egress_type, record.egress_id, record.site_id); }
    else if (record.egress_type === 'route') { map = egressRouteLatency; key = record.egress_id; }
    else { map = egressNodeLatency; key = record.egress_id; }
    const current = map[key];
    if (!current || String(probe.tested_at || '') >= String(current.tested_at || '')) map[key] = probe;
  });
}
function egressTestedAtLabel(result) {
  if (!result || !result.tested_at) return '';
  const when = new Date(result.tested_at);
  if (Number.isNaN(when.getTime())) return '';
  const pad = value => String(value).padStart(2, '0');
  const now = new Date();
  const sameDay = when.getFullYear() === now.getFullYear() && when.getMonth() === now.getMonth() && when.getDate() === now.getDate();
  return '上次测速 ' + (sameDay ? '' : `${when.getMonth() + 1}-${when.getDate()} `) + `${pad(when.getHours())}:${pad(when.getMinutes())}`;
}
// Group switch state (.104): subscription groups carry enabled from
// the server; the manual group uses manual_group_enabled.
function egressGroupEnabled(data, group) {
  if (group.sub) return group.sub.enabled !== false;
  return data.manual_group_enabled !== false;
}
function egressNodeGroupEnabled(data, node) {
  if (!node.subscription_id) return data.manual_group_enabled !== false;
  const sub = (data.subscriptions || []).find(item => item.id === node.subscription_id);
  return !sub || sub.enabled !== false;
}

function renderEgressShell() {
  // Compressed original header (title/status/description/warning) is
  // painted with the data in paintEgress; detailed notes live behind
  // the ? help dialog.
  return `<section class="settings-panel egress-panel">
    <div id="egress-body">${loadingSkeletonHTML('正在读取出口线路…')}</div>
  </section>`;
}

function renderEgressPage() {
  const page = document.getElementById('page-egress');
  if (!page) return;
  const [tab] = (typeof Router !== 'undefined' && Router.subpath) || [];
  if (EGRESS_TABS.includes(tab)) egressActiveTab = tab;
  if (typeof Router !== 'undefined' && Router.replaceHash) Router.replaceHash('egress/' + egressActiveTab);
  page.innerHTML = `<div class="fade-up">${renderEgressShell()}</div>`;
  loadEgress(page);
}

async function loadEgress(page = document.getElementById('page-egress')) {
  try {
    egressOverviewCache = await API.getEgress();
  } catch (error) {
    const body = page && page.querySelector('#egress-body');
    if (body) body.innerHTML = `<div class="settings-loading request-log-error">读取出口线路失败：${esc(error.message)}</div>`;
    return;
  }
  paintEgress(page);
}

function egressRouteKindOf(route) {
  if (route.kind) return route.kind;
  if ((route.url_template || '').includes('{upstream}')) return 'prefix';
  if ((route.url_template || '').includes('{suffix}')) return 'suffix';
  return 'fixed';
}
function egressRouteKindLabel(route) {
  const kind = egressRouteKindOf(route);
  return kind === 'prefix' ? '前缀型' : kind === 'suffix' ? '旧版后缀型' : '固定地址';
}
function egressRouteDisplayAddress(route) {
  const template = route.url_template || '';
  return egressRouteKindOf(route) === 'prefix' ? template.replace(/\/?\{upstream\}$/, '') : template;
}
function egressRouteHostLabel(result) {
  if (!result) return '';
  return result.ok ? `线路通 · ${result.latency_ms} ms` : `线路不通${result.error ? '：' + result.error : ''}`;
}
function egressRouteRows(routes) {
  if (!routes.length) return '<p class="access-empty">还没有反代线路，点右上角「＋ 新增线路」添加一条。</p>';
  return routes.map(route => {
    const probe = egressRouteLatency[route.id];
    const probeLabel = !probe ? '未测速' : egressRouteHostLabel(probe);
    const probeCls = egressLatencyClass(probe);
    return `<div class="egress-route-card">
    <div class="egress-route-card-head">
      <span class="egress-route-card-name" title="${esc(route.name)}">${esc(route.name)}</span>
      <span class="egress-route-card-probe${probeCls}" data-egress-route-result="${route.id}">${esc(probeLabel)}${probe && egressTestedAtLabel(probe) ? `<span class="egress-tested-at">${esc(egressTestedAtLabel(probe))}</span>` : ''}</span>
    </div>
    <div class="egress-route-card-addr mono" title="${esc(egressRouteDisplayAddress(route))}">${esc(egressRouteDisplayAddress(route))}</div>
    <div class="egress-row-meta"><span class="egress-inuse-badge">${esc(egressRouteKindLabel(route))}</span><span class="egress-inuse-badge">${route.site_count ? `被 ${route.site_count} 个站点引用` : '未被引用'}</span>${route.enabled ? '' : '<span class="egress-status-badge is-off">已停用</span>'}</div>
    <div class="egress-route-card-actions">
      <button type="button" class="access-unblock-btn" data-egress-route-test="${route.id}" title="只测线路本身通不通">测速</button>
      <button type="button" class="access-unblock-btn" data-egress-route-edit="${route.id}">编辑</button>
      <button type="button" class="access-unblock-btn danger" data-egress-route-delete="${route.id}">删除</button>
    </div>
  </div>`;
  }).join('');
}

// Add/edit route in a floating sheet modal (12px margins, rounded,
// no blur, lightweight scroll lock) instead of an inline form.
let egressRouteEditorOpen = false;
let egressRouteEditorClose = null;
function openEgressRouteEditor(page, route) {
  // A stale editor (overlay removed by a repaint/navigation without
  // close running) must not swallow every later edit tap silently:
  // close whatever is tracked, then open fresh.
  if (egressRouteEditorClose) egressRouteEditorClose();
  document.querySelectorAll('.egress-route-editor-overlay').forEach(el => el.remove());
  egressRouteEditorOpen = true;
  egressEditingRouteID = route ? route.id : 0;
  egressRouteType = route ? egressRouteKindOf(route) : 'fixed';
  const overlay = document.createElement('div');
  overlay.className = 'egress-picker-overlay egress-route-editor-overlay';
  const typeCard = (type, title, desc) => `<button type="button" class="egress-route-type-card${egressRouteType === type ? ' is-active' : ''}" data-egress-route-type="${type}"><strong>${title}</strong><small>${desc}</small></button>`;
  overlay.innerHTML = `<div class="egress-picker-sheet egress-route-editor-sheet" role="dialog" aria-modal="true" aria-label="${route ? '编辑线路' : '新增线路'}">
    <div class="egress-picker-head"><div class="egress-picker-title">${route ? '编辑线路' : '新增线路'}</div>
    <button type="button" class="egress-picker-close" aria-label="关闭">✕</button></div>
    <div class="egress-route-editor-body">
      <div class="egress-route-type" role="radiogroup" aria-label="线路类型">
        ${typeCard('fixed', '固定地址', '一个地址对应一个站点')}
        ${typeCard('prefix', '前缀型', '一条能给所有站点用')}
        ${egressRouteType === 'suffix' ? typeCard('suffix', '旧版后缀型', '已有线路，继续可用；新建请选上面两种') : ''}
      </div>
      <label class="settings-field"><span>线路名称</span><div><input class="form-input" id="egress-route-name" type="text" autocomplete="off" spellcheck="false" placeholder="线路名称" value="${esc(route ? route.name : '')}"></div></label>
      <label class="settings-field"><span>线路地址</span><div><input class="form-input" id="egress-route-template" type="text" autocomplete="off" spellcheck="false" placeholder="${egressRouteType === 'prefix' ? 'https://auto.example.com' : 'https://proxy.example.com/sntp'}" value="${esc(route ? egressRouteDisplayAddress(route) : '')}"></div><small id="egress-route-address-help">${egressRouteType === 'prefix' ? '粘贴前缀即可，后面自动拼上游地址；粘贴带上游的完整地址会自动识别。' : '粘贴平时能打开的完整地址即可。'}</small></label>
      <p class="settings-panel-help" id="egress-route-detect" hidden></p>
      ${settingsCheck('egress-route-enabled', '启用这条线路', route ? !!route.enabled : true, '')}
    </div>
    <p class="egress-route-editor-error" id="egress-route-error" hidden></p>
    <button type="button" class="telegram-btn primary egress-route-editor-submit" id="egress-route-save">${route ? '保存线路' : '添加线路'}</button>
  </div>`;
  const previousFocus = document.activeElement;
  if (typeof window.lockBodyScroll === 'function') window.lockBodyScroll();
  document.body.appendChild(overlay);
  let settled = false;
  const close = () => {
    if (settled) return;
    settled = true;
    egressRouteEditorOpen = false;
    egressRouteEditorClose = null;
    egressEditingRouteID = 0;
    egressRouteType = 'fixed';
    document.removeEventListener('keydown', onKey, true);
    overlay.remove();
    if (typeof window.unlockBodyScroll === 'function') window.unlockBodyScroll();
    if (previousFocus && previousFocus.isConnected) previousFocus.focus({ preventScroll: true });
  };
  const onKey = event => {
    if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); close(); }
  };
  document.addEventListener('keydown', onKey, true);
  egressRouteEditorClose = close;
  window.bindBackdropClose(overlay, close);
  overlay.querySelector('.egress-picker-close').onclick = close;
  const addressInput = overlay.querySelector('#egress-route-template');
  const setType = type => {
    egressRouteType = type;
    overlay.querySelectorAll('[data-egress-route-type]').forEach(card =>
      card.classList.toggle('is-active', card.dataset.egressRouteType === type));
    addressInput.placeholder = type === 'prefix' ? 'https://auto.example.com' : 'https://proxy.example.com/sntp';
    const help = overlay.querySelector('#egress-route-address-help');
    if (help) help.textContent = type === 'prefix'
      ? '粘贴前缀即可，后面自动拼上游地址；粘贴带上游的完整地址会自动识别。'
      : '粘贴平时能打开的完整地址即可。';
  };
  overlay.querySelectorAll('[data-egress-route-type]').forEach(card => {
    card.onclick = () => setType(card.dataset.egressRouteType);
  });
  addressInput.oninput = () => {
    // Auto-detect a pasted full prefix address (embedded upstream URL).
    const embedded = /:\/\/.+\/https?:\/\//.test(addressInput.value.trim());
    if (embedded && egressRouteType !== 'prefix') setType('prefix');
    const detect = overlay.querySelector('#egress-route-detect');
    if (detect) {
      detect.hidden = !embedded;
      detect.textContent = embedded ? '✓ 已识别为前缀型：保存时只取前面那截前缀，后面自动拼上游地址。' : '';
    }
  };
  const saveButton = overlay.querySelector('#egress-route-save');
  const editingRouteID = route ? route.id : 0;
  const errorBox = overlay.querySelector('#egress-route-error');
  const showError = message => {
    if (errorBox) { errorBox.textContent = message; errorBox.hidden = !message; }
    if (message) Toast.error(message);
  };
  let savingRoute = false;
  const doSaveRoute = async () => {
    if (savingRoute || settled) return;
    const payload = {
      name: overlay.querySelector('#egress-route-name').value.trim(),
      url_template: addressInput.value.trim(),
      route_type: egressRouteType,
      enabled: overlay.querySelector('#egress-route-enabled').checked,
    };
    if (!payload.name || !payload.url_template) return showError('请填写线路名称和地址');
    // Instant duplicate prompt from the cached list; the server
    // checks again and is authoritative.
    const cached = (egressOverviewCache && egressOverviewCache.routes) || [];
    const sameName = cached.find(item => item.id !== editingRouteID && item.name === payload.name);
    if (sameName) return showError(`已有同名线路「${sameName.name}」，请换个名称`);
    showError('');
    Toast.info('正在保存线路…');
    savingRoute = true;
    saveButton.disabled = true;
    const originalText = saveButton.textContent;
    saveButton.textContent = '保存中…';
    try {
      if (editingRouteID) await API.updateEgressRoute(editingRouteID, payload);
      else await API.createEgressRoute(payload);
      close();
      Toast.success('反代线路已保存');
      await loadEgress(page);
    } catch (error) {
      savingRoute = false;
      showError(error.message);
      saveButton.disabled = false;
      saveButton.textContent = originalText;
    }
  };
  saveButton.onclick = doSaveRoute;
  overlay.addEventListener('click', event => {
    if (event.target.closest('#egress-route-save')) doSaveRoute();
  });
  // iOS: after the keyboard dismisses the sheet shifts, and the tap's
  // click can land on the overlay instead of the button. pointerup on
  // the button itself still fires, so save from there too.
  saveButton.addEventListener('pointerup', () => doSaveRoute());
}

function egressNodeRows(nodes, kernel) {
  if (!nodes.length) return egressNodeSearch
    ? '<p class="access-empty">没有匹配的节点，换个关键词试试。</p>'
    : '<p class="access-empty">还没有代理节点，粘贴节点链接或填机场订阅地址导入。</p>';
  return nodes.map(node => {
    const meta = [];
    if (node.needs_kernel && !kernel.installed) meta.push('需要 xray 内核');
    if ((node.traffic_in || 0) > 0 || (node.traffic_out || 0) > 0) meta.push(`↓${formatBytes(node.traffic_in || 0)} ↑${formatBytes(node.traffic_out || 0)}`);
    const latency = egressNodeLatency[node.id];
    const latencyLabel = !latency ? '未测速'
      : latency.ok ? `${latency.latency_ms} ms` : '不通';
    return `<div class="access-block-row egress-row egress-node-row">
    <span class="access-block-main"><span class="access-block-ip egress-node-name-line"><span class="egress-node-name" title="${esc(node.name)}">${esc(node.name)}</span><span class="egress-node-protocol">${esc(node.protocol)}</span></span>
    <span class="egress-row-meta">${node.site_count ? `<span class="egress-inuse-badge">使用中·${node.site_count}个站点</span>` : ''}${meta.length ? `<span class="access-block-note">${esc(meta.join(' · '))}</span>` : ''}<span class="egress-node-latency${egressLatencyClass(latency)}" title="延迟（点测速更新）">${esc(latencyLabel)}</span><span class="egress-tested-at" data-egress-node-tested="${node.id}">${latency ? esc(egressTestedAtLabel(latency)) : ''}</span></span></span>
    <span class="egress-actions egress-node-actions">
      <button type="button" class="access-unblock-btn" data-egress-node-test="${node.id}">测速</button>
      <button type="button" class="access-unblock-btn danger" data-egress-node-delete="${node.id}">删除</button>
    </span>
    <span class="egress-test-result" data-egress-node-result="${node.id}"></span>
  </div>`;
  }).join('');
}

function egressFilteredAssignments(data) {
  const keyword = egressAssignSearch.trim().toLowerCase();
  if (!keyword) return data.assignments;
  const egressLabel = site => {
    if (site.egress_type === 'route') return (data.routes.find(r => r.id === site.egress_id) || {}).name || '';
    if (site.egress_type === 'node') return (data.nodes.find(n => n.id === site.egress_id) || {}).name || '';
    return '本机直连';
  };
  return data.assignments.filter(site => [site.site_name, site.path_prefix, site.public_host, egressLabel(site)]
    .some(value => String(value || '').toLowerCase().includes(keyword)));
}

function egressChainKey(type, id, siteID) { return `${type}:${id}:${siteID}`; }
function egressLatencyOf(type, id, siteID) {
  return egressChainLatency[egressChainKey(type, id, siteID)];
}
function egressLatencyRank(result) {
  if (!result) return Number.MAX_SAFE_INTEGER - 1;
  return result.ok ? result.latency_ms : Number.MAX_SAFE_INTEGER;
}
function egressLatencyText(result) {
  if (!result) return '未测速';
  return result.ok ? `${result.latency_ms}ms` : '不通';
}
function egressLatencyClass(result) {
  if (!result) return '';
  if (!result.ok) return ' is-bad';
  if (result.latency_ms <= 150) return ' is-ok';
  if (result.latency_ms <= 400) return ' is-mid';
  return ' is-slow';
}
// Full-chain probe （站点出口分配 badge/picker): through the egress to the
// site's Emby upstream. Kept separate from route-host / node probes.
async function egressTestOne(type, id, siteID) {
  const key = egressChainKey(type, id, siteID);
  try {
    const probe = type === 'route' ? await API.testEgressRoute(id, siteID) : await API.testEgressNode(id, siteID);
    egressChainLatency[key] = probe;
    return probe;
  } catch (error) {
    const probe = { ok: false, error: error.message };
    egressChainLatency[key] = probe;
    return probe;
  }
}
// Scheme B small card status: dot + 状态/链路延迟 line. The status
// line itself is the tap-to-test target for route/node exits.
function egressSiteStatus(site) {
  if (!site.enabled) return { dot: 'is-off', html: '<span class="egress-site-status is-off">状态 <b>站点已停用</b></span>' };
  if (site.egress_type === 'direct') return { dot: 'is-ok', html: '<span class="egress-site-status is-ok">状态 <b>正常</b></span>' };
  const result = egressLatencyOf(site.egress_type, site.egress_id, site.site_id);
  if (!result) return { dot: 'is-untested', html: `<button type="button" class="egress-site-status egress-health-badge-btn is-untested" data-egress-badge-test="${site.site_id}" title="点一下测当前出口">状态 <b>点我测速</b></button>` };
  const tested = egressTestedAtLabel(result) ? ` <small class="egress-tested-at">${esc(egressTestedAtLabel(result))}</small>` : '';
  if (!result.ok) return { dot: 'is-bad', html: `<button type="button" class="egress-site-status egress-health-badge-btn is-bad" data-egress-badge-test="${site.site_id}" title="点一下重测当前出口">状态 <b>出口不通</b>${tested}</button>` };
  return { dot: 'is-ok', html: `<button type="button" class="egress-site-status egress-health-badge-btn${egressLatencyClass(result)}" data-egress-badge-test="${site.site_id}" title="点一下重测当前出口">链路延迟 <b>${result.latency_ms}ms</b>${tested}</button>` };
}
function egressExitName(data, site) {
  if (site.egress_type === 'route') {
    const route = data.routes.find(r => r.id === site.egress_id);
    return route ? route.name : '（已删除）';
  }
  if (site.egress_type === 'node') {
    const node = data.nodes.find(n => n.id === site.egress_id);
    return node ? node.name : '（已删除）';
  }
  return '本机直连';
}
function egressCurrentLabel(data, site) {
  if (site.egress_type === 'route') {
    const route = data.routes.find(r => r.id === site.egress_id);
    return route ? `反代线路 · ${route.name}` : '反代线路 · （已删除）';
  }
  if (site.egress_type === 'node') {
    const node = data.nodes.find(n => n.id === site.egress_id);
    return node ? node.name : '节点 · （已删除）';
  }
  return '本机直连';
}

// Per-site 媒体302经VPS中转 row (.117): same row height on every card
// so double-column cards stay uniform; direct/node exits show it
// disabled with 仅反代线路 instead of hiding it.
function egressMediaRelayRow(site) {
  const isRoute = site.egress_type === 'route';
  const directPlayback = site.main_video_stream_mode === 'direct' || site.main_video_stream_mode === 'redirect';
  const enabled = isRoute && !directPlayback;
  const on = enabled && !!site.media_redirect_relay;
  return `<div class="egress-media-relay-row${enabled ? '' : ' is-disabled'}">
      <span class="egress-media-relay-label">302中转<button type="button" class="egress-media-relay-help" data-egress-media-relay-help="${site.site_id}" aria-label="媒体302经VPS中转说明">?</button></span>
      
      <button type="button" class="egress-media-relay-switch${on ? ' is-on' : ''}" role="switch" aria-checked="${on}" aria-label="${esc(site.site_name)} 媒体302经VPS中转" data-egress-media-relay="${site.site_id}"${enabled ? '' : ' disabled'}><span></span></button>
    </div>`;
}
function egressAssignmentRows(data) {
  if (!data.assignments.length) return '<p class="access-empty">还没有站点。</p>';
  const visible = egressFilteredAssignments(data);
  if (!visible.length) return `<p class="access-empty">没有匹配「${esc(egressAssignSearch.trim())}」的站点。</p>`;
  return visible.map(site => {
    const status = egressSiteStatus(site);
    return `<div class="egress-site-card" role="button" tabindex="0" data-egress-picker="${site.site_id}" aria-label="为${esc(site.site_name)}选择出口">
    <div class="egress-site-card-head">
      <span class="egress-site-card-name" title="${esc(site.site_name)}">${esc(site.site_name)}</span>
      <span class="egress-site-dot ${status.dot}" aria-hidden="true"></span>
    </div>
    <div class="egress-site-exit-label">出口</div>
    <div class="egress-site-exit-name" title="${esc(egressExitName(data, site))}">${esc(egressExitName(data, site))}</div>
    ${status.html}
    ${egressMediaRelayRow(site)}
    <div class="egress-site-card-foot"><span>切换出口</span><span aria-hidden="true">›</span></div>
  </div>`;
  }).join('');
}

function egressPickerItems(data, site) {
  const current = `${site.egress_type}:${site.egress_id}`;
  const item = (value, label, meta, result) => ({ value, label, meta, result, current: value === current, kind: value.split(':')[0] });
  const routes = data.routes.map(route => item(`route:${route.id}`, route.name,
    egressRouteKindLabel(route) + (route.enabled ? '' : ' · 已停用'), egressLatencyOf('route', route.id, site.site_id)))
    .sort((a, b) => egressLatencyRank(a.result) - egressLatencyRank(b.result));
  // Proxy nodes grouped by subscription / manual import; a switched-off
  // group is hidden, except the site's current node stays visible.
  const nodeItem = node => item(`node:${node.id}`, node.name,
    (node.protocol || '代理节点') + (egressNodeGroupEnabled(data, node) ? '' : ' · 分组已关闭'),
    egressLatencyOf('node', node.id, site.site_id));
  const groups = [{ key: 'direct', title: '本机', items: [item('direct:0', '本机直连', '不走代理', null)] }];
  if (routes.length) groups.push({ key: 'routes', title: '反代线路', items: routes });
  egressNodeGroups(data).forEach(group => {
    const enabled = egressGroupEnabled(data, group);
    const items = group.nodes
      .filter(node => enabled || `node:${node.id}` === current)
      .map(nodeItem)
      .sort((a, b) => egressLatencyRank(a.result) - egressLatencyRank(b.result));
    if (items.length) groups.push({ key: group.key, title: '代理节点 · ' + (group.sub ? group.sub.name : '手动导入'), items });
  });
  return groups;
}
// Picker top cards (.95): current exit + fastest from cached chain
// tests. Fastest card carries data-egress-pick so tapping it goes
// through the same confirm-then-switch flow as the list.
function egressPickerSummaryHTML(data, site) {
  const items = egressPickerItems(data, site).flatMap(group => group.items);
  const current = items.find(it => it.current);
  const tested = items.filter(it => it.kind !== 'direct' && it.result && it.result.ok)
    .sort((a, b) => a.result.latency_ms - b.result.latency_ms);
  const fastest = tested[0];
  const currentLatency = !current || current.kind === 'direct' ? '不走代理'
    : current.result ? (current.result.ok ? `${current.result.latency_ms}ms` : '出口不通') : '未测速';
  const fastestCard = fastest
    ? `<button type="button" class="egress-picker-summary-card is-fastest" data-egress-pick="${fastest.value}">
        <span class="egress-picker-summary-label">测速最快</span>
        <span class="egress-picker-summary-name">${esc(fastest.label)}</span>
        <span class="egress-picker-summary-latency${egressLatencyClass(fastest.result)}">${fastest.result.latency_ms}ms${fastest.current ? ' · 已是当前' : ' · 点选切换'}${egressTestedAtLabel(fastest.result) ? ` <small class="egress-tested-at">${esc(egressTestedAtLabel(fastest.result))}</small>` : ''}</span>
      </button>`
    : `<div class="egress-picker-summary-card is-fastest is-empty">
        <span class="egress-picker-summary-label">测速最快</span>
        <span class="egress-picker-summary-name">未测速</span>
        <span class="egress-picker-summary-latency">点一键测速后显示</span>
      </div>`;
  return `<div class="egress-picker-summary">
    <div class="egress-picker-summary-card is-current">
      <span class="egress-picker-summary-label">当前出口</span>
      <span class="egress-picker-summary-name">${esc(current ? current.label : egressExitName(data, site))}</span>
      <span class="egress-picker-summary-latency${current && current.result ? egressLatencyClass(current.result) : ''}">${esc(currentLatency)}${current && egressTestedAtLabel(current.result) ? ` <small class="egress-tested-at">${esc(egressTestedAtLabel(current.result))}</small>` : ''}</span>
    </div>
    ${fastestCard}
  </div>`;
}
let egressPickerGroupTesting = null; // {key, done, total} while a group test runs
function egressPickerListHTML(data, site, keyword, filter = 'all') {
  const kw = keyword.trim().toLowerCase();
  const groups = egressPickerItems(data, site).map(group => ({
    key: group.key,
    title: group.title,
    items: group.items.filter(it =>
      (filter === 'all' || it.kind === filter || it.kind === 'direct') &&
      (!kw || `${it.label} ${it.meta}`.toLowerCase().includes(kw))),
  })).filter(group => group.items.length);
  if (!groups.length) return '<p class="access-empty">没有匹配的线路或节点。</p>';
  return groups.map(group => {
    const testing = egressPickerGroupTesting && egressPickerGroupTesting.key === group.key;
    const testButton = group.key === 'direct' ? '' :
      `<button type="button" class="egress-picker-group-test" data-egress-picker-group-test="${esc(group.key)}"${egressPickerGroupTesting ? ' disabled' : ''}>${testing ? `测速中 ${egressPickerGroupTesting.done}/${egressPickerGroupTesting.total}` : '一键测速'}</button>`;
    return `<div class="egress-picker-group-head"><span class="egress-picker-group-title">${esc(group.title)}</span>${testButton}</div>` +
    group.items.map(it => `<button type="button" class="egress-picker-item${it.current ? ' is-current' : ''}${it.result && !it.result.ok ? ' is-unreachable' : ''}" data-egress-pick="${it.value}">
      <span class="egress-picker-item-main"><span class="egress-picker-item-name-line"><span class="egress-picker-item-name">${esc(it.label)}</span>${it.current ? '<span class="egress-picker-check">✓ 当前</span>' : ''}</span>
      <span class="egress-picker-item-meta">${esc(it.meta)}</span></span>
      <span class="egress-picker-item-side">${it.value === 'direct:0' ? '' : `<span class="egress-picker-latency${egressLatencyClass(it.result)}">${esc(egressLatencyText(it.result))}</span>${egressTestedAtLabel(it.result) ? `<span class="egress-tested-at">${esc(egressTestedAtLabel(it.result))}</span>` : ''}`}</span>
    </button>`).join('');
  }).join('');
}
let egressPickerOpen = false;
let egressPickerClose = null;
function openEgressPicker(page, siteID, formOpts) {
  // formOpts: reuse the same picker inside the site edit form. The
  // choice only fills the form; it applies when the site is saved.
  const data = formOpts ? formOpts.overview : egressOverviewCache;
  const site = formOpts
    ? { site_id: formOpts.siteID || 0, site_name: formOpts.siteName || '本站点',
        egress_type: formOpts.egressType || 'direct', egress_id: formOpts.egressID || 0 }
    : data && data.assignments.find(item => item.site_id === siteID);
  if (!site || !data) return;
  if (formOpts) egressSeedTestResults(data);
  if (egressPickerClose) egressPickerClose();
  if (egressPickerOpen) return; // switch confirmation owns the picker
  egressPickerOpen = true;
  egressPickerSiteID = siteID;
  const overlay = document.createElement('div');
  overlay.className = 'egress-picker-overlay';
  overlay.innerHTML = `<div class="egress-picker-sheet" role="dialog" aria-modal="true" aria-label="为${esc(site.site_name)}选择出口">
    <div class="egress-picker-head"><div><div class="egress-picker-title">为${esc(site.site_name)}选择出口</div>
    <div class="egress-picker-sub">当前：${esc(egressExitName(data, site))} · ${formOpts ? '选完点保存站点生效' : '切换立即生效'}</div></div>
    <button type="button" class="egress-picker-close" aria-label="关闭">✕</button></div>
    <div class="egress-picker-summary-wrap">${egressPickerSummaryHTML(data, site)}</div>
    <div class="egress-picker-tools">
      <input type="search" class="form-input egress-picker-search" placeholder="搜索线路或节点" spellcheck="false">
      <button type="button" class="egress-picker-test-all">一键测速</button>
    </div>
    <div class="egress-picker-chips" role="tablist">
      <button type="button" class="egress-picker-chip is-active" data-egress-picker-filter="all">全部</button>
      <button type="button" class="egress-picker-chip" data-egress-picker-filter="route">反代线路</button>
      <button type="button" class="egress-picker-chip" data-egress-picker-filter="node">代理节点</button>
      <span class="egress-picker-progress" aria-live="polite"></span>
    </div>
    <div class="egress-picker-list">${egressPickerListHTML(data, site, '')}</div>
  </div>`;
  const previousFocus = document.activeElement;
  if (typeof window.lockBodyScroll === 'function') window.lockBodyScroll();
  document.body.appendChild(overlay);
  let settled = false;
  let confirming = false;
  const close = () => {
    if (settled || confirming) return;
    settled = true;
    egressPickerGroupTesting = null;
    egressPickerOpen = false;
    egressPickerClose = null;
    egressPickerSiteID = 0;
    document.removeEventListener('keydown', onKey, true);
    overlay.remove();
    if (typeof window.unlockBodyScroll === 'function') window.unlockBodyScroll();
    if (previousFocus && previousFocus.isConnected) previousFocus.focus({ preventScroll: true });
  };
  const onKey = event => {
    // While the switch confirmation is open it owns Escape/backdrop:
    // cancelling it returns here instead of closing the picker too.
    if (confirming) return;
    if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); close(); }
  };
  document.addEventListener('keydown', onKey, true);
  egressPickerClose = close;
  window.bindBackdropClose(overlay, () => { if (!confirming) close(); });
  overlay.querySelector('.egress-picker-close').onclick = close;
  const search = overlay.querySelector('.egress-picker-search');
  const list = overlay.querySelector('.egress-picker-list');
  const summaryWrap = overlay.querySelector('.egress-picker-summary-wrap');
  const bindItems = () => overlay.querySelectorAll('[data-egress-pick]').forEach(button => {
    button.onclick = async () => {
      if (settled || confirming) return;
      const value = button.dataset.egressPick;
      const previous = `${site.egress_type}:${site.egress_id}`;
      if (formOpts) {
        const [t, id] = value.split(':');
        const found = t === 'route' ? data.routes.find(r => r.id === Number(id))
          : t === 'node' ? data.nodes.find(n => n.id === Number(id)) : null;
        close();
        formOpts.onSelect(value, found ? found.name : '本机直连');
        return;
      }
      if (value === previous) { close(); return; }
      const labelOf = v => {
        if (v === 'direct:0') return '本机直连';
        const [t, id] = v.split(':');
        const found = t === 'route' ? data.routes.find(r => r.id === Number(id)) : data.nodes.find(n => n.id === Number(id));
        return found ? found.name : v;
      };
      // Keep the picker open underneath the confirmation: cancel/Esc/
      // backdrop only dismisses the confirmation, so a mis-tap can pick
      // another exit without reopening the picker.
      confirming = true;
      let accepted = false;
      try {
        accepted = await confirmDialog({ title: '切换出口', centered: true, detail: { caption: site.site_name, from: labelOf(previous), to: labelOf(value) }, body: '切换立即生效，站点会自动重启，正在播放的连接会中断。', confirmText: '确认切换' });
      } finally {
        confirming = false;
      }
      if (!accepted) return;
      close();
      const [type, id] = value.split(':');
      try {
        egressOverviewCache = await API.assignSiteEgress(site.site_id, {
          egress_type: type, egress_id: Number(id) || 0,
        });
        Toast.success('出口已切换，站点已重启');
        paintEgress(page);
      } catch (error) {
        Toast.error(error.message);
        await loadEgress(page);
      }
    };
  });
  let pickerFilter = 'all';
  let testing = false;
  // Per-group 一键测速 (.105): small text button at the right of each
  // group title, above the latency column; tests only that group.
  const bindGroupTests = () => overlay.querySelectorAll('[data-egress-picker-group-test]').forEach(button => {
    button.onclick = async () => {
      if (testing || settled) return;
      const group = egressPickerItems(data, site).find(item => item.key === button.dataset.egressPickerGroupTest);
      if (!group) return;
      const targets = group.items.filter(it => it.kind !== 'direct')
        .map(it => { const [type, id] = it.value.split(':'); return { type, id: Number(id) }; });
      if (!targets.length) return;
      testing = true;
      egressPickerGroupTesting = { key: group.key, done: 0, total: targets.length };
      repaintList();
      const queue = [...targets];
      const worker = async () => {
        while (queue.length) {
          const target = queue.shift();
          await egressTestOne(target.type, target.id, site.site_id);
          egressPickerGroupTesting.done++;
          repaintList();
        }
      };
      await Promise.all(Array.from({ length: Math.min(8, targets.length) }, worker));
      testing = false;
      egressPickerGroupTesting = null;
      if (!settled) { repaintList(); if (page && page.isConnected) paintEgress(page); }
    };
  });
  const repaintList = () => { if (!settled) { summaryWrap.innerHTML = egressPickerSummaryHTML(data, site); list.innerHTML = egressPickerListHTML(data, site, search.value, pickerFilter); bindItems(); bindGroupTests(); } };
  search.oninput = repaintList;
  overlay.querySelectorAll('[data-egress-picker-filter]').forEach(chip => {
    chip.onclick = () => {
      pickerFilter = chip.dataset.egressPickerFilter;
      overlay.querySelectorAll('[data-egress-picker-filter]').forEach(c => c.classList.toggle('is-active', c === chip));
      repaintList();
    };
  });
  bindItems();
  bindGroupTests();
  // Manual speed test only: the 一键测速 button tests every route +
  // node (concurrent, cached in the latency maps), repainting as
  // results land so sorting settles. Nothing runs on open.
  const testAllButton = overlay.querySelector('.egress-picker-test-all');
  const progress = overlay.querySelector('.egress-picker-progress');
  testAllButton.onclick = async () => {
    if (testing || settled) return;
    const targets = [
      ...data.routes.map(route => ({ type: 'route', id: route.id })),
      ...data.nodes.filter(node => egressNodeGroupEnabled(data, node)).map(node => ({ type: 'node', id: node.id })),
    ];
    if (!targets.length) return;
    testing = true;
    testAllButton.disabled = true;
    testAllButton.textContent = '测速中…';
    let done = 0;
    const queue = [...targets];
    const worker = async () => {
      while (queue.length) {
        const target = queue.shift();
        await egressTestOne(target.type, target.id, site.site_id);
        done++;
        if (!settled && progress) progress.textContent = done < targets.length ? `测速中 ${done}/${targets.length}` : '测速完成';
        repaintList();
      }
    };
    if (progress) progress.textContent = `测速中 0/${targets.length}`;
    await Promise.all(Array.from({ length: Math.min(8, targets.length) }, worker));
    testing = false;
    if (!settled) {
      testAllButton.disabled = false;
      testAllButton.textContent = '一键测速';
      if (page && page.isConnected) paintEgress(page);
    }
  };
}

window.openEgressPickerForForm = opts => openEgressPicker(null, 0, opts);

// --- 代理节点分组 (.93): one collapsible card per subscription + manual ---
function egressNodeGroups(data) {
  const subs = data.subscriptions || [];
  const groups = subs.map(sub => ({
    key: 'sub:' + sub.id, sub,
    nodes: data.nodes.filter(node => node.subscription_id === sub.id),
  }));
  groups.push({
    key: 'manual', sub: null,
    nodes: data.nodes.filter(node => !node.subscription_id),
  });
  return groups;
}

function egressGroupExpanded(key, index, searching) {
  if (searching) return true;
  egressLoadCollapsedGroups();
  if (egressCollapsedGroups === null) return index === 0;
  return !egressCollapsedGroups.has(key);
}

function egressSubscriptionMeta(sub) {
  const parts = [];
  if (sub.url_masked) parts.push(sub.url_masked);
  parts.push(sub.interval_hours ? `每 ${sub.interval_hours} 小时更新` : '手动更新');
  if (sub.last_updated_at) parts.push('上次更新 ' + sub.last_updated_at);
  if (sub.last_error) parts.push('上次失败：' + sub.last_error);
  return parts.join(' · ');
}

function egressNodeGroupCards(data, kernel) {
  const searching = !!egressNodeSearch.trim();
  const filtered = new Set(egressFilteredNodes(data).map(node => node.id));
  const groups = egressNodeGroups(data)
    .map(group => ({ ...group, visible: group.nodes.filter(node => filtered.has(node.id)) }))
    .filter(group => searching ? group.visible.length : (group.sub || group.nodes.length));
  if (!groups.length) {
    return searching
      ? '<p class="access-empty">没有匹配的节点，换个关键词试试。</p>'
      : '<p class="access-empty">还没有代理节点，添加订阅或点顶部「粘贴导入节点」。</p>';
  }
  return groups.map((group, index) => {
    const expanded = egressGroupExpanded(group.key, index, searching);
    const title = group.sub ? group.sub.name : '手动导入';
    const count = searching ? group.visible.length : group.nodes.length;
    const enabled = egressGroupEnabled(data, group);
    const testButton = `<button type="button" class="access-unblock-btn" data-egress-group-test="${esc(group.key)}"${enabled ? '' : ' disabled title="分组已关闭，打开开关后再测速"'}>一键测速</button>`;
    const actions = group.sub
      ? `<div class="egress-group-actions">
          ${testButton}
          <button type="button" class="access-unblock-btn" data-egress-sub-refresh="${group.sub.id}">立即更新</button>
          <button type="button" class="access-unblock-btn" data-egress-sub-edit="${group.sub.id}">编辑链接</button>
          <button type="button" class="access-unblock-btn danger" data-egress-sub-delete="${group.sub.id}">删除订阅</button>
        </div>`
      : `<div class="egress-group-actions is-single">${testButton}</div>`;
    return `<div class="egress-group-card${expanded ? ' is-open' : ''}${enabled ? '' : ' is-disabled'}">
      <div class="egress-group-head">
        <button type="button" class="egress-group-toggle" data-egress-group-toggle="${esc(group.key)}" aria-expanded="${expanded}">
          <span class="egress-group-title">${esc(title)}</span>
        </button>
        <label class="egress-group-switch" title="${enabled ? '关闭后这个分组的节点不在站点分配里显示' : '打开后这个分组的节点恢复显示'}">
          <input type="checkbox" data-egress-group-enabled="${esc(group.key)}" aria-label="${esc(title)}分组开关"${enabled ? ' checked' : ''}>
          <span></span>
        </label>
        <button type="button" class="egress-group-count-btn" data-egress-group-toggle="${esc(group.key)}" aria-expanded="${expanded}" aria-label="展开或折叠${esc(title)}">
          <span class="egress-group-count">${count} <span class="egress-group-arrow">${expanded ? '⌄' : '›'}</span></span>
        </button>
      </div>
      ${enabled ? '' : '<div class="egress-group-disabled-note">已关闭 · 节点不在站点分配里显示</div>'}
      ${expanded ? `<div class="egress-group-body">
        ${group.sub ? `<div class="egress-group-meta">${esc(egressSubscriptionMeta(group.sub))}</div>` : ''}
        ${actions}
        <div class="egress-group-nodes">${group.visible.length ? egressNodeRows(group.visible, kernel) : `<p class="access-empty">${group.sub ? '这个订阅还没有节点，点「立即更新」拉取。' : '还没有手动导入的节点，点顶部「粘贴导入节点」。'}</p>`}</div>
      </div>` : ''}
    </div>`;
  }).join('');
}

function openEgressSubscriptionEditor(page, sub) {
  if (egressSubscriptionEditorOpen) return;
  egressSubscriptionEditorOpen = true;
  const overlay = document.createElement('div');
  overlay.className = 'egress-picker-overlay egress-route-editor-overlay';
  const intervalOptions = [0, 6, 12, 24, 72].map(hours =>
    `<option value="${hours}" ${(sub ? sub.interval_hours : 24) === hours ? 'selected' : ''}>${hours === 0 ? '关闭（手动更新）' : '每 ' + hours + ' 小时'}</option>`).join('');
  overlay.innerHTML = `<div class="egress-picker-sheet egress-route-editor-sheet" role="dialog" aria-modal="true" aria-label="${sub ? '编辑订阅' : '添加订阅'}">
    <div class="egress-picker-head"><div class="egress-picker-title">${sub ? '编辑订阅' : '添加订阅'}</div>
    <button type="button" class="egress-picker-close" aria-label="关闭">✕</button></div>
    <div class="egress-route-editor-body">
      <label class="settings-field"><span>订阅名称</span><div><input class="form-input" id="egress-sub-name" type="text" autocomplete="off" spellcheck="false" placeholder="订阅名称" value="${esc(sub ? sub.name : '')}"></div></label>
      <label class="settings-field"><span>订阅地址</span><div><input class="form-input" id="egress-sub-url" type="password" autocomplete="off" spellcheck="false" placeholder="${sub ? '留空保持原链接：' + esc(sub.url_masked || '') : 'https://example.com/sub?token=…'}"></div>
      <small>${sub ? '改了链接保存后会自动重新拉取，站点分配的节点保持不变。' : '保存后立即拉取节点。订阅地址含访问凭据，只存本机，列表里打码显示。'}</small></label>
      <label class="settings-field"><span>定期更新</span><div><select class="form-select" id="egress-sub-interval">${intervalOptions}</select></div></label>
    </div>
    <button type="button" class="telegram-btn primary egress-route-editor-submit" id="egress-sub-save">${sub ? '保存订阅' : '添加并拉取节点'}</button>
  </div>`;
  const previousFocus = document.activeElement;
  if (typeof window.lockBodyScroll === 'function') window.lockBodyScroll();
  document.body.appendChild(overlay);
  let settled = false;
  const close = () => {
    if (settled) return;
    settled = true;
    egressSubscriptionEditorOpen = false;
    document.removeEventListener('keydown', onKey, true);
    overlay.remove();
    if (typeof window.unlockBodyScroll === 'function') window.unlockBodyScroll();
    if (previousFocus && previousFocus.isConnected) previousFocus.focus({ preventScroll: true });
  };
  const onKey = event => {
    if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); close(); }
  };
  document.addEventListener('keydown', onKey, true);
  window.bindBackdropClose(overlay, close);
  overlay.querySelector('.egress-picker-close').onclick = close;
  const saveButton = overlay.querySelector('#egress-sub-save');
  saveButton.onclick = async () => {
    const payload = {
      name: overlay.querySelector('#egress-sub-name').value.trim(),
      url: overlay.querySelector('#egress-sub-url').value.trim(),
      interval_hours: Number(overlay.querySelector('#egress-sub-interval').value) || 0,
    };
    if (!payload.name) return Toast.error('请填写订阅名称');
    if (!sub && !payload.url) return Toast.error('请填写订阅地址');
    saveButton.disabled = true;
    saveButton.textContent = '正在拉取订阅…';
    try {
      const result = sub
        ? await API.updateEgressSubscription(sub.id, payload)
        : await API.createEgressSubscription(payload);
      egressOverviewCache = result;
      close();
      if (result.refresh_error) Toast.error('订阅已保存，但拉取失败：' + result.refresh_error);
      else Toast.success(sub ? '订阅已保存' : `订阅已添加，导入 ${result.imported || 0} 个节点`);
      paintEgress(page);
    } catch (error) {
      Toast.error(error.message);
      saveButton.disabled = false;
      saveButton.textContent = sub ? '保存订阅' : '添加并拉取节点';
    }
  };
}

function openEgressNodeImport(page) {
  if (egressNodeImportOpen) return;
  egressNodeImportOpen = true;
  const overlay = document.createElement('div');
  overlay.className = 'egress-picker-overlay egress-route-editor-overlay';
  overlay.innerHTML = `<div class="egress-picker-sheet egress-route-editor-sheet" role="dialog" aria-modal="true" aria-label="粘贴导入节点">
    <div class="egress-picker-head"><div class="egress-picker-title">粘贴导入节点</div>
    <button type="button" class="egress-picker-close" aria-label="关闭">✕</button></div>
    <div class="egress-route-editor-body">
      <label class="settings-field"><span>节点链接 / 配置</span><div><textarea class="form-input egress-node-import-text" id="egress-node-import" rows="6" spellcheck="false" placeholder="socks5://… / ss://… / vmess://… 一行一个，也可粘贴 Surge / Loon / Quantumult X 配置"></textarea></div>
      <small>导入的节点归到「手动导入」分组。</small></label>
    </div>
    <button type="button" class="telegram-btn primary egress-route-editor-submit" id="egress-node-import-btn">导入节点</button>
  </div>`;
  const previousFocus = document.activeElement;
  if (typeof window.lockBodyScroll === 'function') window.lockBodyScroll();
  document.body.appendChild(overlay);
  let settled = false;
  const close = () => {
    if (settled) return;
    settled = true;
    egressNodeImportOpen = false;
    document.removeEventListener('keydown', onKey, true);
    overlay.remove();
    if (typeof window.unlockBodyScroll === 'function') window.unlockBodyScroll();
    if (previousFocus && previousFocus.isConnected) previousFocus.focus({ preventScroll: true });
  };
  const onKey = event => {
    if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); close(); }
  };
  document.addEventListener('keydown', onKey, true);
  window.bindBackdropClose(overlay, close);
  overlay.querySelector('.egress-picker-close').onclick = close;
  const importButton = overlay.querySelector('#egress-node-import-btn');
  importButton.onclick = async () => {
    const text = overlay.querySelector('#egress-node-import').value.trim();
    if (!text) return Toast.error('先粘贴节点链接');
    importButton.disabled = true;
    importButton.textContent = '导入中…';
    try {
      const result = await API.importEgressNodes(text);
      egressOverviewCache = result;
      egressLoadCollapsedGroups();
      if (egressCollapsedGroups) { egressCollapsedGroups.delete('manual'); egressSaveCollapsedGroups(); }
      close();
      Toast.success(`导入 ${result.imported} 个节点${result.skipped ? `，跳过重复 ${result.skipped} 个` : ''}${result.failed ? `，${result.failed} 个解析失败` : ''}${result.ignored ? `，跳过非节点 ${result.ignored} 个` : ''}`);
      paintEgress(page);
    } catch (error) {
      Toast.error(error.message);
      importButton.disabled = false;
      importButton.textContent = '导入节点';
    }
  };
  overlay.querySelector('#egress-node-import').focus();
}

function egressFilteredNodes(data) {
  const keyword = egressNodeSearch.trim().toLowerCase();
  let nodes = keyword
    ? data.nodes.filter(node => [node.name, node.protocol, node.server]
      .some(value => String(value || '').toLowerCase().includes(keyword)))
    : [...data.nodes];
  if (egressNodeSortByLatency) {
    const rank = node => {
      const result = egressNodeLatency[node.id];
      if (!result) return Number.MAX_SAFE_INTEGER - 1;
      return result.ok ? result.latency_ms : Number.MAX_SAFE_INTEGER;
    };
    nodes.sort((a, b) => rank(a) - rank(b));
  }
  return nodes;
}

function paintEgress(page = document.getElementById('page-egress')) {
  const body = page && page.querySelector('#egress-body');
  if (!body || !egressOverviewCache) return;
  const data = egressOverviewCache;
  egressSeedTestResults(data);
  const kernel = data.kernel || {};
  const tab = (id, label) => `<button type="button" class="egress-subtab is-${id}${egressActiveTab === id ? ' active' : ''}" data-egress-tab="${id}"><span class="egress-subtab-dot" aria-hidden="true"></span>${label}</button>`;
  const kernelShortVersion = (() => {
    const match = String(kernel.version || '').match(/\d+\.\d+\.\d+/);
    return match ? match[0] : '';
  })();
  const kernelPill = kernel.installed
    ? `<span class="egress-header-pill is-ready">内核已就绪${kernelShortVersion ? ' · ' + esc(kernelShortVersion) : ''}</span>`
    : '<span class="egress-header-pill is-missing">内核未安装</span>';
  const header = `<div class="egress-header">
    <div class="egress-header-row">
      <span class="egress-header-pill">默认直连</span>${kernelPill}<button type="button" class="egress-help-btn" id="egress-help" aria-label="出口线路详细说明" title="详细说明">?</button>
    </div>
    <p class="egress-header-desc">每个站点可选反代线路或代理节点出口。</p>
    <div class="egress-header-warning">出口不通直接报错，不回落直连，避免暴露服务器 IP。</div>
    ${kernel.installed ? '' : `<div class="egress-kernel-banner"><span class="egress-kernel-banner-text"><strong>代理内核未安装</strong><small>代理节点出口需要内核才能使用</small></span><button type="button" class="egress-kernel-install-btn" id="egress-kernel-install"${kernel.installing ? ' disabled' : ''}>${kernel.installing ? '正在安装…' : '安装内核'}</button></div>`}
  </div>`;
  const tabs = `<div class="egress-subtabs">${tab('routes', '反代线路')}${tab('nodes', '代理节点')}${tab('assign', '站点出口分配')}</div>`;
  let content = '';
  if (egressActiveTab === 'nodes') {
    content = `<div class="egress-block">
    <p class="egress-tab-hint">节点需内核才能使用，未安装时上方会提示安装。</p>
    <div class="egress-route-head">
      <div class="egress-route-head-title">代理节点 <span class="egress-route-head-count">共 ${data.nodes.length} 个</span></div>
    </div>
    <div class="egress-node-top-actions">
      <button type="button" class="telegram-btn primary" id="egress-sub-add">＋ 添加订阅</button>
      <button type="button" class="telegram-btn" id="egress-node-import-open">粘贴导入节点</button>
    </div>
    <div class="egress-node-toolbar">
      <input type="search" class="form-input egress-node-search" id="egress-node-search" placeholder="搜索节点（名称 / 协议 / 服务器）" value="${esc(egressNodeSearch)}" spellcheck="false">
      <button type="button" class="telegram-btn" id="egress-node-test-all">一键测速</button>
    </div>
    <p class="settings-panel-help" id="egress-node-test-progress" hidden></p>
    <div class="egress-group-list" id="egress-node-list">${egressNodeGroupCards(data, kernel)}</div>
  </div>`;
  } else if (egressActiveTab === 'assign') {
    content = `<div class="egress-block">
    <p class="egress-tab-hint">切换立即生效，正在播放的连接会中断。</p>
    <div class="egress-node-toolbar">
      <input type="search" class="form-input egress-node-search" id="egress-assign-search" placeholder="搜索站点或当前出口" value="${esc(egressAssignSearch)}" spellcheck="false" aria-label="搜索站点出口分配">
      <span class="settings-count-line" id="egress-assign-count">${egressAssignSearch.trim() ? `匹配 ${egressFilteredAssignments(data).length} / 共 ${data.assignments.length} 个站点` : `共 ${data.assignments.length} 个站点`}</span>
    </div>
    <div class="egress-assign-list" id="egress-assign-list">${egressAssignmentRows(data)}</div>
  </div>`;
  } else {
    content = `<div class="egress-block">
    <p class="egress-tab-hint">这里测速只测线路本身，完整链路延迟在站点出口分配里测。</p>
    <div class="egress-route-head">
      <div class="egress-route-head-title">反代线路 <span class="egress-route-head-count">共 ${data.routes.length} 条</span></div>
      <span class="egress-route-head-actions"><button type="button" class="telegram-btn" id="egress-route-test-all">一键测速</button><button type="button" class="telegram-btn primary egress-route-add-btn" id="egress-route-add">＋ 新增线路</button></span>
    </div>
    <div class="egress-route-list">${egressRouteRows(data.routes)}</div>
  </div>`;
  }
  body.innerHTML = header + tabs + content;
  bindSecretToggles(page);
  bindEgress(page);
}

function egressTestLabel(result) {
  if (!result) return '';
  if (result.ok) return `${result.latency_ms} ms${result.status ? ' · HTTP ' + result.status : ''}`;
  return `不通${result.error ? '：' + result.error : ''}`;
}

// Route card actions use one delegated listener instead of per-button
// binding after every repaint: a repaint that throws midway, or a
// button replaced between paint and bind, must not leave 编辑/新增
// silently dead on the phone.
let egressRouteActionsBound = false;
function bindEgressRouteActions() {
  if (egressRouteActionsBound) return;
  egressRouteActionsBound = true;
  document.addEventListener('click', async event => {
    const page = document.getElementById('page-egress');
    if (!page || !page.contains(event.target)) return;
    const add = event.target.closest('#egress-route-add');
    if (add) { openEgressRouteEditor(page, null); return; }
    const edit = event.target.closest('[data-egress-route-edit]');
    if (edit) {
      const route = ((egressOverviewCache && egressOverviewCache.routes) || [])
        .find(item => item.id === Number(edit.dataset.egressRouteEdit));
      if (route) openEgressRouteEditor(page, route);
      else Toast.error('线路数据还没加载好，稍后再试');
      return;
    }
    const del = event.target.closest('[data-egress-route-delete]');
    if (del) {
      const route = ((egressOverviewCache && egressOverviewCache.routes) || [])
        .find(item => item.id === Number(del.dataset.egressRouteDelete));
      const routeImpact = route && route.site_count
        ? `\n\n注意：还有 ${route.site_count} 个站点在使用这条线路，删除会被拒绝，请先把它们改成直连或其他出口。`
        : '\n\n当前没有站点在使用这条线路。';
      if (!await confirmDialog({ title: '删除反代线路', body: `删除反代线路「${route ? route.name : ''}」？此操作不可撤销。${routeImpact}`, confirmText: '删除', danger: true })) return;
      try { await API.deleteEgressRoute(del.dataset.egressRouteDelete); Toast.success('线路已删除'); await loadEgress(page); }
      catch (error) { Toast.error(error.message); }
      return;
    }
    const test = event.target.closest('[data-egress-route-test]');
    if (test && !test.disabled) {
      const result = page.querySelector(`[data-egress-route-result="${test.dataset.egressRouteTest}"]`);
      test.disabled = true;
      if (result) result.textContent = '测速中…';
      try {
        const probe = await API.testEgressRoute(test.dataset.egressRouteTest);
        egressRouteLatency[test.dataset.egressRouteTest] = probe;
        if (result) { result.innerHTML = esc(egressRouteHostLabel(probe)) + (egressTestedAtLabel(probe) ? `<span class="egress-tested-at">${esc(egressTestedAtLabel(probe))}</span>` : ''); result.className = 'egress-route-card-probe' + egressLatencyClass(probe); }
      } catch (error) {
        egressRouteLatency[test.dataset.egressRouteTest] = { ok: false, error: error.message };
        if (result) { result.textContent = '线路不通：' + error.message; result.className = 'egress-route-card-probe is-bad'; }
      } finally { test.disabled = false; }
    }
  });
}

function bindEgress(page) {
  const refresh = async message => {
    if (message) Toast.success(message);
    egressEditingRouteID = 0;
    egressRouteType = 'fixed';
    await loadEgress(page);
  };
  const routeTestAll = page.querySelector('#egress-route-test-all');
  if (routeTestAll) routeTestAll.onclick = async () => {
    const routes = (egressOverviewCache && egressOverviewCache.routes) || [];
    if (!routes.length || routeTestAll.disabled) return;
    routeTestAll.disabled = true;
    let done = 0;
    routeTestAll.textContent = `测速中 0/${routes.length}`;
    await Promise.all(routes.map(async route => {
      const result = page.querySelector(`[data-egress-route-result="${route.id}"]`);
      if (result) result.textContent = '测速中…';
      try {
        const probe = await API.testEgressRoute(route.id);
        egressRouteLatency[route.id] = probe;
        if (result && result.isConnected) { result.innerHTML = esc(egressRouteHostLabel(probe)) + (egressTestedAtLabel(probe) ? `<span class="egress-tested-at">${esc(egressTestedAtLabel(probe))}</span>` : ''); result.className = 'egress-route-card-probe' + egressLatencyClass(probe); }
      } catch (error) {
        egressRouteLatency[route.id] = { ok: false, error: error.message };
        if (result && result.isConnected) { result.textContent = '线路不通：' + error.message; result.className = 'egress-route-card-probe is-bad'; }
      } finally {
        done++;
        if (routeTestAll.isConnected) routeTestAll.textContent = `测速中 ${done}/${routes.length}`;
      }
    }));
    if (routeTestAll.isConnected) { routeTestAll.disabled = false; routeTestAll.textContent = '一键测速'; }
  };
  page.querySelectorAll('[data-egress-tab]').forEach(button => {
    button.onclick = () => {
      button.blur();
      if (button.dataset.egressTab === egressActiveTab) return;
      egressEditingRouteID = 0;
      egressRouteType = 'fixed';
      Router.navigate('egress/' + button.dataset.egressTab);
    };
  });
  const egressHelp = page.querySelector('#egress-help');
  if (egressHelp) egressHelp.onclick = () => confirmDialog({
    title: '出口线路说明',
    body: '每个站点可选反代线路或代理节点出口，默认本机直连。出口不通时直接报错，不会回落本机直连，避免暴露服务器 IP。\n\n反代线路页的测速只测线路本身；完整链路延迟在「站点出口分配」里测，改完立即生效（站点会自动重启，正在播放的连接会中断）。\n\n代理节点需要 xray 内核，未安装时页面顶部会出现红色安装提示。每个订阅一个分组，点标题展开折叠；凭据只存本机，订阅链接打码显示。' + ((egressOverviewCache && egressOverviewCache.kernel && egressOverviewCache.kernel.version) ? '\n\n内核完整版本：' + egressOverviewCache.kernel.version : ''),
    confirmText: '知道了', cancelText: '关闭', centered: true,
  });
  const nodeSearch = page.querySelector('#egress-node-search');
  if (nodeSearch) nodeSearch.oninput = () => {
    egressNodeSearch = nodeSearch.value;
    const list = page.querySelector('#egress-node-list');
    if (list && egressOverviewCache) {
      list.innerHTML = egressNodeGroupCards(egressOverviewCache, egressOverviewCache.kernel || {});
      bindEgressNodeButtons(page, refresh);
      bindEgressGroups(page, refresh);
    }
  };
  const kernelInstall = page.querySelector('#egress-kernel-install');
  if (kernelInstall) kernelInstall.onclick = async () => {
    kernelInstall.disabled = true;
    kernelInstall.textContent = '正在下载 xray 内核…';
    try {
      const result = await API.installEgressKernel();
      if (result.installed) {
        await refresh(`xray 内核已安装：${result.version || ''}`);
        return;
      }
      // Download runs in the background on the server (a synchronous
      // download exceeds the Cloudflare proxy timeout); poll status.
      for (let attempt = 0; attempt < 100; attempt++) {
        await new Promise(resolve => setTimeout(resolve, 3000));
        const overview = await API.getEgress();
        const kernel = overview.kernel || {};
        if (kernel.installed) {
          await refresh(`xray 内核已安装：${kernel.version || ''}`);
          return;
        }
        if (!kernel.installing && kernel.install_error) throw new Error(kernel.install_error);
      }
      throw new Error('内核下载超时，请稍后刷新页面查看是否已安装');
    } catch (error) {
      Toast.error(error.message);
      kernelInstall.disabled = false;
      kernelInstall.textContent = '安装内核';
    }
  };
  bindEgressRouteActions();
  const testAllButton = page.querySelector('#egress-node-test-all');
  if (testAllButton) testAllButton.onclick = async () => {
    const allNodes = (egressOverviewCache && egressOverviewCache.nodes) || [];
    const nodes = allNodes.filter(node => egressNodeGroupEnabled(egressOverviewCache, node));
    if (!allNodes.length) return Toast.error('还没有代理节点');
    if (!nodes.length) return Toast.error('所有分组都已关闭，先打开分组开关再测速');
    const progress = page.querySelector('#egress-node-test-progress');
    testAllButton.disabled = true;
    let done = 0;
    const queue = [...nodes];
    const worker = async () => {
      while (queue.length) {
        const node = queue.shift();
        try { egressNodeLatency[node.id] = await API.testEgressNode(node.id); }
        catch (error) { egressNodeLatency[node.id] = { ok: false, error: error.message }; }
        done++;
        if (progress) { progress.hidden = false; progress.textContent = `测速中 ${done}/${nodes.length}…`; }
      }
    };
    await Promise.all(Array.from({ length: Math.min(8, nodes.length) }, worker));
    egressNodeSortByLatency = true;
    const okCount = nodes.filter(node => egressNodeLatency[node.id] && egressNodeLatency[node.id].ok).length;
    Toast.success(`测速完成：${okCount}/${nodes.length} 个节点可用，已按延迟排序`);
    paintEgress(page);
  };
  const assignSearch = page.querySelector('#egress-assign-search');
  if (assignSearch) assignSearch.oninput = () => {
    egressAssignSearch = assignSearch.value;
    const list = page.querySelector('#egress-assign-list');
    if (list && egressOverviewCache) {
      list.innerHTML = egressAssignmentRows(egressOverviewCache);
      bindEgressAssign(page);
    }
    const count = page.querySelector('#egress-assign-count');
    if (count && egressOverviewCache) {
      count.textContent = egressAssignSearch.trim()
        ? `匹配 ${egressFilteredAssignments(egressOverviewCache).length} / 共 ${egressOverviewCache.assignments.length} 个站点`
        : `共 ${egressOverviewCache.assignments.length} 个站点`;
    }
  };
  const subAdd = page.querySelector('#egress-sub-add');
  if (subAdd) subAdd.onclick = () => openEgressSubscriptionEditor(page, null);
  const nodeImportOpen = page.querySelector('#egress-node-import-open');
  if (nodeImportOpen) nodeImportOpen.onclick = () => openEgressNodeImport(page);
  bindEgressGroups(page, refresh);
  bindEgressNodeButtons(page, refresh);
  bindEgressAssign(page);
}

function bindEgressGroups(page, refresh) {
  // Group switch (.104): off hides the group's nodes from the exit
  // picker and speed tests; sites already using one keep working.
  page.querySelectorAll('[data-egress-group-enabled]').forEach(input => {
    input.onchange = async () => {
      const key = input.dataset.egressGroupEnabled;
      const enabled = input.checked;
      const group = egressNodeGroups(egressOverviewCache).find(item => item.key === key);
      const title = group && group.sub ? group.sub.name : '手动导入';
      if (!enabled && group) {
        const inUse = group.nodes.filter(node => node.site_count > 0);
        if (inUse.length && !await confirmDialog({
          title: '关闭分组', centered: true,
          body: `「${title}」里有 ${inUse.length} 个节点正在被站点使用：${inUse.map(node => node.name).join('、')}。\n\n关闭后这些站点照常使用该节点，但分组的节点不再出现在站点分配里，也不会参与一键测速。`,
          confirmText: '确认关闭',
        })) { input.checked = true; return; }
      }
      input.disabled = true;
      try {
        egressOverviewCache = key === 'manual'
          ? await API.setEgressManualGroupEnabled(enabled)
          : await API.setEgressSubscriptionEnabled(Number(key.slice(4)), enabled);
        Toast.success(enabled ? `「${title}」已打开` : `「${title}」已关闭，节点不在站点分配里显示`);
        paintEgress(page);
      } catch (error) {
        Toast.error(error.message);
        input.checked = !enabled;
        input.disabled = false;
      }
    };
  });
  // Per-group 一键测速 (.104): only this group's nodes (visible ones
  // while searching), concurrent, results persisted server-side.
  page.querySelectorAll('[data-egress-group-test]').forEach(button => {
    button.onclick = async () => {
      const key = button.dataset.egressGroupTest;
      const group = egressNodeGroups(egressOverviewCache).find(item => item.key === key);
      if (!group || button.disabled) return;
      const visibleIDs = new Set(egressFilteredNodes(egressOverviewCache).map(node => node.id));
      const nodes = egressNodeSearch.trim() ? group.nodes.filter(node => visibleIDs.has(node.id)) : group.nodes;
      if (!nodes.length) return Toast.error('这个分组还没有节点');
      button.disabled = true;
      let done = 0;
      button.textContent = `测速中 0/${nodes.length}`;
      const queue = [...nodes];
      const worker = async () => {
        while (queue.length) {
          const node = queue.shift();
          try { egressNodeLatency[node.id] = await API.testEgressNode(node.id); }
          catch (error) { egressNodeLatency[node.id] = { ok: false, error: error.message }; }
          done++;
          button.textContent = `测速中 ${done}/${nodes.length}`;
        }
      };
      await Promise.all(Array.from({ length: Math.min(8, nodes.length) }, worker));
      egressNodeSortByLatency = true;
      const okCount = nodes.filter(node => egressNodeLatency[node.id] && egressNodeLatency[node.id].ok).length;
      Toast.success(`测速完成：${okCount}/${nodes.length} 个节点可用，已按延迟排序`);
      paintEgress(page);
    };
  });
  page.querySelectorAll('[data-egress-group-toggle]').forEach(button => {
    button.onclick = () => {
      const key = button.dataset.egressGroupToggle;
      const groups = egressNodeGroups(egressOverviewCache);
      egressLoadCollapsedGroups();
      if (egressCollapsedGroups === null) {
        egressCollapsedGroups = new Set(groups.filter((group, index) => index !== 0).map(group => group.key));
      }
      if (egressCollapsedGroups.has(key)) egressCollapsedGroups.delete(key);
      else egressCollapsedGroups.add(key);
      egressSaveCollapsedGroups();
      paintEgress(page);
    };
  });
  page.querySelectorAll('[data-egress-sub-refresh]').forEach(button => {
    button.onclick = async () => {
      button.disabled = true;
      button.textContent = '更新中…';
      try {
        const result = await API.refreshEgressSubscription(button.dataset.egressSubRefresh);
        egressOverviewCache = result;
        Toast.success(`订阅已更新：新增 ${result.imported || 0}，更新 ${result.skipped || 0}，移除 ${result.removed || 0}`);
        paintEgress(page);
      } catch (error) {
        Toast.error(error.message);
        button.disabled = false;
        button.textContent = '立即更新';
      }
    };
  });
  page.querySelectorAll('[data-egress-sub-edit]').forEach(button => {
    button.onclick = () => {
      const sub = ((egressOverviewCache && egressOverviewCache.subscriptions) || [])
        .find(item => item.id === Number(button.dataset.egressSubEdit));
      if (sub) openEgressSubscriptionEditor(page, sub);
    };
  });
  page.querySelectorAll('[data-egress-sub-delete]').forEach(button => {
    button.onclick = async () => {
      const sub = ((egressOverviewCache && egressOverviewCache.subscriptions) || [])
        .find(item => item.id === Number(button.dataset.egressSubDelete));
      const inUse = ((egressOverviewCache && egressOverviewCache.nodes) || [])
        .filter(node => node.subscription_id === Number(button.dataset.egressSubDelete) && node.site_count > 0);
      const note = inUse.length
        ? `\n\n其中 ${inUse.length} 个节点正在被站点使用，会保留并移到「手动导入」：${inUse.map(node => node.name).join('、')}`
        : '';
      if (!await confirmDialog({ title: '删除订阅', body: `删除订阅「${sub ? sub.name : ''}」和它的 ${sub ? sub.node_count : 0} 个节点？此操作不可撤销。${note}`, confirmText: '删除', danger: true })) return;
      button.disabled = true;
      try {
        const result = await API.deleteEgressSubscription(button.dataset.egressSubDelete);
        egressOverviewCache = result;
        const kept = (result.kept_in_use || []).length;
        Toast.success(`订阅已删除${kept ? `，${kept} 个在用节点已保留到手动导入` : ''}`);
        paintEgress(page);
      } catch (error) {
        Toast.error(error.message);
        button.disabled = false;
      }
    };
  });
}

function bindEgressNodeButtons(page, refresh) {
  page.querySelectorAll('[data-egress-node-test]').forEach(button => {
    button.onclick = async () => {
      const result = page.querySelector(`[data-egress-node-result="${button.dataset.egressNodeTest}"]`);
      button.disabled = true;
      if (result) result.textContent = '测速中…';
      try {
        const probe = await API.testEgressNode(button.dataset.egressNodeTest);
        egressNodeLatency[button.dataset.egressNodeTest] = probe;
        if (result) result.textContent = egressTestLabel(probe);
        const row = button.closest('.egress-node-row');
        const latencyCell = row && row.querySelector('.egress-node-latency');
        if (latencyCell) {
          latencyCell.textContent = probe.ok ? `${probe.latency_ms} ms` : '不通';
          latencyCell.className = 'egress-node-latency' + egressLatencyClass(probe);
        }
        const testedCell = row && row.querySelector('[data-egress-node-tested]');
        if (testedCell) testedCell.textContent = egressTestedAtLabel(probe);
      } catch (error) {
        if (result) result.textContent = '不通：' + error.message;
      } finally { button.disabled = false; }
    };
  });
  page.querySelectorAll('[data-egress-node-delete]').forEach(button => {
    button.onclick = async () => {
      const node = (egressOverviewCache.nodes || []).find(item => item.id === Number(button.dataset.egressNodeDelete));
      const nodeImpact = node && node.site_count
        ? `\n\n注意：还有 ${node.site_count} 个站点在使用这个节点，删除会被拒绝，请先把它们改成直连或其他出口。`
        : '\n\n当前没有站点在使用这个节点。';
      if (!await confirmDialog({ title: '删除代理节点', body: `删除代理节点「${node ? node.name : ''}」？节点凭据将一并删除，此操作不可撤销。${nodeImpact}`, confirmText: '删除', danger: true })) return;
      try { await API.deleteEgressNode(button.dataset.egressNodeDelete); await refresh('节点已删除'); }
      catch (error) { Toast.error(error.message); }
    };
  });
}

function bindEgressAssign(page) {
  page.querySelectorAll('[data-egress-picker]').forEach(card => {
    card.onclick = () => openEgressPicker(page, Number(card.dataset.egressPicker));
    card.onkeydown = event => {
      if (event.target !== card) return;
      if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); openEgressPicker(page, Number(card.dataset.egressPicker)); }
    };
  });
  page.querySelectorAll('[data-egress-media-relay-help]').forEach(button => {
    button.onclick = event => {
      event.stopPropagation();
      confirmDialog({ title: '媒体302经VPS中转', centered: true, body: '媒体302经VPS中转，仅反代线路可用。出口线路把播放器跳转到别的地址时，改由本机服务器转发，流量和速度能在日志里看到，但占用本机带宽；关闭则播放器直连跳转地址，流量不经过本机。播放回源的跳转由自动发现管，不受这个开关影响。', confirmText: '知道了' });
    };
  });
  page.querySelectorAll('[data-egress-media-relay]').forEach(button => {
    button.onclick = async event => {
      event.stopPropagation();
      const site = egressOverviewCache && egressOverviewCache.assignments.find(item => item.site_id === Number(button.dataset.egressMediaRelay));
      if (!site || button.disabled) return;
      button.disabled = true;
      try {
        egressOverviewCache = await API.setSiteMediaRedirectRelay(site.site_id, !site.media_redirect_relay);
        Toast.success(site.media_redirect_relay ? '已关闭媒体302经VPS中转' : '已打开媒体302经VPS中转');
      } catch (error) { Toast.error(error.message); }
      const list = page.querySelector('#egress-assign-list');
      if (list && egressOverviewCache) { list.innerHTML = egressAssignmentRows(egressOverviewCache); bindEgressAssign(page); }
    };
  });
  page.querySelectorAll('[data-egress-badge-test]').forEach(button => {
    button.onclick = async event => {
      event.stopPropagation();
      const site = egressOverviewCache && egressOverviewCache.assignments.find(item => item.site_id === Number(button.dataset.egressBadgeTest));
      if (!site || button.disabled) return;
      button.disabled = true;
      button.textContent = '测速中…';
      await egressTestOne(site.egress_type, site.egress_id, site.site_id);
      const list = page.querySelector('#egress-assign-list');
      if (list && egressOverviewCache) {
        list.innerHTML = egressAssignmentRows(egressOverviewCache);
        bindEgressAssign(page);
      }
    };
  });
}
