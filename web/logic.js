/**
 * Pure domain logic for Century Demo UI (unit conversions, diffs, validation, CSV).
 */

export function tenthsToDbm(tenths) {
  const n = Number(tenths);
  if (!Number.isFinite(n)) return 0;
  return Math.round(n) / 10;
}

export function dbmToTenths(dbm) {
  const n = Number(String(dbm).replace(',', '.'));
  if (!Number.isFinite(n)) return 0;
  return Math.round(n * 10);
}

export function rssiThresholdToDbm(raw) {
  const n = Number(raw);
  if (!Number.isFinite(n)) return 0;
  return -Math.round(n) / 10;
}

export function dbmToRssiThreshold(dbm) {
  const n = Number(String(dbm).replace(',', '.'));
  if (!Number.isFinite(n)) return 0;
  return Math.round(Math.abs(n) * 10);
}

export function clockWarning(differenceSeconds) {
  const absSeconds = Math.abs(Number(differenceSeconds) || 0);
  const warn = absSeconds > 60;
  const days = Math.floor(absSeconds / 86400);
  const minutes = Math.floor(absSeconds / 60);
  return { warn, absSeconds, days, minutes };
}

export function hasEnabledAntenna(antennas) {
  return Array.isArray(antennas) && antennas.some((a) => Boolean(a && a.enabled));
}

function deepEqual(a, b) {
  if (a === b) return true;
  if (a == null || b == null) return a === b;
  if (typeof a !== typeof b) return false;
  if (Array.isArray(a)) {
    if (!Array.isArray(b) || a.length !== b.length) return false;
    return a.every((v, i) => deepEqual(v, b[i]));
  }
  if (typeof a === 'object') {
    const ka = Object.keys(a);
    const kb = Object.keys(b);
    if (ka.length !== kb.length) return false;
    return ka.every((k) => Object.prototype.hasOwnProperty.call(b, k) && deepEqual(a[k], b[k]));
  }
  return false;
}

export function diffGroupFields(group, original, edited) {
  if (group === 'antennas') {
    if (!Array.isArray(edited)) return {};
    if (deepEqual(original, edited)) return {};
    return { antennas: edited };
  }
  const out = {};
  if (!edited || typeof edited !== 'object') return out;
  const orig = original && typeof original === 'object' ? original : {};
  for (const key of Object.keys(edited)) {
    if (!deepEqual(orig[key], edited[key])) {
      out[key] = edited[key];
    }
  }
  return out;
}

export function parseIpPrefix(value) {
  const s = String(value || '').trim();
  const parts = s.split('/');
  if (parts.length !== 2) return null;
  const ip = parts[0].trim();
  const prefix = Number(parts[1].trim());
  if (!Number.isInteger(prefix) || prefix < 1 || prefix > 30) return null;
  const octets = ip.split('.');
  if (octets.length !== 4) return null;
  for (const o of octets) {
    if (!/^\d{1,3}$/.test(o)) return null;
    const n = Number(o);
    if (n < 0 || n > 255) return null;
  }
  return { ip, prefix };
}

export function parseDnsList(value) {
  return String(value || '')
    .split(/[\s,]+/)
    .map((x) => x.trim())
    .filter(Boolean);
}

export function isConfirmMatch(input, expected) {
  return String(input || '').trim() === String(expected || '').trim();
}

function csvCell(value) {
  if (typeof value === 'number' && Number.isFinite(value)) {
    return String(value);
  }
  let s = String(value ?? '');
  if (/^[=+\-@\t\r]/.test(s)) {
    s = "'" + s;
  }
  if (/[",\n\r]/.test(s)) {
    return `"${s.replace(/"/g, '""')}"`;
  }
  return s;
}

export function inventoryToCsv(rows) {
  const header = 'EPC,Antena,Lecturas,RSSI,Primera,Ultima';
  const lines = (rows || []).map((r) => [
    r.epc ?? '',
    r.antenna ?? r.ant ?? '',
    r.reads ?? 0,
    r.rssi ?? '',
    r.first ?? '',
    r.last ?? '',
  ].map(csvCell).join(','));
  return [header, ...lines].join('\n');
}

export function listToCsv(rows) {
  const header = 'EPC,Antena';
  const lines = (rows || []).map((r) => `${csvCell(r.epc ?? '')},${csvCell(r.ant ?? 1)}`);
  return [header, ...lines].join('\n');
}

export function parseListCsv(text) {
  const lines = String(text || '')
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter(Boolean);
  const out = [];
  for (const line of lines) {
    const [rawEpc, rawAnt] = line.split(',').map((x) => x.trim());
    if (!rawEpc || rawEpc.toUpperCase() === 'EPC') continue;
    const ant = Number(rawAnt);
    out.push({ epc: rawEpc, ant: Number.isInteger(ant) && ant >= 1 && ant <= 8 ? ant : 1 });
  }
  return out;
}

export function formatClock(iso) {
  if (!iso) return '-';
  const m = String(iso).trim().match(/^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})/);
  if (m) {
    return `${m[3]}/${m[2]}/${m[1]} ${m[4]}:${m[5]}:${m[6]}`;
  }
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return String(iso);
  const pad = (n) => String(n).padStart(2, '0');
  return `${pad(d.getDate())}/${pad(d.getMonth() + 1)}/${d.getFullYear()} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

export function formatTimeLocal(iso) {
  if (!iso) return '-';
  const s = String(iso).trim();
  if (/^\d{2}:\d{2}:\d{2}$/.test(s)) return s;
  const normalized = s.replace(/(\.\d{3})\d+/, '$1');
  const d = new Date(normalized);
  if (Number.isNaN(d.getTime())) return s;
  const pad = (n) => String(n).padStart(2, '0');
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

export function rssiToPercent(rssi) {
  if (rssi == null || rssi === '') return 0;
  const n = Number(rssi);
  if (!Number.isFinite(n)) return 0;
  return Math.max(0, Math.min(100, Math.round(((n + 80) / 50) * 100)));
}

export function inventoryStatus(inv) {
  if (!inv || typeof inv !== 'object') return 'stopped';
  if (inv.paused) return 'paused';
  if (inv.running) return 'running';
  return 'stopped';
}

export function parseInventoryResponse(data) {
  if (Array.isArray(data)) {
    return { running: false, paused: false, items: data };
  }
  if (data && typeof data === 'object') {
    return {
      running: Boolean(data.running),
      paused: Boolean(data.paused),
      items: Array.isArray(data.items) ? data.items : [],
    };
  }
  return { running: false, paused: false, items: [] };
}

export function classifyDiscoverDevice(d) {
  if (!d || typeof d !== 'object') return 'other_net';
  if (d.connected || d.source === 'conectada') return 'connected';
  if (d.source === 'cable' && !d.ip) return 'cable_no_ip';
  if (d.reachable) return 'reachable';
  return 'other_net';
}

export function isBeepOffError(err) {
  return Boolean(err && err.status === 409 && err.code === 'beep_off');
}

export function isBeepDisabled(mode) {
  return Number(mode) === 2;
}

export function alarmTestSuccessKey(forceBeep) {
  return forceBeep ? 'snd_test_ok_forced' : 'snd_test_ok';
}

export function isCmStuckError(err) {
  return Boolean(err && err.status === 503 && err.code === 'cm_stuck');
}

export function shouldShowDevicesClockWarning(config) {
  const diff = config && config.device && config.device.clock && config.device.clock.difference_seconds;
  return Number(diff) > 60;
}

export function validateNumberValue(raw, { min, max, integer = false } = {}) {
  const s = String(raw ?? '').trim();
  if (!s) return { ok: false, reason: 'empty' };
  const n = Number(s.replace(',', '.'));
  if (!Number.isFinite(n)) return { ok: false, reason: 'range' };
  if (integer && !Number.isInteger(n)) return { ok: false, reason: 'range' };
  if (min !== undefined && n < min) return { ok: false, reason: 'range' };
  if (max !== undefined && n > max) return { ok: false, reason: 'range' };
  return { ok: true, value: n };
}

export function isNetworkFailure(err) {
  if (!err || typeof err !== 'object' || err.status != null) return false;
  const msg = String(err.message || '');
  return err.name === 'TypeError' && /failed to fetch|load failed|networkerror/i.test(msg)
    || /networkerror when attempting to fetch/i.test(msg);
}
