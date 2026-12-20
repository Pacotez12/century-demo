import { t } from './i18n.js';
import {
  tenthsToDbm,
  dbmToTenths,
  rssiThresholdToDbm,
  dbmToRssiThreshold,
  clockWarning,
  hasEnabledAntenna,
  diffGroupFields,
  parseIpPrefix,
  parseDnsList,
  isConfirmMatch,
  inventoryToCsv,
  listToCsv,
  parseListCsv,
  formatClock,
  formatTimeLocal,
  rssiToPercent,
  inventoryStatus,
  parseInventoryResponse,
  classifyDiscoverDevice,
  isBeepOffError,
  isBeepDisabled,
  alarmTestSuccessKey,
  isCmStuckError,
  shouldShowDevicesClockWarning,
  validateNumberValue,
  isNetworkFailure,
} from './logic.js';

const state = {
  lang: 'es',
  screen: 'devices',
  connected: false,
  simulated: false,
  ip: '',
  config: null,
  showPorts58: false,
  listTab: 'whitelist',
  listsDraft: { whitelist: [], blacklist: [] },
  invRunning: false,
  invPaused: false,
  invTimer: null,
  invEpoch: 0,
  invRows: [],
  discovered: [],
  searching: false,
  hasSearched: false,
  stuckTarget: null,
  stuckTimer: null,
  pendingImportRaw: null,
  syncInFlight: false,
};

const NAV_ITEMS = [
  { id: 'devices', key: 'nav_devices', icon: '<rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8M12 16v4"/>' },
  { id: 'inventory', key: 'nav_inventory', icon: '<path d="M4 6h16M4 12h16M4 18h10"/>' },
  { id: 'antennas', key: 'nav_antennas', icon: '<path d="M12 12v9M8 21h8"/><path d="M8.5 8.5a5 5 0 0 1 7 0M5.6 5.6a9 9 0 0 1 12.8 0"/>' },
  { id: 'rf', key: 'nav_rf', icon: '<path d="M2 12h3l3-7 4 14 3-7h7"/>' },
  { id: 'operation', key: 'nav_operation', icon: '<circle cx="12" cy="12" r="3"/><path d="M12 2v3M12 19v3M2 12h3M19 12h3M4.9 4.9l2.1 2.1M17 17l2.1 2.1M4.9 19.1 7 17M17 7l2.1-2.1"/>' },
  { id: 'sound', key: 'nav_sound', icon: '<path d="M11 5 6 9H2v6h4l5 4V5z"/><path d="M15.5 8.5a5 5 0 0 1 0 7"/>' },
  { id: 'lists', key: 'nav_lists', icon: '<path d="M9 6h11M9 12h11M9 18h11M4 6h.01M4 12h.01M4 18h.01"/>' },
  { id: 'integrations', key: 'nav_integrations', icon: '<path d="M10 13a5 5 0 0 0 7 0l3-3a5 5 0 0 0-7-7l-1 1"/><path d="M14 11a5 5 0 0 0-7 0l-3 3a5 5 0 0 0 7 7l1-1"/>' },
  { id: 'device', key: 'nav_device', icon: '<rect x="4" y="4" width="16" height="16" rx="2"/><path d="M9 9h6v6H9z"/>' },
];

const $ = (id) => document.getElementById(id);

function setBanner(kind, msg) {
  const b = $('globalBanner');
  b.className = `banner on ${kind}`;
  $('bannerMsg').textContent = msg;
}
function clearBanner() {
  $('globalBanner').className = 'banner';
}

function markDisconnected() {
  stopInventoryPolling();
  clearStuckCountdown();
  state.connected = false;
  state.ip = '';
  state.config = null;
  renderConnStatus();
  renderDiscover();
  renderDevClockWarning();
}

async function api(path, opts = {}) {
  let res;
  try {
    res = await fetch(path, {
      headers: { 'Content-Type': 'application/json', ...(opts.headers || {}) },
      ...opts,
    });
  } catch (e) {
    if (isNetworkFailure(e)) {
      markDisconnected();
      const err = new Error(t(state.lang, 'server_down'));
      err.code = 'server_down';
      throw err;
    }
    throw e;
  }
  const text = await res.text();
  let data = null;
  try { data = text ? JSON.parse(text) : null; } catch { data = null; }
  if (!res.ok) {
    const err = new Error((data && data.error) || `${res.status}`);
    err.status = res.status;
    if (data && data.code) err.code = data.code;
    if (data && data.ip) err.ip = data.ip;
    throw err;
  }
  return data;
}

function setSw(el, on) {
  el.classList.toggle('on', Boolean(on));
  el.setAttribute('aria-pressed', String(Boolean(on)));
}
function getSw(el) {
  return el.classList.contains('on');
}
document.querySelectorAll('.sw').forEach((el) => {
  el.addEventListener('click', () => setSw(el, !getSw(el)));
});

function applyI18n() {
  document.documentElement.lang = state.lang;
  document.querySelectorAll('[data-i18n]').forEach((el) => {
    el.textContent = t(state.lang, el.dataset.i18n);
  });
  document.querySelectorAll('[data-i18n-ph]').forEach((el) => {
    el.placeholder = t(state.lang, el.dataset.i18nPh);
  });
  $('btnLangEs').classList.toggle('on', state.lang === 'es');
  $('btnLangEn').classList.toggle('on', state.lang === 'en');
  $('btnLangEs').setAttribute('aria-pressed', String(state.lang === 'es'));
  $('btnLangEn').setAttribute('aria-pressed', String(state.lang === 'en'));
  $('simBadge').hidden = !state.simulated;
  renderNav();
  renderConnStatus();
  renderDiscover();
  renderInventory();
  renderLists();
  renderClockWarning();
  $('btnTogglePorts58').textContent = t(state.lang, state.showPorts58 ? 'ant_hide_5_8' : 'ant_show_5_8');
}

function renderNav() {
  const nav = $('nav');
  nav.innerHTML = '';
  for (const item of NAV_ITEMS) {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = state.screen === item.id ? 'on' : '';
    btn.innerHTML = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">${item.icon}</svg><span>${t(state.lang, item.key)}</span>`;
    btn.onclick = () => {
      state.screen = item.id;
      clearBanner();
      document.querySelectorAll('.scr').forEach((s) => s.classList.toggle('on', s.dataset.s === item.id));
      renderNav();
    };
    nav.appendChild(btn);
  }
}

function renderConnStatus() {
  const el = $('connStatus');
  const txt = $('connText');
  const disc = $('btnDisconnect');
  if (state.connected && state.config) {
    const d = state.config.device || {};
    el.classList.add('on');
    txt.textContent = `${d.name || 'Century'} · ${state.ip} · ${d.version || ''}`.trim();
    disc.style.display = '';
  } else {
    el.classList.remove('on');
    txt.textContent = t(state.lang, 'status_disconnected');
    disc.style.display = 'none';
  }
}

function renderResults(containerId, results) {
  const box = $(containerId);
  if (!results || !results.length) { box.innerHTML = ''; return; }
  const rows = results.map((r) => {
    const okTag = r.ok
      ? `<span class="tag ok"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><path d="M20 6 9 17l-5-5"/></svg>${t(state.lang, 'res_ok')}</span>`
      : `<span class="tag bad"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><path d="M18 6 6 18M6 6l12 12"/></svg>${t(state.lang, 'res_fail')}</span>`;
    const req = typeof r.requested === 'object' ? JSON.stringify(r.requested) : String(r.requested ?? '');
    const act = typeof r.actual === 'object' ? JSON.stringify(r.actual) : String(r.actual ?? '');
    return `<tr><td>${escapeHtml(r.field)}</td><td class="mono">${escapeHtml(req)}</td><td class="mono">${escapeHtml(act)}</td><td>${okTag}</td></tr>`;
  }).join('');
  box.innerHTML = `<div class="card"><h3>${t(state.lang, 'res_title')}</h3><table class="res"><thead><tr><th>${t(state.lang, 'res_field')}</th><th>${t(state.lang, 'res_requested')}</th><th>${t(state.lang, 'res_actual')}</th><th>${t(state.lang, 'res_status')}</th></tr></thead><tbody>${rows}</tbody></table></div>`;
}

function escapeHtml(s) {
  return String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}

function checkNumInput(el, opts = {}) {
  const res = validateNumberValue(el.value, opts);
  el.classList.toggle('invalid', !res.ok);
  el.setAttribute('aria-invalid', String(!res.ok));
  if (!res.ok) {
    const msg = res.reason === 'empty'
      ? t(state.lang, 'err_num_empty')
      : opts.customErr
        ? t(state.lang, opts.customErr)
        : t(state.lang, 'err_num_range', { min: opts.min ?? '-', max: opts.max ?? '-' });
    setBanner('err', msg);
    el.focus();
  }
  return res;
}

function openModal({ title, body, expectedToken = null, onConfirm }) {
  const bd = $('modalBackdrop');
  const prevFocus = document.activeElement;
  $('modalTitle').textContent = title;
  $('modalBody').textContent = body;
  const inp = $('modalInput');
  const err = $('modalErr');
  const cancelBtn = $('modalCancel');
  const confirmBtn = $('modalConfirm');
  err.style.display = 'none';
  if (expectedToken !== null) {
    inp.style.display = '';
    inp.value = '';
    inp.placeholder = t(state.lang, 'confirm_typed_label', { expected: expectedToken });
    confirmBtn.disabled = true;
    inp.oninput = () => {
      const ok = isConfirmMatch(inp.value, expectedToken);
      confirmBtn.disabled = !ok;
      if (ok) err.style.display = 'none';
    };
  } else {
    inp.style.display = 'none';
    inp.oninput = null;
    confirmBtn.disabled = false;
  }
  const focusables = () => (expectedToken !== null ? [inp, cancelBtn, confirmBtn] : [cancelBtn, confirmBtn]);
  const closeModal = () => {
    bd.classList.remove('on');
    document.removeEventListener('keydown', onKeyDown, true);
    if (prevFocus && typeof prevFocus.focus === 'function') prevFocus.focus();
  };
  const onKeyDown = (ev) => {
    if (ev.key === 'Escape') {
      ev.preventDefault();
      closeModal();
      return;
    }
    if (ev.key === 'Tab') {
      const items = focusables();
      const first = items[0];
      const last = items[items.length - 1];
      if (ev.shiftKey && document.activeElement === first) {
        ev.preventDefault();
        last.focus();
      } else if (!ev.shiftKey && document.activeElement === last) {
        ev.preventDefault();
        first.focus();
      }
    }
  };
  bd.classList.add('on');
  document.addEventListener('keydown', onKeyDown, true);
  if (expectedToken !== null) inp.focus();
  else cancelBtn.focus();
  cancelBtn.onclick = closeModal;
  confirmBtn.onclick = async () => {
    if (expectedToken !== null && !isConfirmMatch(inp.value, expectedToken)) {
      err.textContent = t(state.lang, 'confirm_mismatch');
      err.style.display = 'inline-flex';
      return;
    }
    closeModal();
    await onConfirm();
  };
}

// 1. Equipos
function renderDiscover() {
  const body = $('discoverBody');
  if (state.searching) {
    body.innerHTML = `<tr><td colspan="7" class="empty">${t(state.lang, 'dev_searching_table')}</td></tr>`;
    return;
  }
  const rows = [...state.discovered];
  if (state.connected && state.config) {
    const dev = state.config.device || {};
    const net = state.config.network || {};
    const idx = rows.findIndex((d) => d.ip === state.ip);
    const connEntry = {
      name: dev.name || 'Century',
      version: dev.version || '-',
      ip: state.ip,
      mac: net.mac || '-',
      iface: (idx >= 0 && rows[idx].iface) || '-',
      connected: true,
      reachable: true,
    };
    if (idx >= 0) rows[idx] = { ...rows[idx], ...connEntry };
    else rows.unshift(connEntry);
  }
  if (!rows.length) {
    const emptyKey = state.hasSearched ? 'dev_hint_empty' : 'dev_hint_before_search';
    body.innerHTML = `<tr><td colspan="7" class="empty">${t(state.lang, emptyKey)}</td></tr>`;
    return;
  }
  body.innerHTML = rows.map((d, idx) => {
    const kind = classifyDiscoverDevice(d);
    let tag;
    let actions = '';
    if (kind === 'connected') {
      tag = `<span class="tag ok"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><path d="M20 6 9 17l-5-5"/></svg>${t(state.lang, 'dev_connected')}</span>`;
    } else if (kind === 'cable_no_ip') {
      tag = `<span class="tag warn"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 9v4M12 17h.01"/><circle cx="12" cy="12" r="9"/></svg>${t(state.lang, 'dev_cable_no_ip')}</span>`;
      actions = `<span style="color:var(--mut)">${escapeHtml(t(state.lang, 'dev_cable_hint'))}</span>`;
    } else if (kind === 'reachable') {
      tag = `<span class="tag ok"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><path d="M20 6 9 17l-5-5"/></svg>${t(state.lang, 'dev_reachable')}</span>`;
      actions = `<button type="button" class="btn pri" data-disc-conn="${escapeHtml(d.ip || '')}">${t(state.lang, 'btn_connect')}</button>`;
    } else {
      tag = `<span class="tag warn"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 9v4M12 17h.01"/><circle cx="12" cy="12" r="9"/></svg>${t(state.lang, 'dev_other_net')}</span>`;
      actions = `<button type="button" class="btn" data-disc-nic="${idx}">${t(state.lang, 'dev_config_nic')}</button>`;
    }
    return `<tr><td>${escapeHtml(d.name || 'Century')}</td><td class="mono">${escapeHtml(d.version || '-')}</td><td class="mono">${escapeHtml(d.ip || '-')}</td><td class="mono">${escapeHtml(d.mac || '')}</td><td>${escapeHtml(d.iface || '')}</td><td>${tag}</td><td>${actions}</td></tr>`;
  }).join('');
  body.querySelectorAll('[data-disc-conn]').forEach((b) => {
    b.onclick = () => connectTo(b.dataset.discConn, 20058);
  });
  body.querySelectorAll('[data-disc-nic]').forEach((b) => {
    b.onclick = async () => {
      const dev = rows[Number(b.dataset.discNic)];
      try {
        await api('/api/net/local', { method: 'POST', body: JSON.stringify({ iface: dev.iface, ip: dev.ip, mask: dev.mask }) });
        setBanner('ok', t(state.lang, 'dev_nic_ok'));
      } catch (e) {
        setBanner('err', e.status === 404 ? t(state.lang, 'dev_nic_unavailable') : e.message);
      }
    };
  });
}

$('btnSearch').onclick = async () => {
  clearBanner();
  const btn = $('btnSearch');
  const label = btn.querySelector('span');
  state.searching = true;
  state.hasSearched = true;
  btn.disabled = true;
  if (label) label.textContent = t(state.lang, 'dev_searching');
  renderDiscover();
  try {
    const list = await api('/api/discover');
    state.discovered = Array.isArray(list) ? list : [];
  } catch (e) {
    setBanner('info', e.status === 404 ? t(state.lang, 'dev_discover_unavailable') : e.message);
  } finally {
    state.searching = false;
    btn.disabled = false;
    if (label) label.textContent = t(state.lang, 'dev_search');
    renderDiscover();
  }
};

function clearStuckCountdown() {
  if (state.stuckTimer) {
    clearInterval(state.stuckTimer);
    state.stuckTimer = null;
  }
}

function renderDevClockWarning() {
  const panel = $('devClockPanel');
  panel.style.display = state.connected && shouldShowDevicesClockWarning(state.config) ? 'block' : 'none';
}

async function connectTo(ip, port, isAutoRetry = false) {
  clearBanner();
  clearStuckCountdown();
  $('devStuckPanel').style.display = 'none';
  $('btnManualConnect').disabled = true;
  try {
    const res = await api('/api/connect', { method: 'POST', body: JSON.stringify({ ip: ip.trim(), port: Number(port) || 20058 }) });
    state.connected = true;
    state.ip = ip.trim();
    state.config = res.config;
    state.stuckTarget = null;
    populateAllForms();
    renderConnStatus();
    renderDiscover();
    renderDevClockWarning();
    setBanner('ok', `${t(state.lang, 'backup_saved')} ${res.backup_file || ''}`);
  } catch (e) {
    if (isCmStuckError(e)) {
      state.stuckTarget = {
        ip: e.ip || ip.trim(),
        port: Number(port) || 20058,
        autoRetryDone: isAutoRetry,
      };
      $('devStuckMsg').textContent = e.message;
      $('btnDevStuckRestart').style.display = 'inline-flex';
      $('btnDevStuckRestart').disabled = false;
      $('devStuckPanel').style.display = 'block';
    } else if (e.code === 'unreachable') {
      setBanner('err', t(state.lang, 'dev_unreachable', { ip: ip.trim() }));
    } else if (e.code === 'not_century') {
      setBanner('err', t(state.lang, 'dev_not_century', { ip: ip.trim() }));
    } else {
      setBanner('err', e.message);
    }
  } finally {
    $('btnManualConnect').disabled = false;
  }
}

$('btnDevStuckRestart').onclick = async () => {
  if (!state.stuckTarget) return;
  const target = state.stuckTarget;
  const btn = $('btnDevStuckRestart');
  btn.disabled = true;
  try {
    await api('/api/device/restart', { method: 'POST', body: JSON.stringify({ ip: target.ip }) });
    btn.style.display = 'none';
    let secs = 90;
    $('devStuckMsg').textContent = t(state.lang, 'dev_restarting_countdown', { seconds: secs });
    clearStuckCountdown();
    state.stuckTimer = setInterval(() => {
      secs -= 1;
      if (secs <= 0) {
        clearStuckCountdown();
        if (!target.autoRetryDone) {
          connectTo(target.ip, target.port, true);
        }
        return;
      }
      $('devStuckMsg').textContent = t(state.lang, 'dev_restarting_countdown', { seconds: secs });
    }, 1000);
  } catch (e) {
    btn.disabled = false;
    setBanner('err', e.message);
  }
};

$('btnDevSyncClock').onclick = async () => {
  if (!state.connected) return setBanner('err', t(state.lang, 'need_connection'));
  const btn = $('btnDevSyncClock');
  btn.disabled = true;
  try {
    await api('/api/clock/sync', { method: 'POST' });
    state.config = await api('/api/config');
    populateAllForms();
    renderDevClockWarning();
    setBanner('ok', t(state.lang, 'eq_sync_ok'));
  } catch (e) {
    setBanner('err', e.message);
  } finally {
    btn.disabled = false;
  }
};

$('btnManualConnect').onclick = () => {
  const portVal = checkNumInput($('manualPort'), { min: 1, max: 65535, integer: true });
  if (!portVal.ok) return;
  connectTo($('manualIp').value, portVal.value);
};
$('btnDisconnect').onclick = async () => {
  stopInventoryPolling();
  clearStuckCountdown();
  try { await api('/api/disconnect', { method: 'POST' }); } catch {}
  state.connected = false;
  state.ip = '';
  state.config = null;
  renderConnStatus();
  renderDiscover();
  renderDevClockWarning();
};

// 2. Inventario
function stopInventoryPolling() {
  state.invEpoch += 1;
  state.invRunning = false;
  state.invPaused = false;
  if (state.invTimer) { clearInterval(state.invTimer); state.invTimer = null; }
  renderInventory();
}

async function pollInventory(epoch = state.invEpoch) {
  try {
    const res = parseInventoryResponse(await api('/api/inventory'));
    if (epoch !== state.invEpoch || !state.connected) return;
    state.invRunning = res.running;
    state.invPaused = res.paused;
    state.invRows = res.items;
    renderInventory();
  } catch (e) {
    if (epoch !== state.invEpoch) return;
    if (e.status === 404) {
      stopInventoryPolling();
      setBanner('info', t(state.lang, 'inv_unavailable'));
    }
  }
}

function renderInventory() {
  $('btnInvToggle').textContent = t(state.lang, state.invRunning ? 'inv_stop' : 'inv_start');
  const invStatusEl = $('invStatus');
  const st = inventoryStatus({ running: state.invRunning, paused: state.invPaused });
  if (st === 'paused') {
    invStatusEl.className = 'tag warn';
    invStatusEl.textContent = t(state.lang, 'inv_state_paused');
  } else if (st === 'running') {
    invStatusEl.className = 'tag ok';
    invStatusEl.textContent = t(state.lang, 'inv_state_reading');
  } else {
    invStatusEl.className = 'tag';
    invStatusEl.textContent = t(state.lang, 'inv_state_stopped');
  }

  const filter = $('invFilter').value.trim().toUpperCase();
  const rows = state.invRows.filter((r) => !filter || String(r.epc || '').toUpperCase().includes(filter));
  const totalReads = rows.reduce((s, r) => s + (Number(r.reads) || 0), 0);
  $('kpiTags').textContent = String(rows.length);
  $('kpiReads').textContent = String(totalReads);
  const p = (state.config && state.config.operation && state.config.operation.people) || { in: 0, out: 0 };
  $('kpiPeople').textContent = `${p.in ?? 0} / ${p.out ?? 0}`;

  const body = $('invBody');
  if (!rows.length) {
    body.innerHTML = `<tr><td colspan="6" class="empty">${t(state.lang, 'inv_empty')}</td></tr>`;
    return;
  }
  body.innerHTML = rows.map((r) => {
    const hasRssi = r.rssi != null && r.rssi !== '' && Number.isFinite(Number(r.rssi));
    const rssiHtml = hasRssi
      ? `<span class="bar"><i style="width:${rssiToPercent(r.rssi)}%"></i></span>${escapeHtml(r.rssi)} dBm`
      : '-';
    return `<tr>
      <td class="mono">${escapeHtml(r.epc || '')}</td>
      <td>${escapeHtml(r.antenna ?? r.ant ?? '')}</td>
      <td>${escapeHtml(r.reads ?? 0)}</td>
      <td>${rssiHtml}</td>
      <td class="mono">${escapeHtml(formatTimeLocal(r.first))}</td>
      <td class="mono">${escapeHtml(formatTimeLocal(r.last))}</td>
    </tr>`;
  }).join('');
}

$('invFilter').oninput = renderInventory;
$('btnInvToggle').onclick = async () => {
  if (!state.connected) return setBanner('err', t(state.lang, 'need_connection'));
  clearBanner();
  if (state.invRunning) {
    try { await api('/api/inventory/stop', { method: 'POST' }); } catch {}
    stopInventoryPolling();
    return;
  }
  try {
    const epoch = state.invEpoch;
    await api('/api/inventory/start', { method: 'POST' });
    if (epoch !== state.invEpoch || !state.connected) return;
    state.invRunning = true;
    $('btnInvToggle').textContent = t(state.lang, 'inv_stop');
    await pollInventory(epoch);
    if (epoch !== state.invEpoch || !state.connected) return;
    if (state.invTimer) clearInterval(state.invTimer);
    state.invTimer = setInterval(() => pollInventory(epoch), 500);
  } catch (e) {
    setBanner(e.status === 404 ? 'info' : 'err', e.status === 404 ? t(state.lang, 'inv_unavailable') : e.message);
  }
};
$('btnInvClear').onclick = async () => {
  if (!state.connected) return setBanner('err', t(state.lang, 'need_connection'));
  try { await api('/api/inventory', { method: 'DELETE' }); } catch (e) {
    if (e.status === 404) return setBanner('info', t(state.lang, 'inv_unavailable'));
    return setBanner('err', e.message);
  }
  state.invRows = [];
  renderInventory();
};
$('btnInvExport').onclick = () => downloadText('inventory.csv', inventoryToCsv(state.invRows), 'text/csv');
$('btnPeopleClear').onclick = async () => {
  if (!state.connected) return setBanner('err', t(state.lang, 'need_connection'));
  try {
    await api('/api/people/clear', { method: 'POST' });
    if (state.config && state.config.operation) state.config.operation.people = { in: 0, out: 0 };
    renderInventory();
  } catch (e) { setBanner('err', e.message); }
};

// 3. Antenas
function renderAntennas() {
  const list = (state.config && state.config.antennas) || [];
  const count = state.showPorts58 ? Math.min(8, list.length) : Math.min(4, list.length);
  const body = $('antBody');
  body.innerHTML = '';
  for (let i = 0; i < count; i++) {
    const a = list[i];
    const tr = document.createElement('tr');
    tr.innerHTML = `
      <td>${i + 1}</td>
      <td><button type="button" class="sw ${a.enabled ? 'on' : ''}" data-ant-sw="${i}"></button></td>
      <td><input type="number" step="0.5" min="0" max="33" value="${escapeHtml(tenthsToDbm(a.power_tenths))}" data-ant-pwr="${i}" style="width:90px"></td>
      <td><input type="number" min="1" max="65535" step="1" value="${escapeHtml(a.dwell_ms ?? 1000)}" data-ant-dwell="${i}" style="width:100px"></td>
    `;
    body.appendChild(tr);
  }
  body.querySelectorAll('[data-ant-sw]').forEach((sw) => {
    sw.onclick = () => setSw(sw, !getSw(sw));
  });
}

$('btnTogglePorts58').onclick = () => {
  state.showPorts58 = !state.showPorts58;
  $('btnTogglePorts58').textContent = t(state.lang, state.showPorts58 ? 'ant_hide_5_8' : 'ant_show_5_8');
  renderAntennas();
};

$('btnAntRead').onclick = async () => {
  if (!state.connected) return setBanner('err', t(state.lang, 'need_connection'));
  try {
    state.config = await api('/api/config');
    populateAllForms();
    setBanner('ok', t(state.lang, 'ant_read_ok'));
  } catch (e) { setBanner('err', e.message); }
};

$('btnAntApply').onclick = async () => {
  if (!state.connected) return setBanner('err', t(state.lang, 'need_connection'));
  clearBanner();
  const orig = state.config.antennas || [];
  const edited = [];
  for (let i = 0; i < orig.length; i++) {
    const a = orig[i];
    const sw = document.querySelector(`[data-ant-sw="${i}"]`);
    const pwr = document.querySelector(`[data-ant-pwr="${i}"]`);
    const dwell = document.querySelector(`[data-ant-dwell="${i}"]`);
    if (!sw) {
      edited.push({ ...a });
      continue;
    }
    const pwrCheck = checkNumInput(pwr, { min: 0, max: 33, customErr: 'ant_err_power_range' });
    if (!pwrCheck.ok) return;
    const dwellCheck = checkNumInput(dwell, { min: 1, max: 65535, integer: true, customErr: 'ant_err_dwell_range' });
    if (!dwellCheck.ok) return;
    edited.push({
      enabled: getSw(sw),
      power_tenths: dbmToTenths(pwrCheck.value),
      dwell_ms: dwellCheck.value,
    });
  }
  if (!hasEnabledAntenna(edited)) return setBanner('err', t(state.lang, 'ant_err_none_enabled'));
  const diff = diffGroupFields('antennas', orig, edited);
  if (!Object.keys(diff).length) return setBanner('info', t(state.lang, 'no_changes'));
  await applyGroup('antennas', diff, 'res_antennas');
};

async function applyGroup(group, payload, resContainerId) {
  try {
    const res = await api(`/api/config/${group}`, { method: 'PUT', body: JSON.stringify(payload) });
    if (res.config) {
      state.config[group] = group === 'antennas' && !Array.isArray(res.config) && Array.isArray(res.config.antennas)
        ? res.config.antennas
        : res.config;
    }
    renderResults(resContainerId, res.results);
    populateAllForms();
    setBanner('ok', t(state.lang, 'saved_ok'));
  } catch (e) {
    setBanner('err', e.message);
  }
}

// 4. Radio
$('btnRfApply').onclick = async () => {
  if (!state.connected) return setBanner('err', t(state.lang, 'need_connection'));
  clearBanner();
  const orig = state.config.rf || {};
  const rssiVal = checkNumInput($('rf_rssi_threshold'), { min: -120, max: 0 });
  if (!rssiVal.ok) return;
  const targetStateVal = checkNumInput($('rf_target_state'), { min: 0, integer: true });
  if (!targetStateVal.ok) return;
  const edited = {
    rfid: {
      ...(orig.rfid || {}),
      inventory_mode: Number($('rf_inventory_mode').value),
      session_value: Number($('rf_session_value').value),
      target_value: Number($('rf_target_value').value),
      target_state: targetStateVal.value,
    },
    rssi_filter: {
      enabled: getSw($('rf_rssi_enabled')),
      threshold: dbmToRssiThreshold(rssiVal.value),
    },
  };
  const diff = diffGroupFields('rf', orig, edited);
  if (!Object.keys(diff).length) return setBanner('info', t(state.lang, 'no_changes'));
  await applyGroup('rf', diff, 'res_rf');
};

// 5. Funcionamiento
$('btnOpApply').onclick = async () => {
  if (!state.connected) return setBanner('err', t(state.lang, 'need_connection'));
  clearBanner();
  const orig = state.config.operation || {};
  const matchVal = checkNumInput($('op_match_list_type'), { min: 0, integer: true });
  if (!matchVal.ok) return;
  const cmpVal = checkNumInput($('op_alarm_compare'), { min: 0, integer: true });
  if (!cmpVal.ok) return;
  const unitVal = checkNumInput($('op_alarm_unit'), { min: 0, integer: true });
  if (!unitVal.ok) return;
  const hbVal = checkNumInput($('op_heartbeat_interval'), { min: 1, max: 86400, integer: true });
  if (!hbVal.ok) return;
  const edited = {
    ...orig,
    infrared_relay_mode: Number($('op_infrared_relay_mode').value),
    standalone: getSw($('op_standalone')) ? 1 : 0,
    union_alarm_mode: getSw($('op_union_alarm_mode')) ? 1 : 0,
    match_list_type: matchVal.value,
    alarm_compare: cmpVal.value,
    alarm_unit: unitVal.value,
    heartbeat_interval: hbVal.value,
  };
  const diff = diffGroupFields('operation', orig, edited);
  if (!Object.keys(diff).length) return setBanner('info', t(state.lang, 'no_changes'));
  await applyGroup('operation', diff, 'res_operation');
};

// 6. Sonido y alarma
function updateBeepOffNote() {
  $('snd_beep_off_note').style.display = isBeepDisabled($('snd_beep_mode').value) ? 'block' : 'none';
}
$('snd_beep_mode').onchange = updateBeepOffNote;

async function runAlarmTest(forceBeep = false) {
  if (!state.connected) return setBanner('err', t(state.lang, 'need_connection'));
  clearBanner();
  const btn = $('btnTestAlarm');
  const forceBtn = $('btnAlarmForce');
  btn.disabled = true;
  forceBtn.disabled = true;
  try {
    const opts = forceBeep
      ? { method: 'POST', body: JSON.stringify({ force_beep: true }) }
      : { method: 'POST' };
    await api('/api/alarm/test', opts);
    $('alarmForcePanel').style.display = 'none';
    setBanner('ok', t(state.lang, alarmTestSuccessKey(forceBeep)));
  } catch (e) {
    if (!forceBeep && isBeepOffError(e)) {
      $('alarmForcePanel').style.display = 'block';
    } else {
      $('alarmForcePanel').style.display = 'none';
      setBanner('err', e.message);
    }
  } finally {
    btn.disabled = false;
    forceBtn.disabled = false;
  }
}

$('btnTestAlarm').onclick = () => runAlarmTest(false);
$('btnAlarmForce').onclick = () => runAlarmTest(true);
$('btnAlarmForceCancel').onclick = () => { $('alarmForcePanel').style.display = 'none'; };

$('btnSndApply').onclick = async () => {
  if (!state.connected) return setBanner('err', t(state.lang, 'need_connection'));
  clearBanner();
  const origSnd = state.config.sound || {};
  const activeTickVal = checkNumInput($('snd_active_tick'), { min: 0, integer: true });
  if (!activeTickVal.ok) return;
  const activeTimeVal = checkNumInput($('snd_active_time'), { min: 0, integer: true });
  if (!activeTimeVal.ok) return;
  const stopTickVal = checkNumInput($('snd_stop_tick'), { min: 0, integer: true });
  if (!stopTickVal.ok) return;
  const defAlarmVal = checkNumInput($('snd_default_alarm'), { min: 0, integer: true });
  if (!defAlarmVal.ok) return;
  const editedSnd = {
    ...origSnd,
    beep: {
      mode: Number($('snd_beep_mode').value),
      active_tick: activeTickVal.value,
      active_time: activeTimeVal.value,
      stop_tick: stopTickVal.value,
    },
    volume: Number($('snd_volume').value),
  };
  const diffSnd = diffGroupFields('sound', origSnd, editedSnd);
  const origOp = state.config.operation || {};
  const defAlarm = defAlarmVal.value;
  const diffOp = origOp.security_default_alarm !== defAlarm ? { security_default_alarm: defAlarm } : {};
  if (!Object.keys(diffSnd).length && !Object.keys(diffOp).length) {
    return setBanner('info', t(state.lang, 'no_changes'));
  }
  if (Object.keys(diffSnd).length) await applyGroup('sound', diffSnd, 'res_sound');
  if (Object.keys(diffOp).length) await applyGroup('operation', diffOp, 'res_sound');
};

// 7. Listas
function renderLists() {
  const wl = state.listsDraft.whitelist || [];
  const bl = state.listsDraft.blacklist || [];
  $('tabWhitelist').textContent = `${t(state.lang, 'lst_whitelist')} · ${wl.length}`;
  $('tabBlacklist').textContent = `${t(state.lang, 'lst_blacklist')} · ${bl.length}`;
  $('tabWhitelist').classList.toggle('on', state.listTab === 'whitelist');
  $('tabBlacklist').classList.toggle('on', state.listTab === 'blacklist');
  const rows = state.listsDraft[state.listTab] || [];
  const body = $('listBody');
  if (!rows.length) {
    body.innerHTML = `<tr><td colspan="3" class="empty">-</td></tr>`;
    return;
  }
  body.innerHTML = rows.map((r, i) => `<tr>
    <td class="mono">${escapeHtml(r.epc)}</td>
    <td>${escapeHtml(r.ant ?? 1)}</td>
    <td></td>
  </tr>`).join('');
  body.querySelectorAll('[data-rm-epc]').forEach((b) => {
    b.onclick = () => {
      const idx = Number(b.dataset.rmEpc);
      const item = rows[idx];
      openModal({
        title: t(state.lang, 'confirm_simple_title'),
        body: t(state.lang, 'lst_confirm_remove', { epc: item.epc }),
        onConfirm: () => {
          state.listsDraft[state.listTab].splice(idx, 1);
          renderLists();
        },
      });
    };
  });
}

$('tabWhitelist').onclick = () => { state.listTab = 'whitelist'; renderLists(); };
$('tabBlacklist').onclick = () => { state.listTab = 'blacklist'; renderLists(); };
$('btnAddEpc').onclick = () => {
  const epc = $('newListEpc').value.trim().toUpperCase();
  if (!epc) return;
  const ant = Math.max(1, Math.min(8, Number($('newListAnt').value) || 1));
  state.listsDraft[state.listTab].push({ epc, ant });
  $('newListEpc').value = '';
  renderLists();
};
$('btnListExport').onclick = () => {
  downloadText(`${state.listTab}.csv`, listToCsv(state.listsDraft[state.listTab]), 'text/csv');
};
$('btnListImport').onclick = () => $('listCsvFile').click();
$('listCsvFile').onchange = async (ev) => {
  const file = ev.target.files[0];
  if (!file) return;
  const parsed = parseListCsv(await file.text());
  ev.target.value = '';
  openModal({
    title: t(state.lang, 'confirm_simple_title'),
    body: t(state.lang, 'lst_confirm_import', { count: parsed.length }),
    onConfirm: () => {
      state.listsDraft[state.listTab] = parsed;
      renderLists();
    },
  });
};
$('btnLstApply').onclick = async () => {
  if (!state.connected) return setBanner('err', t(state.lang, 'need_connection'));
  clearBanner();
  const origLst = state.config.lists || {};
  const editedLst = {
    whitelist: state.listsDraft.whitelist,
    blacklist: state.listsDraft.blacklist,
  };
  const diffLst = diffGroupFields('lists', origLst, editedLst);
  const origOp = state.config.operation || {};
  const durVal = checkNumInput($('lst_duration'), { min: 0, integer: true });
  if (!durVal.ok) return;
  const editedOp = {
    ...origOp,
    check_whitelist_enable: getSw($('lst_check_enable')),
    whitelist_duration: durVal.value,
  };
  const diffOp = diffGroupFields('operation', origOp, editedOp);
  if (!Object.keys(diffLst).length && !Object.keys(diffOp).length) {
    return setBanner('info', t(state.lang, 'no_changes'));
  }
  if (Object.keys(diffLst).length) await applyGroup('lists', diffLst, 'res_lists');
  if (Object.keys(diffOp).length) await applyGroup('operation', diffOp, 'res_lists');
};

// 8. Integraciones
$('btnIntApply').onclick = async () => {
  if (!state.connected) return setBanner('err', t(state.lang, 'need_connection'));
  clearBanner();
  const repEnabled = getSw($('int_rep_enable'));
  const repPortVal = checkNumInput($('int_rep_port'), { min: repEnabled ? 1 : 0, max: 65535, integer: true, customErr: repEnabled ? 'int_err_port_required' : undefined });
  if (!repPortVal.ok) return;
  const repIntervalVal = checkNumInput($('int_rep_interval'), { min: 1, integer: true });
  if (!repIntervalVal.ok) return;
  const repCtVal = checkNumInput($('int_rep_ct'), { min: 0, integer: true });
  if (!repCtVal.ok) return;
  const repRtVal = checkNumInput($('int_rep_rt'), { min: 0, integer: true });
  if (!repRtVal.ok) return;
  const wmCtVal = checkNumInput($('int_wm_ct'), { min: 0, integer: true });
  if (!wmCtVal.ok) return;
  const wmRtVal = checkNumInput($('int_wm_rt'), { min: 0, integer: true });
  if (!wmRtVal.ok) return;
  const clRoleVal = checkNumInput($('int_cl_role'), { min: 0, integer: true });
  if (!clRoleVal.ok) return;
  const clPortVal = checkNumInput($('int_cl_port'), { min: 1, max: 65535, integer: true });
  if (!clPortVal.ok) return;
  const secEnabled = getSw($('int_sec_enable'));
  const secPortVal = checkNumInput($('int_sec_port'), { min: secEnabled ? 1 : 0, max: 65535, integer: true, customErr: secEnabled ? 'int_err_port_required' : undefined });
  if (!secPortVal.ok) return;
  const secbEnabled = getSw($('int_secb_enable'));
  const secbPortVal = checkNumInput($('int_secb_port'), { min: secbEnabled ? 1 : 0, max: 65535, integer: true, customErr: secbEnabled ? 'int_err_port_required' : undefined });
  if (!secbPortVal.ok) return;

  const orig = state.config.integrations || {};
  const edited = {
    report: {
      ...(orig.report || {}),
      enable: repEnabled ? 1 : 0,
      server_ip: $('int_rep_ip').value.trim(),
      server_port: repPortVal.value,
      auth_token: $('int_rep_token').value,
      interval: repIntervalVal.value,
      connection_timeout: repCtVal.value,
      read_timeout: repRtVal.value,
    },
    work_mode: {
      ...(orig.work_mode || {}),
      role: Number($('int_wm_role').value),
      master_ip: $('int_wm_master').value.trim(),
      connection_timeout: wmCtVal.value,
      read_timeout: wmRtVal.value,
    },
    cluster_config: {
      ...(orig.cluster_config || {}),
      enable: getSw($('int_cl_enable')) ? 1 : 0,
      role: clRoleVal.value,
      listen_port: clPortVal.value,
    },
    security_epc_config: {
      ...(orig.security_epc_config || {}),
      enable: secEnabled ? 1 : 0,
      server_ip: $('int_sec_ip').value.trim(),
      server_port: secPortVal.value,
    },
    backup_security_epc_config: {
      ...(orig.backup_security_epc_config || {}),
      enable: secbEnabled ? 1 : 0,
      server_ip: $('int_secb_ip').value.trim(),
      server_port: secbPortVal.value,
    },
  };
  const diff = diffGroupFields('integrations', orig, edited);
  if (!Object.keys(diff).length) return setBanner('info', t(state.lang, 'no_changes'));
  await applyGroup('integrations', diff, 'res_integrations');
};

// 9. Equipo
function renderClockWarning() {
  const note = $('clockWarnNote');
  const clock = state.config && state.config.device && state.config.device.clock;
  if (!clock) { note.style.display = 'none'; return; }
  const info = clockWarning(clock.difference_seconds);
  if (!info.warn) { note.style.display = 'none'; return; }
  note.style.display = 'flex';
  note.textContent = info.days >= 1
    ? t(state.lang, 'eq_clock_warn_days', { days: info.days })
    : t(state.lang, 'eq_clock_warn_mins', { minutes: info.minutes });
}

$('btnSyncClock').onclick = async () => {
  if (!state.connected) return setBanner('err', t(state.lang, 'need_connection'));
  try {
    await api('/api/clock/sync', { method: 'POST' });
    state.config = await api('/api/config');
    populateAllForms();
    setBanner('ok', t(state.lang, 'eq_sync_ok'));
  } catch (e) { setBanner('err', e.message); }
};

$('btnEqApply').onclick = async () => {
  if (!state.connected) return setBanner('err', t(state.lang, 'need_connection'));
  clearBanner();
  const orig = state.config.device || {};
  const edited = {
    ...orig,
    name: $('eq_name').value.trim(),
    device_code: $('eq_code').value.trim(),
    warehouse_code: $('eq_wh_code').value.trim(),
  };
  const diff = diffGroupFields('device', orig, edited);
  if (!Object.keys(diff).length) return setBanner('info', t(state.lang, 'no_changes'));
  await applyGroup('device', diff, 'res_device');
};

$('btnChangeIp').onclick = () => {
  if (!state.connected) return setBanner('err', t(state.lang, 'need_connection'));
  const method = $('net_method').value;
  let payload = { method };
  let confirmToken = 'DHCP';
  if (method === 'manual') {
    const parsed = parseIpPrefix($('net_ip_prefix').value);
    if (!parsed || !$('net_gw').value.trim()) {
      return setBanner('err', t(state.lang, 'eq_net_invalid'));
    }
    payload = {
      method: 'manual',
      ip: parsed.ip,
      prefix: parsed.prefix,
      gateway: $('net_gw').value.trim(),
      dns: parseDnsList($('net_dns').value),
    };
    confirmToken = parsed.ip;
  }
  openModal({
    title: t(state.lang, 'eq_change_ip_confirm_title'),
    body: t(state.lang, 'eq_change_ip_warn', { ip: confirmToken }),
    expectedToken: confirmToken,
    onConfirm: async () => {
      try {
        const res = await api('/api/network', { method: 'PUT', body: JSON.stringify(payload) });
        setBanner('info', res.warning || t(state.lang, 'saved_ok'));
      } catch (e) { setBanner('err', e.message); }
    },
  });
};

$('btnRestart').onclick = () => {
  if (!state.connected) return setBanner('err', t(state.lang, 'need_connection'));
  openModal({
    title: t(state.lang, 'eq_restart_title'),
    body: t(state.lang, 'eq_restart_warn'),
    expectedToken: t(state.lang, 'eq_restart_token'),
    onConfirm: async () => {
      try {
        await api('/api/device/restart', { method: 'POST' });
        setBanner('info', t(state.lang, 'eq_restart_ok'));
      } catch (e) { setBanner('err', e.message); }
    },
  });
};

$('btnExportCfg').onclick = async () => {
  if (!state.connected) return setBanner('err', t(state.lang, 'need_connection'));
  try {
    const cfg = await api('/api/export');
    downloadText('century-config.json', JSON.stringify(cfg, null, 2), 'application/json');
  } catch (e) { setBanner('err', e.message); }
};

$('btnImportCfg').onclick = () => {
  if (!state.connected) return setBanner('err', t(state.lang, 'need_connection'));
  $('importCfgFile').click();
};
$('importCfgFile').onchange = async (ev) => {
  const file = ev.target.files[0];
  if (!file) return;
  const raw = await file.text();
  ev.target.value = '';
  try {
    const res = await api('/api/import', { method: 'POST', body: raw });
    state.pendingImportRaw = raw;
    const box = $('importPreviewBox');
    const diff = res.diff || [];
    box.style.display = 'block';
    box.innerHTML = `<h3>${t(state.lang, 'eq_import_preview', { count: diff.length })}</h3>
      <div class="mono" style="max-height:180px;overflow:auto;margin-bottom:10px">${diff.map((d) => `${escapeHtml(d.field)}: ${escapeHtml(JSON.stringify(d.current))} -> ${escapeHtml(JSON.stringify(d.requested))}`).join('<br>')}</div>
      <button type="button" class="btn pri" id="btnConfirmImportApply">${t(state.lang, 'eq_import_apply')}</button>`;
    $('btnConfirmImportApply').onclick = async () => {
      try {
        const applied = await api('/api/import?apply=1', { method: 'POST', body: state.pendingImportRaw });
        state.config = applied.config;
        box.style.display = 'none';
        populateAllForms();
        setBanner('ok', t(state.lang, 'saved_ok'));
      } catch (e) { setBanner('err', e.message); }
    };
  } catch (e) { setBanner('err', e.message); }
};

function populateAllForms() {
  const c = state.config || {};
  renderAntennas();
  renderInventory();

  const rf = c.rf || {};
  const rfid = rf.rfid || {};
  $('rf_freq_band').value = String(rfid.freq_band ?? 1);
  $('rf_inventory_mode').value = String(rfid.inventory_mode ?? 0);
  $('rf_session_value').value = String(rfid.session_value ?? 0);
  $('rf_target_value').value = String(rfid.target_value ?? 0);
  $('rf_target_state').value = String(rfid.target_state ?? 0);
  const rssi = rf.rssi_filter || {};
  setSw($('rf_rssi_enabled'), Boolean(rssi.enabled));
  $('rf_rssi_threshold').value = String(rssiThresholdToDbm(rssi.threshold ?? 750));

  const op = c.operation || {};
  $('op_work_mode').value = String(op.work_mode ?? 0);
  $('op_infrared_relay_mode').value = String(op.infrared_relay_mode ?? 0);
  setSw($('op_standalone'), Boolean(op.standalone));
  $('op_infrared_inputs').textContent = String(op.infrared_inputs ?? '-');
  setSw($('op_union_alarm_mode'), Boolean(op.union_alarm_mode));
  $('op_match_list_type').value = String(op.match_list_type ?? 0);
  $('op_alarm_compare').value = String(op.alarm_compare ?? 0);
  $('op_alarm_unit').value = String(op.alarm_unit ?? 0);
  $('op_heartbeat_interval').value = String(op.heartbeat_interval ?? 10);

  const snd = c.sound || {};
  const beep = snd.beep || {};
  $('snd_beep_mode').value = String(beep.mode ?? 0);
  updateBeepOffNote();
  $('snd_volume').value = String(snd.volume ?? 0);
  $('snd_active_tick').value = String(beep.active_tick ?? 0);
  $('snd_active_time').value = String(beep.active_time ?? 0);
  $('snd_stop_tick').value = String(beep.stop_tick ?? 0);
  $('snd_relay_alarm').textContent = String(snd.relay_alarm ?? '-');
  $('snd_default_alarm').value = String(op.security_default_alarm ?? 0);

  const lst = c.lists || {};
  state.listsDraft = {
    whitelist: Array.isArray(lst.whitelist) ? lst.whitelist.map((x) => ({ ...x })) : [],
    blacklist: Array.isArray(lst.blacklist) ? lst.blacklist.map((x) => ({ ...x })) : [],
  };
  $('lst_epc_list_work_mode').value = String(lst.epc_list_work_mode ?? 0);
  setSw($('lst_check_enable'), Boolean(op.check_whitelist_enable));
  $('lst_check_count').value = String((op.check_whitelist && op.check_whitelist.count) ?? 0);
  $('lst_check_time').value = String((op.check_whitelist && op.check_whitelist.time) ?? 0);
  $('lst_duration').value = String(op.whitelist_duration ?? 0);
  renderLists();

  const ig = c.integrations || {};
  const rep = ig.report || {};
  setSw($('int_rep_enable'), Boolean(rep.enable));
  $('int_rep_ip').value = rep.server_ip || '';
  $('int_rep_port').value = String(rep.server_port ?? '');
  $('int_rep_token').value = rep.auth_token || '';
  $('int_rep_interval').value = String(rep.interval ?? '');
  $('int_rep_ct').value = String(rep.connection_timeout ?? '');
  $('int_rep_rt').value = String(rep.read_timeout ?? '');

  const wm = ig.work_mode || {};
  $('int_wm_role').value = String(wm.role ?? 1);
  $('int_wm_master').value = wm.master_ip || '';
  $('int_wm_ct').value = String(wm.connection_timeout ?? '');
  $('int_wm_rt').value = String(wm.read_timeout ?? '');

  const cl = ig.cluster_config || {};
  setSw($('int_cl_enable'), Boolean(cl.enable));
  $('int_cl_role').value = String(cl.role ?? 0);
  $('int_cl_port').value = String(cl.listen_port ?? '');
  $('int_cl_gate').value = String(cl.gate_number ?? '');

  const sec = ig.security_epc_config || {};
  setSw($('int_sec_enable'), Boolean(sec.enable));
  $('int_sec_ip').value = sec.server_ip || '';
  $('int_sec_port').value = String(sec.server_port ?? '');

  const secb = ig.backup_security_epc_config || {};
  setSw($('int_secb_enable'), Boolean(secb.enable));
  $('int_secb_ip').value = secb.server_ip || '';
  $('int_secb_port').value = String(secb.server_port ?? '');

  const dev = c.device || {};
  $('eq_name').value = dev.name || '';
  $('eq_code').value = dev.device_code || '';
  $('eq_wh_code').value = dev.warehouse_code || '';
  $('eq_version').textContent = dev.version || '-';
  $('eq_address').textContent = dev.address ? `${dev.address.high}.${dev.address.low}` : '-';
  $('eq_clock').textContent = formatClock(dev.clock && dev.clock.iso);
  renderClockWarning();

  const net = c.network;
  if (net) {
    $('net_method').value = net.method === 'dhcp' ? 'dhcp' : 'manual';
    $('net_ip_prefix').value = net.ip ? `${net.ip}/${net.prefix ?? 24}` : '';
    $('net_gw').value = net.gateway || '';
    $('net_dns').value = Array.isArray(net.dns) ? net.dns.join(', ') : '';
    $('net_mac').textContent = net.mac || '-';
  } else {
    $('net_mac').textContent = t(state.lang, 'eq_net_unavailable');
  }
}

function downloadText(filename, content, mime) {
  const blob = new Blob([content], { type: mime });
  const a = document.createElement('a');
  a.href = URL.createObjectURL(blob);
  a.download = filename;
  a.click();
  URL.revokeObjectURL(a.href);
}

$('bannerClose').onclick = clearBanner;
$('btnLangEs').onclick = () => { state.lang = 'es'; applyI18n(); };
$('btnLangEn').onclick = () => { state.lang = 'en'; applyI18n(); };

async function syncFromServer({ silent = true } = {}) {
  if (state.syncInFlight) return;
  state.syncInFlight = true;
  try {
    const h = await api('/api/health');
    if (h && h.version) $('appVer').textContent = h.version;
    state.simulated = Boolean(h && h.simulated);
    $('simBadge').hidden = !state.simulated;
    if (h && h.connected) {
      if (!state.connected || state.ip !== (h.ip || state.ip)) {
        const cfg = await api('/api/config');
        state.connected = true;
        state.ip = h.ip || (cfg.network && cfg.network.ip) || '';
        state.config = cfg;
        populateAllForms();
        renderConnStatus();
        renderDiscover();
        renderDevClockWarning();
      }
      // Sincronizar estado de inventario entre pestañas.
      const inv = parseInventoryResponse(await api('/api/inventory'));
      state.invRunning = inv.running;
      state.invPaused = inv.paused;
      state.invRows = inv.items;
      renderInventory();
      if (state.invRunning && !state.invTimer) {
        const epoch = state.invEpoch;
        state.invTimer = setInterval(() => pollInventory(epoch), 500);
      } else if (!state.invRunning && state.invTimer) {
        clearInterval(state.invTimer);
        state.invTimer = null;
      }
    } else if (state.connected) {
      markDisconnected();
    }
  } catch (e) {
    if (!silent && e && e.code === 'server_down') {
      setBanner('err', e.message);
    } else if (e && e.code === 'server_down') {
      setBanner('err', e.message);
    }
  } finally {
    state.syncInFlight = false;
  }
}

window.addEventListener('focus', () => { syncFromServer({ silent: true }); });
document.addEventListener('visibilitychange', () => {
  if (!document.hidden) syncFromServer({ silent: true });
});

(async () => {
  applyI18n();
  await syncFromServer({ silent: true });
  setInterval(() => { syncFromServer({ silent: true }); }, 4000);
})();
