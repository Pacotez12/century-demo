import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { inventoryToCsv, listToCsv } from './logic.js';

const appJs = fs.readFileSync(new URL('./app.js', import.meta.url), 'utf8');

// XSS-1: renderResults debe escapar r.field con escapeHtml.
test('ADV XSS-1: renderResults escapes r.field', () => {
  assert.match(
    appJs,
    /<tr><td>\$\{escapeHtml\(r\.field\)\}<\/td>/,
    'r.field debe estar envuelto en escapeHtml()'
  );
});

// XSS-4: renderAntennas debe escapar a.dwell_ms dentro de value="...".
test('ADV XSS-4: renderAntennas escapes a.dwell_ms', () => {
  assert.match(
    appJs,
    /value="\$\{escapeHtml\(a\.dwell_ms \?\? 1000\)\}"/,
    'a.dwell_ms debe estar envuelto en escapeHtml()'
  );
});

// XSS-2: escapeHtml debe escapar comilla simple (').
test('ADV XSS-2: escapeHtml escapes single quotes', () => {
  const m = appJs.match(/function escapeHtml\(s\) \{([\s\S]*?)\n\}/);
  assert.ok(m, 'no se encontró escapeHtml');
  assert.ok(m[1].includes('&#39;') || m[1].includes('&#x27;'), 'escapeHtml debe escapar comilla simple');
});

// FILE-4: inventoryToCsv y listToCsv deben neutralizar =,+,-,@ y citar comas/comillas.
test('ADV FILE-4: inventoryToCsv and listToCsv escape commas and neutralize formulas', () => {
  const inv = inventoryToCsv([
    { epc: "=CMD|'/C calc'!A0,INJ", antenna: 1, reads: 1, rssi: -50, first: '10:00:00', last: '10:00:01' },
  ]);
  assert.ok(inv.includes('"\'=CMD|\'/C calc\'!A0,INJ",1,1,-50,10:00:00,10:00:01'), `CSV inesperado: ${inv}`);

  const lst = listToCsv([
    { epc: '=1+1', ant: 1 },
    { epc: '+2', ant: 2 },
    { epc: '-cmd', ant: 3 },
    { epc: '@SUM(A1)', ant: 4 },
  ]);
  assert.ok(lst.includes("\n'=1+1,1"), `listCsv inesperado: ${lst}`);
  assert.ok(lst.includes("\n'+2,2"), `listCsv inesperado: ${lst}`);
  assert.ok(lst.includes("\n'-cmd,3"), `listCsv inesperado: ${lst}`);
  assert.ok(lst.includes("\n'@SUM(A1),4"), `listCsv inesperado: ${lst}`);
});

// CONC-1: stopInventoryPolling incrementa invEpoch y btnInvToggle limpia invTimer previo.
test('ADV CONC-1: inventory polling guards against stale responses and duplicate timers', () => {
  assert.match(appJs, /invEpoch:\s*0/, 'falta invEpoch en state');
  assert.match(appJs, /function stopInventoryPolling\(\)[\s\S]*?state\.invEpoch\s*\+=/, 'stopInventoryPolling debe incrementar invEpoch');
  assert.match(appJs, /if \(state\.invTimer\) clearInterval\(state\.invTimer\);/, 'btnInvToggle debe limpiar invTimer previo');
});
