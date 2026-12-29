const Router = {
  routes: Object.create(null),
  current: null,
  // Full hash without '#', e.g. 'global-settings/egress/nodes'.
  currentHash: '',
  // Segments after the page name, e.g. ['egress', 'nodes'].
  subpath: [],
  initialized: false,
  _suppressNext: false,
  pageMeta: {
    dashboard: '仪表盘',
    sites: '站点管理',
    egress: '出口线路',
    'request-logs': '日志记录',
    'telegram-report': 'Telegram Bot',
    'settings-tls': 'TLS 设置',
    'global-settings': '全局设置',
    'backup-restore': '备份与恢复',
    account: '账户',
    diagnostics: '故障诊断',
  },
  parentRoutes: new Set(['settings-tls', 'telegram-report', 'backup-restore']),

  register(path, handler) {
    this.routes[path] = handler;
  },

  navigate(path) {
    location.hash = path;
  },

  // Rewrite the hash without firing hashchange (canonical deep link
  // for the section/tab already on screen, so refresh keeps it).
  replaceHash(path) {
    this.currentHash = path;
    this.subpath = path.split('/').slice(1);
    if (typeof history !== 'undefined' && typeof history.replaceState === 'function') {
      history.replaceState(null, '', '#' + path);
    } else {
      this._suppressNext = true;
      location.hash = path;
    }
  },

  resolve() {
    if (this._suppressNext) {
      this._suppressNext = false;
      return;
    }
    const fullHash = location.hash.slice(1) || 'dashboard';
    const segments = fullHash.split('/').filter(Boolean);
    const hash = segments[0] || 'dashboard';
    if (hash === 'traffic') {
      location.hash = 'dashboard';
      return;
    }
    // 出口线路 moved out of global settings (.119); old deep links
    // #global-settings/egress[/tab] land on the new page.
    if (hash === 'global-settings' && segments[1] === 'egress') {
      location.hash = 'egress' + (segments[2] ? '/' + segments[2] : '');
      return;
    }
    const previous = this.current;
    const previousHash = this.currentHash;
    // Leaving global settings, or switching its section, with unsaved
    // edits needs confirmation; cancelling restores the old hash.
    const leavingSettings = previous === 'global-settings'
      && (hash !== 'global-settings'
        || (segments[1] && previousHash.split('/')[1] && segments[1] !== previousHash.split('/')[1]));
    if (leavingSettings && typeof confirmLeaveSettings === 'function'
      && !this._leaveSettingsApproved) {
      // Custom dialog is async: stay on the settings hash until the
      // user decides, then replay the navigation if approved.
      this._suppressNext = true;
      location.hash = previousHash || previous;
      if (!this._leaveSettingsPending) {
        this._leaveSettingsPending = true;
        Promise.resolve(confirmLeaveSettings()).then(approved => {
          this._leaveSettingsPending = false;
          if (approved) {
            this._leaveSettingsApproved = true;
            location.hash = fullHash;
          }
        });
      }
      return;
    }
    this._leaveSettingsApproved = false;

    if (previous === 'dashboard' && hash !== 'dashboard' && typeof stopDashSSE === 'function') {
      stopDashSSE();
    }
    if (previous === 'request-logs' && hash !== 'request-logs' && typeof stopRequestLogRefresh === 'function') {
      stopRequestLogRefresh();
    }

    this.current = hash;
    this.currentHash = fullHash;
    this.subpath = segments.slice(1);

    let activeNav = null;
    document.querySelectorAll('.topnav-link').forEach(link => {
      const active = link.dataset.page === hash || (link.dataset.page === 'global-settings' && this.parentRoutes.has(hash));
      link.classList.toggle('active', active);
      if (typeof link.setAttribute === 'function' && typeof link.removeAttribute === 'function') {
        if (active) link.setAttribute('aria-current', 'page');
        else link.removeAttribute('aria-current');
      }
      if (active) activeNav = link;
    });
    const accountButton = document.getElementById('avatar-btn');
    if (accountButton) {
      const active = hash === 'account';
      accountButton.classList.toggle('active', active);
      if (typeof accountButton.setAttribute === 'function' && typeof accountButton.removeAttribute === 'function') {
        if (active) accountButton.setAttribute('aria-current', 'page');
        else accountButton.removeAttribute('aria-current');
      }
    }
    document.querySelectorAll('.mobile-tab').forEach(tab => {
      const active = tab.dataset.page === hash;
      tab.classList.toggle('active', active);
      if (typeof tab.setAttribute === 'function' && typeof tab.removeAttribute === 'function') {
        if (active) tab.setAttribute('aria-current', 'page');
        else tab.removeAttribute('aria-current');
      }
    });

    const meta = this.pageMeta[hash] || hash;
    const title = document.getElementById('app-page-title');
    const icon = document.getElementById('app-page-icon');
    if (title) title.textContent = meta;
    document.title = `${meta} — Meridian`;
    if (icon && hash === 'account') {
      icon.innerHTML = '<svg viewBox="0 0 24 24"><circle cx="12" cy="8" r="4"/><path d="M4 21a8 8 0 0 1 16 0"/></svg>';
    } else if (icon && activeNav && typeof activeNav.querySelector === 'function') {
      const svg = activeNav.querySelector('svg');
      if (svg) icon.innerHTML = svg.outerHTML;
    }

    document.querySelectorAll('.page').forEach(page => {
      page.classList.remove('active', 'page-entering');
    });
    const target = document.getElementById('page-' + hash);
    if (target) {
      target.classList.add('active');
    }

    const handler = this.routes[hash];
    if (handler) handler();
  },

  init() {
    if (this.initialized) return;
    window.addEventListener('hashchange', () => this.resolve());
    this.initialized = true;
  }
};
