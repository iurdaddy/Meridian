// Toast notification system
const Toast = {
  show(msg, type, duration) {
    const container = document.getElementById('toast-container');
    const el = document.createElement('div');
    el.className = 'toast ' + (type || 'info');
    el.textContent = msg;
    container.appendChild(el);
    setTimeout(() => {
      el.classList.add('out');
      setTimeout(() => el.remove(), 300);
    }, duration || 3000);
  },
  success(msg) { this.show(msg, 'success'); },
  error(msg) { this.show(msg, 'error', 5000); },
  info(msg) { this.show(msg, 'info'); },
};

// Backdrop-tap close that cannot misfire: on iOS the sheet moves when
// the keyboard dismisses, so a tap that starts on a button inside the
// sheet can end with the click target on the overlay and close the
// dialog without saving. Only close when the press both starts and
// ends on the backdrop itself.
window.bindBackdropClose = function(overlay, close) {
  let downOnBackdrop = false;
  let upOnBackdrop = false;
  overlay.addEventListener('pointerdown', event => { downOnBackdrop = event.target === overlay; upOnBackdrop = false; });
  overlay.addEventListener('pointerup', event => { upOnBackdrop = event.target === overlay; });
  overlay.addEventListener('click', event => {
    // The sheet moves while the keyboard dismisses: a tap aimed at a
    // button can start on the backdrop and end on the button (click
    // target is then the overlay). Only a press that both starts and
    // ends on the backdrop counts as tap-outside-to-close.
    if (downOnBackdrop && upOnBackdrop && event.target === overlay) close();
    downOnBackdrop = false;
    upOnBackdrop = false;
  });
};

// Egress badge shared by dashboard + site cards (.115): name, type
// pill, and a ? button that shows the route link / node address.
window.egressBadgeHTML = function(site) {
  const type = site.egress_type || 'direct';
  const name = site.egress_name || '本机直连';
  const pill = type === 'route' ? '<span class="egress-type-pill">反代线路</span>'
    : type === 'node' ? '<span class="egress-type-pill">代理节点</span>' : '';
  const info = type === 'direct' ? ''
    : `<button type="button" class="egress-info-btn" data-egress-info aria-label="查看出口链接" data-egress-name="${esc(name)}" data-egress-detail="${esc(site.egress_detail || '')}">?</button>`;
  return `<span class="egress-badge"><span class="egress-badge-name" title="${esc(name)}">${esc(name)}</span>${pill}${info}</span>`;
};
document.addEventListener('click', async event => {
  const btn = event.target.closest && event.target.closest('[data-egress-info]');
  if (!btn) return;
  event.preventDefault();
  event.stopPropagation();
  const detail = btn.dataset.egressDetail || '';
  const accepted = await confirmDialog({
    title: btn.dataset.egressName || '出口线路',
    body: detail || '没有可显示的链接',
    confirmText: '复制',
    cancelText: '关闭',
    centered: true,
  });
  if (accepted && detail) {
    const link = detail.includes(' · ') ? detail.split(' · ').slice(1).join(' · ') : detail;
    try { await navigator.clipboard.writeText(link); Toast.success('已复制'); }
    catch (_) { Toast.error('复制失败，长按手动复制'); }
  }
});

// In-panel confirmation dialog replacing native confirm(): same glass
// look as the rest of the panel, but deliberately lightweight like the
// log ban dialog (near-opaque fill, no blur, no animation)
// so iOS compositing never freezes taps. Returns Promise<boolean>.
let confirmDialogOpen = false;
window.confirmDialog = function(options) {
  const opts = options || {};
  if (confirmDialogOpen) return Promise.resolve(false);
  confirmDialogOpen = true;
  return new Promise(resolve => {
    const overlay = document.createElement('div');
    overlay.className = 'confirm-dialog-overlay';
    const dialog = document.createElement('div');
    dialog.className = 'confirm-dialog' + (opts.centered ? ' is-centered' : '');
    dialog.setAttribute('role', 'alertdialog');
    dialog.setAttribute('aria-modal', 'true');
    const title = document.createElement('h3');
    title.textContent = opts.title || '请确认';
    dialog.appendChild(title);
    if (opts.detail) {
      const detail = document.createElement('div');
      detail.className = 'confirm-dialog-detail';
      const caption = document.createElement('div');
      caption.className = 'confirm-dialog-detail-caption';
      caption.textContent = opts.detail.caption || '';
      const flow = document.createElement('div');
      flow.className = 'confirm-dialog-detail-flow';
      const from = document.createElement('span');
      from.textContent = opts.detail.from || '';
      const arrow = document.createElement('span');
      arrow.className = 'confirm-dialog-detail-arrow';
      arrow.textContent = '→';
      const to = document.createElement('span');
      to.className = 'confirm-dialog-detail-to';
      to.textContent = opts.detail.to || '';
      flow.append(from, arrow, to);
      detail.append(caption, flow);
      dialog.appendChild(detail);
    }
    String(opts.body || '').split(/\n\n+/).filter(Boolean).forEach(text => {
      const para = document.createElement('p');
      para.textContent = text;
      dialog.appendChild(para);
    });
    const actions = document.createElement('div');
    actions.className = 'confirm-dialog-actions';
    const cancel = document.createElement('button');
    cancel.type = 'button';
    cancel.className = 'btn-modal secondary';
    cancel.textContent = opts.cancelText || '取消';
    const confirm = document.createElement('button');
    confirm.type = 'button';
    confirm.className = 'btn-modal primary' + (opts.danger ? ' danger-filled' : '');
    confirm.textContent = opts.confirmText || '确认';
    actions.append(cancel, confirm);
    dialog.appendChild(actions);
    overlay.appendChild(dialog);
    const previousFocus = document.activeElement;
    if (typeof window.lockBodyScroll === 'function') window.lockBodyScroll();
    document.body.appendChild(overlay);
    let settled = false;
    const finish = value => {
      if (settled) return;
      settled = true;
      confirmDialogOpen = false;
      document.removeEventListener('keydown', onKey, true);
      overlay.remove();
      if (typeof window.unlockBodyScroll === 'function') window.unlockBodyScroll();
      if (previousFocus && previousFocus.isConnected) previousFocus.focus({ preventScroll: true });
      resolve(value);
    };
    const onKey = event => {
      if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); finish(false); }
      if (event.key === 'Enter' && document.activeElement !== cancel) { event.preventDefault(); finish(true); }
    };
    document.addEventListener('keydown', onKey, true);
    cancel.onclick = () => finish(false);
    confirm.onclick = () => finish(true);
    window.bindBackdropClose(overlay, () => finish(false));
    cancel.focus({ preventScroll: true });
  });
};
