// Diagnostics page
function renderDiag() {
  const page = document.getElementById('page-diagnostics');
  page.innerHTML = `
    <div class="diagnostics-layout fade-up">
      <main class="settings-content">
        <div class="diag-toolbar fade-up stagger-1">
          <select class="form-select" id="diag-select" aria-label="选择诊断站点">
            <option value="">加载中...</option>
          </select>
          <button class="btn-scan" id="btn-scan" disabled title="正在加载站点…" data-disabled-reason="正在加载站点…">开始诊断</button>
        </div>
        <div class="diag-grid" id="diag-grid">
          <div class="diag-card diag-card-wide fade-up stagger-2">
            <div class="diag-empty">选择站点后开始诊断，将依次检测以下项目（只读探测，不改配置）：</div>
            <ul class="diag-checklist">
              <li><strong>主回源健康</strong>：可达性、Emby 版本、响应延迟与探针结果</li>
              <li><strong>主回源 TLS</strong>：证书是否有效、颁发机构与到期时间</li>
              <li><strong>播放回源</strong>：单独配置时检测其健康与 TLS，未配置则说明复用主回源</li>
              <li><strong>备用线路</strong>：配置了 failover 时逐条探测可用性与延迟</li>
              <li><strong>请求头配置</strong>：发往上游的 UA / Client / Version 是否按预期改写</li>
              <li><strong>代理状态</strong>：本地反代是否运行、入口模式与端口监听状态</li>
            </ul>
          </div>
        </div>
      </main>
    </div>
  `;

  bindGlobalSettingsNav(page);
  loadDiagSites();
  document.getElementById('btn-scan').onclick = runDiag;
}

async function loadDiagSites() {
  try {
    const sites = await API.listSites();
    const sel = document.getElementById('diag-select');
    if (!sites || sites.length === 0) {
      sel.innerHTML = '<option value="">暂无站点</option>';
      setDisabledReason(document.getElementById('btn-scan'), '暂无站点，先添加站点');
      return;
    }
    sel.innerHTML = sites.map(s => `<option value="${s.id}">${esc(s.name)}</option>`).join('');
    const scanButton = document.getElementById('btn-scan');
    scanButton.disabled = false;
    setDisabledReason(scanButton, '');
  } catch (e) {
    document.getElementById('diag-select').innerHTML = '<option value="">站点加载失败</option>';
    Toast.error('加载站点失败');
  }
}

async function runDiag() {
  const siteId = document.getElementById('diag-select').value;
  if (!siteId) {
    Toast.error('请选择一个站点');
    return;
  }

  const btn = document.getElementById('btn-scan');
  if (btn.disabled) return;
  const select = document.getElementById('diag-select');
  btn.disabled = true;
  select.disabled = true;
  setDisabledReason(btn, '诊断进行中…');
  btn.textContent = '诊断中…';
  btn.classList.add('running');
  document.getElementById('diag-grid').innerHTML = loadingSkeletonHTML('正在诊断，请稍候…');

  try {
    const result = await API.diagSite(siteId);
    const upstreams = result.upstreams || {};
    const primary = upstreams.primary || {};
    const playback = upstreams.playback || {};
		const failovers = Array.isArray(upstreams.failovers) ? upstreams.failovers : [];
    const headers = result.headers || {};
    const proxy = result.proxy || {};

    const notes = [
      playbackNote(playback, primary),
      primaryProbeNote(primary),
    ].filter(Boolean);

    const cards = [
      renderDiagNotes(notes),
      renderHealthCard('主回源健康', '主回源可达性与探针结果', primary, 'stagger-2'),
      renderTLSCard('主回源 TLS', '主回源上游站点证书信息', primary, 'stagger-3'),
    ];

    if (playback.show_health) {
      cards.push(renderHealthCard('播放回源健康', '播放、转码、直链上游的可达性与探针结果', playback, 'stagger-4'));
    }
    if (playback.show_tls) {
      cards.push(renderTLSCard('播放回源 TLS', '播放回源上游站点证书信息', playback, 'stagger-5'));
    }
		if (failovers.length) {
			cards.push(renderFailoverCard(failovers, 'stagger-5'));
		}

    cards.push(renderHeadersCard(headers, 'stagger-5'));
    cards.push(renderProxyCard(proxy, 'stagger-6'));

    document.getElementById('diag-grid').innerHTML = cards.filter(Boolean).join('');
  } catch (e) {
    document.getElementById('diag-grid').innerHTML = '<div class="diag-card diag-card-wide"><div class="diag-empty">诊断失败，请稍后重试</div></div>';
    Toast.error('诊断失败: ' + e.message);
  } finally {
    btn.classList.remove('running');
    btn.disabled = false;
    select.disabled = false;
    setDisabledReason(btn, '');
    btn.textContent = '开始诊断';
  }
}

function renderFailoverCard(failovers, staggerClass) {
  return `
    <div class="diag-card diag-card-wide fade-up ${staggerClass}">
      <div class="diag-head">
        <div class="diag-icon" style="background:var(--blue-dim)">
          <svg viewBox="0 0 24 24" style="stroke:var(--blue)"><path d="M7 7h11l-3-3"/><path d="M18 17H7l3 3"/><path d="M18 7v4a3 3 0 0 1-3 3H7"/><path d="M7 17v-4a3 3 0 0 1 3-3h8"/></svg>
        </div>
        <div>
          <div class="diag-title">备用线路健康</div>
          <div class="diag-subtitle">按站点配置顺序探测；实际请求会在失败后临时优先使用可用线路</div>
        </div>
      </div>
      <div class="diag-rows">
        ${failovers.map((upstream, index) => {
          const health = upstream.health || {};
          const latency = typeof health.latency_ms === 'number' ? `${health.latency_ms}ms` : '--';
          return `<div class="diag-row"><span class="diag-key">备用 ${index + 1}</span><span class="diag-val diag-wrap">${diagText(upstream.effective_url)}</span><span class="diag-val ${statusClass(health.status)}">${statusText(health.status)} ${latency}</span></div>`;
        }).join('')}
      </div>
    </div>
  `;
}

function renderDiagNotes(notes) {
  if (!notes || !notes.length) return '';
  return `
    <div class="diag-card diag-card-wide fade-up stagger-2">
      <div class="diag-head">
        <div class="diag-icon" style="background:rgba(191,90,242,.16)">
          <svg viewBox="0 0 24 24" style="stroke:var(--purple)"><path d="M12 16v.01"/><path d="M12 8a4 4 0 0 1 4 4c0 2-1.5 2.8-2.3 3.6-.5.5-.7.9-.7 1.4"/><circle cx="12" cy="12" r="10"/></svg>
        </div>
        <div>
          <div class="diag-title">诊断说明</div>
        </div>
      </div>
      <div class="diag-note-list">
        ${notes.map(note => `<div class="diag-note-item">${esc(note)}</div>`).join('')}
      </div>
    </div>
  `;
}

function renderHealthCard(title, subtitle, upstream, staggerClass) {
  const health = upstream.health || {};
  const probe = health.probe || {};
  const latency = typeof health.latency_ms === 'number' ? health.latency_ms : null;
  const latencyText = latency === null ? '--' : `${latency}ms`;
  const probeMessage = health.error || health.warning || '';
  const probeMessageClass = health.error ? 'bad' : 'warn';

  return `
    <div class="diag-card fade-up ${staggerClass}">
      <div class="diag-head">
        <div class="diag-icon" style="background:var(--green-dim)">
          <svg viewBox="0 0 24 24" style="stroke:var(--green)"><path d="M22 12h-4l-3 9L9 3l-3 9H2"/></svg>
        </div>
        <div>
          <div class="diag-title">${title}</div>
          <div class="diag-subtitle">${subtitle}</div>
        </div>
      </div>
      <div class="diag-rows">
        <div class="diag-row"><span class="diag-key">实际目标</span><span class="diag-val diag-wrap">${diagText(upstream.effective_url, '未配置')}</span></div>
        <div class="diag-row"><span class="diag-key">连接状态</span><span class="diag-val ${statusClass(health.status)}">${statusText(health.status)}</span></div>
        <div class="diag-row"><span class="diag-key">Emby 版本</span><span class="diag-val">${diagText(health.emby_version)}</span></div>
        <div class="diag-row"><span class="diag-key">响应延迟</span><span class="diag-val ${latencyClass(latency)}">${latencyText}</span></div>
        <div class="diag-row"><span class="diag-key">探针类型</span><span class="diag-val">${esc(probeLabel(probe))}</span></div>
        <div class="diag-row"><span class="diag-key">探针请求</span><span class="diag-val diag-wrap">${diagText(probeRequestText(probe))}</span></div>
        ${typeof probe.http_status === 'number' && probe.http_status > 0 ? `<div class="diag-row"><span class="diag-key">探针响应</span><span class="diag-val">${probe.http_status}</span></div>` : ''}
        ${probeMessage ? `<div class="diag-row"><span class="diag-key">探针结果</span><span class="diag-val ${probeMessageClass} diag-wrap">${esc(probeMessage)}</span></div>` : ''}
      </div>
    </div>
  `;
}

function renderTLSCard(title, subtitle, upstream, staggerClass) {
  const tls = upstream.tls || {};
  const daysLeft = typeof tls.days_left === 'number' ? tls.days_left : null;
  const expiresText = tls.expires_at ? `${tls.expires_at}${daysLeft !== null ? ` (${daysLeft} 天)` : ''}` : '未获取';

  return `
    <div class="diag-card fade-up ${staggerClass}">
      <div class="diag-head">
        <div class="diag-icon" style="background:rgba(10,132,255,.15)">
          <svg viewBox="0 0 24 24" style="stroke:var(--blue)"><rect x="3" y="11" width="18" height="11" rx="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/></svg>
        </div>
        <div>
          <div class="diag-title">${title}</div>
          <div class="diag-subtitle">${subtitle}</div>
        </div>
      </div>
      <div class="diag-rows">
        <div class="diag-row"><span class="diag-key">实际目标</span><span class="diag-val diag-wrap">${diagText(upstream.effective_url, '未配置')}</span></div>
        ${tls.enabled ? `
          <div class="diag-row"><span class="diag-key">证书状态</span><span class="diag-val ${tls.valid ? 'good' : 'bad'}">${tls.valid ? '有效' : '无效或已过期'}</span></div>
          <div class="diag-row"><span class="diag-key">颁发机构</span><span class="diag-val diag-wrap">${diagText(tls.issuer)}</span></div>
          <div class="diag-row"><span class="diag-key">到期时间</span><span class="diag-val ${daysLeft !== null && daysLeft < 30 ? 'warn' : 'good'}">${diagText(expiresText)}</span></div>
          ${tls.error ? `<div class="diag-row"><span class="diag-key">TLS 结果</span><span class="diag-val bad diag-wrap">${esc(tls.error)}</span></div>` : ''}
        ` : `
          <div class="diag-row"><span class="diag-key">TLS</span><span class="diag-val" style="color:var(--white-38)">该上游未使用 HTTPS</span></div>
        `}
      </div>
    </div>
  `;
}

function renderHeadersCard(headers, staggerClass) {
  const profileError = headers.profile_error
    ? '<div class="diag-row"><span class="diag-key">身份配置</span><span class="diag-val bad diag-wrap">' + esc(headers.profile_error) + '</span></div>'
    : '';

  let rows;
  if (headers.passthrough) {
    rows = `
      <div class="diag-row"><span class="diag-key">UA 透传</span><span class="diag-val good diag-wrap">保留客户端原值</span></div>
    `;
  } else {
    rows = `
      <div class="diag-row"><span class="diag-key">UA 改写</span><span class="diag-val ${headers.ua_applied ? 'good' : 'bad'}">${headers.ua_applied ? '已启用' : '未启用'}</span></div>
      <div class="diag-row"><span class="diag-key">当前 UA</span><span class="diag-val diag-wrap">${diagText(headers.current_ua)}</span></div>
      <div class="diag-row"><span class="diag-key">Client 字段</span><span class="diag-val">${diagText(headers.client_field)}</span></div>
      <div class="diag-row"><span class="diag-key">Version 字段</span><span class="diag-val">${diagText(headers.version_field)}</span></div>
    `;
  }

  return `
    <div class="diag-card fade-up ${staggerClass}">
      <div class="diag-head">
        <div class="diag-icon" style="background:var(--teal-dim)">
          <svg viewBox="0 0 24 24" style="stroke:var(--teal)"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/><line x1="16" y1="13" x2="8" y2="13"/><line x1="16" y1="17" x2="8" y2="17"/></svg>
        </div>
        <div>
          <div class="diag-title">请求头配置</div>
          <div class="diag-subtitle">Meridian 发往上游时将带上的 UA / Client / Version</div>
        </div>
      </div>
      <div class="diag-rows">
        ${rows}
        ${profileError}
      </div>
    </div>
  `;
}

function renderProxyCard(proxy, staggerClass) {
	const mode = String(proxy.ingress_mode || (proxy.public_host ? 'host' : 'port')).toLowerCase();
	const modeLabel = { port: '仅独立端口', path: '共享路径', host: '仅共享域名', both: '共享域名 + 独立端口' }[mode] || mode;
	const pathRow = proxy.path_prefix
	  ? `<div class="diag-row"><span class="diag-key">路径后缀</span><span class="diag-val">${esc(proxy.path_prefix)}</span></div>`
	  : '';
	const hostRow = proxy.public_host
	  ? `<div class="diag-row"><span class="diag-key">共享域名</span><span class="diag-val">${esc(proxy.public_host)}</span></div>`
	  : '';
	const portValue = proxy.port_listening
	  ? `:${esc(proxy.listen_port || '--')}（监听中）`
	  : mode === 'host' ? `:${esc(proxy.listen_port || '--')}（仅保留，未监听）` : `:${esc(proxy.listen_port || '--')}（未监听）`;
  return `
    <div class="diag-card fade-up ${staggerClass}">
      <div class="diag-head">
        <div class="diag-icon" style="background:var(--orange-dim)">
          <svg viewBox="0 0 24 24" style="stroke:var(--orange)"><circle cx="12" cy="12" r="10"/><polyline points="12 6 12 12 16 14"/></svg>
        </div>
        <div>
          <div class="diag-title">代理状态</div>
          <div class="diag-subtitle">Meridian 本地反代进程与监听状态</div>
        </div>
      </div>
      <div class="diag-rows">
		<div class="diag-row"><span class="diag-key">代理运行</span><span class="diag-val ${proxy.running ? 'good' : 'bad'}">${proxy.running ? '运行中' : '已停止'}</span></div>
			<div class="diag-row"><span class="diag-key">入口模式</span><span class="diag-val">${esc(modeLabel)}</span></div>
	  ${hostRow}
	  ${pathRow}
		<div class="diag-row"><span class="diag-key">端口状态</span><span class="diag-val">${portValue}</span></div>
        <div class="diag-row"><span class="diag-key">总请求数</span><span class="diag-val">${typeof proxy.total_requests === 'number' ? proxy.total_requests : '--'}</span></div>
      </div>
    </div>
  `;
}

function primaryProbeNote(primary) {
  const probe = primary && primary.health ? primary.health.probe || {} : {};
  if (probe.kind !== 'reachability_fallback') return '';
  return '未找到媒体接口，已改为检查回源首页。';
}

function playbackNote(playback, primary) {
  if (playback.using_fallback) {
    return '未单独配置播放回源，使用主回源。';
  }
  if (playback.same_as_primary) {
    return '播放回源与主回源相同，共用以下诊断结果。';
  }

  const probe = playback.health && playback.health.probe ? playback.health.probe : {};
  if (probe.kind === 'playback_reachability') {
    if (playback.health && playback.health.status === 'reachable') {
      return '播放回源已响应，但基址返回非 2xx；是否可播放需以实际媒体请求为准。';
    }
    return '此项检查播放回源地址的连通性，不代表媒体播放一定成功。';
  }
  if (probe.kind === 'metadata_api' || probe.kind === 'reachability_fallback') {
    return '此项检查媒体接口或回源首页的连通性，完整播放仍需播放器实测。';
  }

  return '';
}

function probeLabel(probe) {
  if (!probe || !probe.kind) return '--';
  if (probe.kind === 'reachability_fallback') return '可达性回退探针';
  if (probe.kind === 'metadata_api') return 'Metadata / API 探针';
  if (probe.kind === 'playback_reachability') return '播放回源基址可达性探针';
  return probe.kind;
}

function probeRequestText(probe) {
  if (!probe) return '';
  const method = probe.method || '';
  const url = probe.url || '';
  if (!method && !url) return '';
  return `${method} ${url}`.trim();
}

function statusClass(value) {
  if (value === 'online' || value === true) return 'good';
  if (value === 'error' || value === 'reachable') return 'warn';
  return 'bad';
}

function statusText(value) {
  if (value === 'online') return '在线';
  if (value === 'reachable') return '地址可达';
  if (value === 'error') return '探针异常';
  return '离线';
}

function latencyClass(value) {
  if (typeof value !== 'number') return '';
  if (value < 100) return 'good';
  if (value < 300) return 'warn';
  return 'bad';
}

function diagText(value, fallback = '--') {
  if (value === undefined || value === null || value === '') {
    return fallback;
  }
  return esc(String(value));
}
