import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { DICT, t } from './i18n.js';

test('i18n dictionary has both es and en with identical non-empty keys', () => {
  assert.ok(DICT.es && DICT.en, 'DICT must define es and en');
  const esKeys = Object.keys(DICT.es).sort();
  const enKeys = Object.keys(DICT.en).sort();
  assert.deepEqual(esKeys, enKeys, 'es and en must have identical keys');
  for (const k of esKeys) {
    assert.equal(typeof DICT.es[k], 'string', `es.${k} must be a string`);
    assert.equal(typeof DICT.en[k], 'string', `en.${k} must be a string`);
    assert.ok(DICT.es[k].trim().length > 0, `es.${k} must not be empty`);
    assert.ok(DICT.en[k].trim().length > 0, `en.${k} must not be empty`);
  }
});

test('t() translates keys and interpolates parameters', () => {
  assert.equal(typeof t('es', 'nav_devices'), 'string');
  assert.equal(typeof t('en', 'nav_devices'), 'string');
  assert.notEqual(t('es', 'nav_devices'), t('en', 'nav_devices'));
});

test('i18n includes inventory status, search progress, version column, and cable-without-ip keys in es and en', () => {
  for (const key of [
    'inv_state_reading',
    'inv_state_paused',
    'inv_state_stopped',
    'dev_cable_no_ip',
    'dev_cable_hint',
    'dev_searching',
    'dev_searching_table',
    'dev_col_version',
  ]) {
    assert.ok(DICT.es[key], `missing es.${key}`);
    assert.ok(DICT.en[key], `missing en.${key}`);
  }
  assert.equal(DICT.es.inv_state_reading, 'Leyendo');
  assert.equal(DICT.es.inv_state_paused, 'En pausa mientras se aplica un cambio');
  assert.equal(DICT.es.inv_state_stopped, 'Detenido');
  assert.equal(DICT.es.dev_cable_no_ip, 'Century detectada en el cable, IP desconocida');
  assert.equal(DICT.es.dev_searching, 'Buscando…');
  assert.equal(DICT.es.dev_searching_table, 'Buscando equipos en tus placas de red…');
});

test('i18n includes alarm force-beep and beep-off note keys in es and en', () => {
  for (const key of [
    'snd_force_beep_msg',
    'snd_force_beep_btn',
    'snd_test_ok_forced',
    'snd_beep_off_note',
  ]) {
    assert.ok(DICT.es[key], `missing es.${key}`);
    assert.ok(DICT.en[key], `missing en.${key}`);
  }
  assert.equal(DICT.es.snd_force_beep_btn, 'Probar igual');
  assert.equal(DICT.es.snd_test_ok_forced, 'Alarma probada. El beep y la luz volvieron a quedar apagados.');
  assert.equal(DICT.es.snd_beep_off_note, 'Con Beep y luz apagado, el equipo no suena ni prende luces.');
});

test('i18n includes cm_stuck restart and devices clock warning keys in es and en', () => {
  for (const key of [
    'dev_restart_btn',
    'dev_restarting_countdown',
    'dev_clock_behind',
    'dev_sync_clock_btn',
  ]) {
    assert.ok(DICT.es[key], `missing es.${key}`);
    assert.ok(DICT.en[key], `missing en.${key}`);
  }
  assert.equal(DICT.es.dev_restart_btn, 'Reiniciar equipo');
  assert.equal(DICT.es.dev_clock_behind, 'El reloj del equipo está atrasado. Se pierde al reiniciar.');
  assert.equal(DICT.es.dev_sync_clock_btn, 'Poner en hora');
});

test('i18n includes numeric validation keys in es and en', () => {
  for (const key of ['err_num_empty', 'err_num_range', 'err_num_integer', 'ant_err_dwell_range']) {
    assert.ok(DICT.es[key], `missing es.${key}`);
    assert.ok(DICT.en[key], `missing en.${key}`);
  }
});

test('index.html loads app.js as module without inline script code or external URLs', () => {
  const html = fs.readFileSync(new URL('./index.html', import.meta.url), 'utf8');
  assert.ok(!/https?:\/\//i.test(html), 'index.html must not reference external URLs or CDNs');
  assert.ok(html.includes('<script type="module" src="app.js"></script>'), 'index.html must load app.js as module');
  const scriptMatches = [...html.matchAll(/<script\b[^>]*>([\s\S]*?)<\/script>/gi)];
  for (const m of scriptMatches) {
    assert.equal(m[1].trim(), '', 'index.html must not contain inline <script> code');
  }
});

test('app.js imports from ./i18n.js and ./logic.js', () => {
  const app = fs.readFileSync(new URL('./app.js', import.meta.url), 'utf8');
  assert.ok(app.includes("from './i18n.js'"), 'app.js must import from ./i18n.js');
  assert.ok(app.includes("from './logic.js'"), 'app.js must import from ./logic.js');
});
