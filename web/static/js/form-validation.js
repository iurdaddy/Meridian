// Shared validation for settings and site editors, including inactive tabs.
function parseBoundedInteger(value, min = 0, max = Number.MAX_SAFE_INTEGER) {
  const raw = String(value ?? '').trim();
  if (!/^\d+$/.test(raw)) return null;
  const number = Number(raw);
  return Number.isSafeInteger(number) && number >= min && number <= max ? number : null;
}

function fieldValidationMessage(input) {
  if (input.disabled || input.type === 'hidden' || input.closest('[hidden]')) return '';
  const raw = input.value.trim();
  if (input.type === 'number') {
    const min = input.min === '' ? 0 : Number(input.min);
    const max = input.max === '' ? Number.MAX_SAFE_INTEGER : Number(input.max);
    if ((!raw && (input.required || input.validity.badInput)) ||
        (raw && parseBoundedInteger(raw, min, max) === null)) {
      return input.max === '' ? `请输入不小于 ${min} 的整数` : `请输入 ${min}–${max} 之间的整数`;
    }
  }
  if (input.required && !raw) return '请填写此项';
  if (input.validity.tooLong) return `最多填写 ${input.maxLength} 个字符`;
  if (input.validity.typeMismatch) return input.type === 'email' ? '请输入有效的邮箱地址' : '请检查填写格式';
  return '';
}

let fieldErrorSequence = 0;
function setFieldError(input, message) {
  let error = input._validationError;
  if (!error && message) {
    error = document.createElement('small');
    error.id = `field-error-${++fieldErrorSequence}`;
    error.className = 'field-error';
    error.setAttribute('aria-live', 'polite');
    const settingsField = input.closest('.settings-field, .telegram-field');
    if (settingsField) settingsField.appendChild(error);
    else input.insertAdjacentElement('afterend', error);
    input._validationError = error;
  }
  if (error) {
    error.textContent = message;
    error.hidden = !message;
    const descriptions = new Set((input.getAttribute('aria-describedby') || '').split(/\s+/).filter(Boolean));
    if (message) descriptions.add(error.id);
    else descriptions.delete(error.id);
    if (descriptions.size) input.setAttribute('aria-describedby', [...descriptions].join(' '));
    else input.removeAttribute('aria-describedby');
  }
  if (message) input.setAttribute('aria-invalid', 'true');
  else input.removeAttribute('aria-invalid');
}

function focusInvalidField(input) {
  const panel = input.closest('.site-modal-panel');
  if (panel) document.getElementById(panel.getAttribute('aria-labelledby'))?.click();
  for (let parent = input.parentElement; parent; parent = parent.parentElement) {
    if (parent.tagName === 'DETAILS') parent.open = true;
  }
  input.focus({ preventScroll: true });
  input.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
}

function rejectField(input, message) {
  setFieldError(input, message);
  focusInvalidField(input);
  return false;
}

function validateFields(root) {
  let firstInvalid = null;
  root.querySelectorAll('input, select, textarea').forEach(input => {
    const message = fieldValidationMessage(input);
    setFieldError(input, message);
    if (message && !firstInvalid) firstInvalid = input;
  });
  if (firstInvalid) focusInvalidField(firstInvalid);
  return !firstInvalid;
}

function bindFieldValidation(root) {
  if (root._fieldValidationBound) return;
  root._fieldValidationBound = true;
  const validateInput = event => {
    const input = event.target;
    if (!input.matches('input, select, textarea')) return;
    if (input.type === 'number' || input.hasAttribute('aria-invalid')) {
      setFieldError(input, fieldValidationMessage(input));
    }
  };
  root.addEventListener('input', validateInput);
  root.addEventListener('change', validateInput);
  root.addEventListener('focusout', validateInput);
}

// Shared show/hide toggle for sensitive fields (tokens, subscription
// URLs, passwords). Fields stay type=password until the user taps 显示.
function bindSecretToggles(root = document) {
  root.querySelectorAll('.secret-toggle[data-toggle-target]').forEach(btn => {
    if (btn._secretToggleBound) return;
    btn._secretToggleBound = true;
    btn.addEventListener('click', () => {
      const target = document.getElementById(btn.dataset.toggleTarget);
      if (!target) return;
      const reveal = target.type === 'password';
      target.type = reveal ? 'text' : 'password';
      btn.textContent = reveal ? '隐藏' : '显示';
      btn.setAttribute('aria-pressed', reveal ? 'true' : 'false');
      btn.setAttribute('aria-label', (reveal ? '隐藏' : '显示') + (btn.dataset.toggleLabel || '敏感内容'));
    });
  });
}

function secretToggleButton(targetId, label) {
  return `<button type="button" class="secret-toggle" data-toggle-target="${targetId}" data-toggle-label="${label}" aria-label="显示${label}" aria-pressed="false">显示</button>`;
}

// Unified loading placeholder: shimmering skeleton lines plus a label,
// used instead of bare "正在加载…" text across pages.
function loadingSkeletonHTML(label) {
  return `<div class="loading-skeleton" role="status" aria-label="${label}"><span class="skeleton-line skeleton-line-wide"></span><span class="skeleton-line"></span><span class="skeleton-line skeleton-line-narrow"></span><span class="loading-skeleton-label">${label}</span></div>`;
}

// --- Shared format validators (mirror the server-side rules) ---

// One bound entry domain, same rule as the server: fully-qualified
// ASCII DNS name, no scheme/port/path/wildcard/IP.
function validateHostname(value) {
  const host = String(value || '').trim().toLowerCase().replace(/\.$/, '');
  if (!host) return '不能为空';
  if (host.length > 253 || !host.includes('.')) return '需为完整域名，如 emby.example.com';
  if (/[/:*[\]\s]/.test(host)) return '不要带协议、端口、路径或通配符';
  if (/^\d+\.\d+\.\d+\.\d+$/.test(host)) return '不能填 IP 地址';
  for (const label of host.split('.')) {
    if (!label || label.length > 63 || label.startsWith('-') || label.endsWith('-')) return '域名格式不正确';
    if (!/^[a-z0-9-]+$/.test(label)) return '只能用英文字母、数字和连字符（中文域名请用 punycode）';
  }
  return '';
}

// Parse the multi-domain field into per-item results for preview.
function parseDomainList(raw) {
  const items = String(raw || '').split(/[,;\s]+/).map(v => v.trim()).filter(Boolean);
  const seen = new Set();
  return items.map(item => {
    const host = item.toLowerCase().replace(/\.$/, '');
    let error = validateHostname(item);
    if (!error && seen.has(host)) error = '重复，将自动去重';
    seen.add(host);
    return { value: item, host, error, duplicate: error.startsWith('重复') };
  });
}

function validateIPv4(value) {
  const parts = String(value).split('.');
  return parts.length === 4 && parts.every(part => /^\d{1,3}$/.test(part) && Number(part) <= 255
    && (part === '0' || !part.startsWith('0')));
}

function validateIPv6(value) {
  const text = String(value).toLowerCase();
  if (!text.includes(':')) return false;
  const halves = text.split('::');
  if (halves.length > 2) return false;
  const groupsOf = part => {
    if (part === '') return [];
    const groups = part.split(':');
    const last = groups[groups.length - 1];
    if (last.includes('.')) {
      if (!validateIPv4(last)) return null;
      groups.splice(groups.length - 1, 1, '0', '0');
    }
    return groups.every(g => /^[0-9a-f]{1,4}$/.test(g)) ? groups : null;
  };
  if (halves.length === 2) {
    const left = groupsOf(halves[0]), right = groupsOf(halves[1]);
    return !!left && !!right && left.length + right.length < 8;
  }
  const groups = groupsOf(text);
  return !!groups && groups.length === 8;
}

// One IP or CIDR entry (allowlist / blocklist), '' when valid.
function validateIPOrCIDR(value) {
  const entry = String(value || '').trim();
  if (!entry) return '不能为空';
  const slash = entry.lastIndexOf('/');
  const address = slash >= 0 ? entry.slice(0, slash) : entry;
  const prefix = slash >= 0 ? entry.slice(slash + 1) : null;
  const v4 = validateIPv4(address);
  const v6 = !v4 && validateIPv6(address);
  if (!v4 && !v6) return '不是有效的 IP 地址';
  if (prefix !== null) {
    if (!/^\d+$/.test(prefix)) return '网段前缀需为数字';
    const max = v4 ? 32 : 128;
    if (Number(prefix) > max) return `网段前缀需在 0–${max} 之间`;
  }
  return '';
}

// Parse a one-per-line IP list into per-line results.
function parseIPList(raw) {
  return String(raw || '').split('\n')
    .map((line, index) => ({ line: index + 1, value: line.trim() }))
    .filter(item => item.value)
    .map(item => ({ ...item, error: validateIPOrCIDR(item.value) }));
}

function parseGeoCodes(raw) {
  return String(raw || '').split(/[\s,;，；]+/).map(v => v.trim()).filter(Boolean)
    .map(value => ({
      value,
      code: value.toUpperCase(),
      error: /^[A-Za-z]{2}$/.test(value) ? '' : '应为两位字母代码，如 CN、TW',
    }));
}

// --- Disabled-button reason tooltip ---
// Disabled buttons swallow clicks, so explain why via title plus a
// CSS tooltip driven by data-disabled-reason (hover / focus-within).
function setDisabledReason(element, reason) {
  if (!element) return;
  if (reason) {
    element.dataset.disabledReason = reason;
    element.title = reason;
    element.setAttribute('aria-disabled', 'true');
  } else {
    delete element.dataset.disabledReason;
    element.removeAttribute('title');
    element.removeAttribute('aria-disabled');
  }
}

// --- Chinese file picker (native button text follows browser locale) ---
function filePickerHTML(id, accept, buttonLabel = '选择文件') {
  return `<span class="file-picker"><input class="file-picker-input" id="${id}" type="file" accept="${accept}" tabindex="-1" aria-hidden="true"><button type="button" class="telegram-btn file-picker-btn" data-file-picker="${id}">${buttonLabel}</button><span class="file-picker-name" data-file-picker-name="${id}">未选择文件</span></span>`;
}

function bindFilePickers(root = document) {
  root.querySelectorAll('[data-file-picker]').forEach(button => {
    if (button._filePickerBound) return;
    button._filePickerBound = true;
    const input = document.getElementById(button.dataset.filePicker);
    const name = root.querySelector(`[data-file-picker-name="${button.dataset.filePicker}"]`);
    if (!input) return;
    button.addEventListener('click', () => input.click());
    input.addEventListener('change', () => {
      if (name) name.textContent = input.files && input.files[0] ? input.files[0].name : '未选择文件';
    });
  });
}
