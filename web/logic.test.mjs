import test from 'node:test';
import assert from 'node:assert/strict';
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

test('tenthsToDbm converts tenths of dBm to dBm with one decimal', () => {
  assert.equal(tenthsToDbm(330), 33.0);
  assert.equal(tenthsToDbm(235), 23.5);
  assert.equal(tenthsToDbm(0), 0);
});

test('dbmToTenths converts dBm to rounded tenths', () => {
  assert.equal(dbmToTenths(33), 330);
  assert.equal(dbmToTenths(23.5), 235);
  assert.equal(dbmToTenths('30.2'), 302);
});

test('rssiThresholdToDbm and dbmToRssiThreshold convert 750 <-> -75', () => {
  assert.equal(rssiThresholdToDbm(750), -75);
  assert.equal(rssiThresholdToDbm(625), -62.5);
  assert.equal(dbmToRssiThreshold(-75), 750);
  assert.equal(dbmToRssiThreshold('-62.5'), 625);
});

test('clockWarning flags difference_seconds > 60 in absolute value', () => {
  assert.deepEqual(clockWarning(12), { warn: false, absSeconds: 12, days: 0, minutes: 0 });
  assert.deepEqual(clockWarning(-60), { warn: false, absSeconds: 60, days: 0, minutes: 1 });
  const res = clockWarning(1201232.5);
  assert.equal(res.warn, true);
  assert.equal(res.days, 13);
  assert.equal(clockWarning(-90).warn, true);
});

test('hasEnabledAntenna requires at least one enabled antenna', () => {
  assert.equal(hasEnabledAntenna([{ enabled: false }, { enabled: false }]), false);
  assert.equal(hasEnabledAntenna([{ enabled: false }, { enabled: true }]), true);
  assert.equal(hasEnabledAntenna([]), false);
});

test('diffGroupFields returns only changed top-level fields for objects', () => {
  const original = {
    rfid: { inventory_mode: 0, session_value: 0, freq_band: 1 },
    rssi_filter: { enabled: true, threshold: 750 },
  };
  const edited = {
    rfid: { inventory_mode: 0, session_value: 2, freq_band: 1 },
    rssi_filter: { enabled: true, threshold: 750 },
  };
  assert.deepEqual(diffGroupFields('rf', original, edited), {
    rfid: { inventory_mode: 0, session_value: 2, freq_band: 1 },
  });
});

test('diffGroupFields returns empty object when nothing changed', () => {
  const original = { volume: 2, beep: { mode: 2, active_tick: 1 } };
  const edited = { volume: 2, beep: { mode: 2, active_tick: 1 } };
  assert.deepEqual(diffGroupFields('sound', original, edited), {});
});

test('diffGroupFields wraps antennas array under antennas key only when changed', () => {
  const orig = [
    { enabled: true, dwell_ms: 1000, power_tenths: 330 },
    { enabled: false, dwell_ms: 1000, power_tenths: 230 },
  ];
  const same = [
    { enabled: true, dwell_ms: 1000, power_tenths: 330 },
    { enabled: false, dwell_ms: 1000, power_tenths: 230 },
  ];
  assert.deepEqual(diffGroupFields('antennas', orig, same), {});

  const changed = [
    { enabled: true, dwell_ms: 1000, power_tenths: 300 },
    { enabled: false, dwell_ms: 1000, power_tenths: 230 },
  ];
  assert.deepEqual(diffGroupFields('antennas', orig, changed), { antennas: changed });
});

test('parseIpPrefix parses valid IPv4/prefix and rejects invalid ones', () => {
  assert.deepEqual(parseIpPrefix('10.10.60.13/24'), { ip: '10.10.60.13', prefix: 24 });
  assert.equal(parseIpPrefix('10.10.60.13'), null);
  assert.equal(parseIpPrefix('999.1.1.1/24'), null);
  assert.equal(parseIpPrefix('10.10.60.13/33'), null);
});

test('parseDnsList splits comma or whitespace separated DNS servers', () => {
  assert.deepEqual(parseDnsList('1.1.1.1, 8.8.8.8'), ['1.1.1.1', '8.8.8.8']);
  assert.deepEqual(parseDnsList('  '), []);
});

test('isConfirmMatch checks trimmed exact match', () => {
  assert.equal(isConfirmMatch(' REINICIAR ', 'REINICIAR'), true);
  assert.equal(isConfirmMatch('reiniciar', 'REINICIAR'), false);
  assert.equal(isConfirmMatch('10.10.60.99', '10.10.60.99'), true);
});

test('inventoryToCsv and listToCsv/parseListCsv round-trip cleanly', () => {
  const csv = inventoryToCsv([
    { epc: 'E280', ant: 1, reads: 5, rssi: -52, first: '09:00:00', last: '09:00:05' },
  ]);
  assert.match(csv, /^EPC,Antena,Lecturas,RSSI,Primera,Ultima\nE280,1,5,-52,09:00:00,09:00:05/);

  const listCsv = listToCsv([{ epc: 'E280', ant: 2 }]);
  assert.deepEqual(parseListCsv(listCsv), [{ epc: 'E280', ant: 2 }]);
});

test('formatClock formats ISO timestamp as dd/mm/yyyy HH:mm:ss', () => {
  assert.equal(formatClock('2026-12-03T11:58:35-03:00'), '03/12/2026 11:58:35');
  assert.equal(formatClock(''), '-');
  assert.equal(formatClock(null), '-');
});

test('rssiToPercent maps -80..-30 dBm to 0..100 and handles null', () => {
  assert.equal(rssiToPercent(-80), 0);
  assert.equal(rssiToPercent(-55), 50);
  assert.equal(rssiToPercent(-30), 100);
  assert.equal(rssiToPercent(-95), 0);
  assert.equal(rssiToPercent(-20), 100);
  assert.equal(rssiToPercent(null), 0);
  assert.equal(rssiToPercent(undefined), 0);
});

test('inventoryStatus returns paused, running, or stopped', () => {
  assert.equal(inventoryStatus({ running: true, paused: true }), 'paused');
  assert.equal(inventoryStatus({ running: false, paused: true }), 'paused');
  assert.equal(inventoryStatus({ running: true, paused: false }), 'running');
  assert.equal(inventoryStatus({ running: false, paused: false }), 'stopped');
  assert.equal(inventoryStatus(null), 'stopped');
});

test('parseInventoryResponse normalizes {running, paused, items}', () => {
  const res = parseInventoryResponse({
    running: true,
    paused: false,
    items: [{ epc: 'E280', antenna: 2, reads: 3, rssi: -60, first: '10:00:00', last: '10:00:02' }],
  });
  assert.equal(res.running, true);
  assert.equal(res.paused, false);
  assert.equal(res.items.length, 1);
  assert.equal(res.items[0].antenna, 2);

  assert.deepEqual(parseInventoryResponse(null), { running: false, paused: false, items: [] });
});

test('inventoryToCsv supports antenna field as well as ant', () => {
  const csv = inventoryToCsv([
    { epc: 'E280', antenna: 3, reads: 2, rssi: -65, first: '10:00:00', last: '10:00:01' },
  ]);
  assert.match(csv, /E280,3,2,-65,10:00:00,10:00:01/);
});

test('classifyDiscoverDevice handles connected, cable without ip, reachable, and other_net', () => {
  assert.equal(classifyDiscoverDevice({ connected: true, source: 'conocida', ip: '10.10.60.13', reachable: true }), 'connected');
  assert.equal(classifyDiscoverDevice({ source: 'conectada', ip: '10.10.60.13', reachable: true }), 'connected');
  assert.equal(classifyDiscoverDevice({ source: 'cable', ip: '', reachable: false }), 'cable_no_ip');
  assert.equal(classifyDiscoverDevice({ source: 'cable', ip: '169.254.1.2', reachable: false }), 'other_net');
  assert.equal(classifyDiscoverDevice({ source: 'barrido', ip: '10.10.60.14', reachable: true }), 'reachable');
  assert.equal(classifyDiscoverDevice({ source: 'conocida', ip: '10.10.60.15', reachable: true }), 'reachable');
  assert.equal(classifyDiscoverDevice({ source: 'conocida', ip: '192.168.1.50', reachable: false }), 'other_net');
});

test('formatTimeLocal formats ISO with nanoseconds to local HH:mm:ss', () => {
  assert.equal(formatTimeLocal('2026-12-17T12:05:09.987654321'), '12:05:09');
  assert.equal(formatTimeLocal('09:00:00'), '09:00:00');
  assert.equal(formatTimeLocal(''), '-');
  assert.equal(formatTimeLocal(null), '-');
});

test('isBeepOffError detects 409 with code beep_off', () => {
  assert.equal(isBeepOffError({ status: 409, code: 'beep_off' }), true);
  assert.equal(isBeepOffError({ status: 409, code: 'other' }), false);
  assert.equal(isBeepOffError({ status: 500, code: 'beep_off' }), false);
  assert.equal(isBeepOffError(null), false);
});

test('isBeepDisabled returns true only when beep mode is 2', () => {
  assert.equal(isBeepDisabled(2), true);
  assert.equal(isBeepDisabled('2'), true);
  assert.equal(isBeepDisabled(0), false);
  assert.equal(isBeepDisabled(1), false);
});

test('alarmTestSuccessKey returns forced key when forceBeep is true', () => {
  assert.equal(alarmTestSuccessKey(true), 'snd_test_ok_forced');
  assert.equal(alarmTestSuccessKey(false), 'snd_test_ok');
});

test('isCmStuckError detects 503 with code cm_stuck', () => {
  assert.equal(isCmStuckError({ status: 503, code: 'cm_stuck', ip: '10.10.60.13' }), true);
  assert.equal(isCmStuckError({ status: 503, code: 'other' }), false);
  assert.equal(isCmStuckError({ status: 500, code: 'cm_stuck' }), false);
  assert.equal(isCmStuckError(null), false);
});

test('shouldShowDevicesClockWarning checks device.clock.difference_seconds > 60', () => {
  assert.equal(shouldShowDevicesClockWarning({ device: { clock: { difference_seconds: 61 } } }), true);
  assert.equal(shouldShowDevicesClockWarning({ device: { clock: { difference_seconds: 60 } } }), false);
  assert.equal(shouldShowDevicesClockWarning({ device: { clock: { difference_seconds: 0 } } }), false);
  assert.equal(shouldShowDevicesClockWarning({ device: {} }), false);
  assert.equal(shouldShowDevicesClockWarning(null), false);
});

test('validateNumberValue rejects empty, non-numeric, non-integer, and out-of-range values', () => {
  assert.deepEqual(validateNumberValue('', { min: 1, max: 65535, integer: true }), { ok: false, reason: 'empty' });
  assert.deepEqual(validateNumberValue('   ', { min: 0 }), { ok: false, reason: 'empty' });
  assert.deepEqual(validateNumberValue('abc', { min: 0 }), { ok: false, reason: 'range' });
  assert.deepEqual(validateNumberValue('12.5', { min: 1, max: 65535, integer: true }), { ok: false, reason: 'range' });
  assert.deepEqual(validateNumberValue('0', { min: 1, max: 65535, integer: true }), { ok: false, reason: 'range' });
  assert.deepEqual(validateNumberValue('70000', { min: 1, max: 65535, integer: true }), { ok: false, reason: 'range' });
  assert.deepEqual(validateNumberValue('33.5', { min: 0, max: 33 }), { ok: false, reason: 'range' });
  assert.deepEqual(validateNumberValue('23.5', { min: 0, max: 33 }), { ok: true, value: 23.5 });
  assert.deepEqual(validateNumberValue('1000', { min: 1, max: 65535, integer: true }), { ok: true, value: 1000 });
});

test('isNetworkFailure detects fetch network errors', () => {
  assert.equal(isNetworkFailure(new TypeError('Failed to fetch')), true);
  assert.equal(isNetworkFailure(new TypeError('Load failed')), true);
  assert.equal(isNetworkFailure(new Error('NetworkError when attempting to fetch resource.')), true);
  assert.equal(isNetworkFailure({ status: 400, message: 'Bad request' }), false);
  assert.equal(isNetworkFailure(null), false);
});
