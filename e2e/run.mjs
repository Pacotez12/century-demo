import { spawn, execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { setTimeout as sleep } from 'node:timers/promises';
import { DICT } from '../web/i18n.js';
import { comparePNGFiles } from './png.mjs';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, '..');
const args = process.argv.slice(2);
const flagVal = (name) => {
  const i = args.indexOf(name);
  return i >= 0 ? args[i + 1] : null;
};
const externalUrl = flagVal('--url');
const saveRef = args.includes('--referencia');
const realMode = args.includes('--real');
const baseUrl = (externalUrl || 'http://127.0.0.1:18799').replace(/\/$/, '');
const targetIP = realMode ? '10.10.60.13' : '10.10.60.13';

let asserts = 0;
const failures = [];
function assert(cond, msg) {
  asserts++;
  if (!cond) {
    failures.push(msg);
    console.error('FAIL:', msg);
  }
}

async function waitForHealth(url, timeoutMs = 8000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const r = await fetch(`${url}/api/health`);
      if (r.ok) return;
    } catch {}
    await sleep(150);
  }
  throw new Error(`Server did not respond at ${url}/api/health`);
}

async function launchChrome(width) {
  const dbgPort = 9334;
  const userDir = `/tmp/cdp-e2e-${process.pid}`;
  const chrome = spawn('google-chrome', [
    '--headless=new',
    `--remote-debugging-port=${dbgPort}`,
    `--user-data-dir=${userDir}`,
    `--window-size=${width},900`,
    '--no-first-run',
    'about:blank',
  ], { stdio: 'ignore' });
  let ws;
  for (let i = 0; i < 50; i++) {
    try {
      const list = await (await fetch(`http://127.0.0.1:${dbgPort}/json`)).json();
      const target = list.find((t) => t.type === 'page');
      if (target) {
        ws = new WebSocket(target.webSocketDebuggerUrl);
        break;
      }
    } catch {}
    await sleep(150);
  }
  if (!ws) {
    chrome.kill();
    throw new Error('Could not connect to Chrome CDP');
  }
  await new Promise((r) => ws.addEventListener('open', r));
  let id = 0;
  const pending = new Map();
  const consoleErrors = [];
  ws.addEventListener('message', (e) => {
    const m = JSON.parse(e.data);
    if (m.id && pending.has(m.id)) {
      pending.get(m.id)(m);
      pending.delete(m.id);
    }
    if (m.method === 'Runtime.consoleAPICalled' && m.params.type === 'error') {
      consoleErrors.push(m.params.args.map((a) => a.value ?? a.description).join(' '));
    }
    if (m.method === 'Runtime.exceptionThrown') {
      consoleErrors.push('EXC ' + (m.params.exceptionDetails.exception?.description || m.params.exceptionDetails.text));
    }
  });
  const send = (method, params = {}) => new Promise((r) => {
    const i = ++id;
    pending.set(i, r);
    ws.send(JSON.stringify({ id: i, method, params }));
  });
  await send('Runtime.enable');
  await send('Page.enable');
  const page = {
    consoleErrors,
    async go(url) {
      await send('Page.navigate', { url });
      await sleep(900);
    },
    async eval(expr) {
      const r = await send('Runtime.evaluate', { expression: `(async()=>{${expr}})()`, awaitPromise: true, returnByValue: true });
      if (r.result?.exceptionDetails) throw new Error(r.result.exceptionDetails.exception?.description || r.result.exceptionDetails.text);
      return r.result?.result?.value;
    },
    async click(sel) {
      const ok = await page.eval(`const el=document.querySelector(${JSON.stringify(sel)}); if(!el) return false; el.scrollIntoView({block:'center'}); el.click(); return true;`);
      if (!ok) throw new Error(`Missing selector: ${sel}`);
    },
    async setViewport(w, h = 900) {
      await send('Emulation.setDeviceMetricsOverride', { width: w, height: h, deviceScaleFactor: 1, mobile: false });
    },
    async getMasks(selectors) {
      return page.eval(`
        const out = [];
        for (const s of ${JSON.stringify(selectors)}) {
          const el = document.querySelector(s);
          if (!el || el.offsetParent === null) continue;
          const r = el.getBoundingClientRect();
          out.push({ x: Math.max(0, Math.floor(r.left) - 2), y: Math.max(0, Math.floor(r.top) - 2), w: Math.ceil(r.width) + 4, h: Math.ceil(r.height) + 4 });
        }
        return out;
      `);
    },
    async shot(name, width, maskSelectors = ['#bannerMsg', '#eq_clock', '#clockWarnNote', '#invBody', '#kpiTags', '#kpiReads', '#kpiPeople', '#invStatus']) {
      await send('Emulation.setDeviceMetricsOverride', { width, height: 900, deviceScaleFactor: 1, mobile: false });
      const h = await page.eval('return Math.min(document.documentElement.scrollHeight, 2400)');
      await send('Emulation.setDeviceMetricsOverride', { width, height: Math.max(900, h), deviceScaleFactor: 1, mobile: false });
      await sleep(80);
      const outDir = path.join(__dirname, 'capturas', String(width));
      fs.mkdirSync(outDir, { recursive: true });
      const curPath = path.join(outDir, `${name}.png`);
      const r = await send('Page.captureScreenshot', { format: 'png' });
      fs.writeFileSync(curPath, Buffer.from(r.result.data, 'base64'));
      if (!realMode && width === 1366) {
        const refDir = path.join(__dirname, 'referencia');
        const refPath = path.join(refDir, `${name}.png`);
        if (saveRef) {
          fs.mkdirSync(refDir, { recursive: true });
          fs.copyFileSync(curPath, refPath);
        } else if (fs.existsSync(refPath)) {
          const masks = await page.getMasks(maskSelectors);
          const diffPath = path.join(__dirname, 'capturas', 'diff', `${name}.png`);
          const cmp = comparePNGFiles(refPath, curPath, diffPath, { masks });
          assert(cmp.diffPct <= 0.5, `Visual diff ${name}: ${cmp.diffPct.toFixed(2)}% > 0.5%`);
        }
      }
    },
    close() {
      try { ws.close(); } catch {}
      try { chrome.kill(); } catch {}
      try { fs.rmSync(userDir, { recursive: true, force: true }); } catch {}
    },
  };
  return page;
}

const SCREENS = ['devices', 'inventory', 'antennas', 'rf', 'operation', 'sound', 'lists', 'integrations', 'device'];

let child = null;
let binPath = null;
let page = null;
try {
  if (!externalUrl) {
    binPath = path.join('/tmp', `century-demo-e2e-${process.pid}`);
    execFileSync('go', ['build', '-o', binPath, './cmd/century-demo'], { cwd: repoRoot, stdio: 'inherit' });
    child = spawn(binPath, ['-simulado', '-no-browser', '-port', '18799'], { stdio: 'ignore' });
    await waitForHealth(baseUrl);
  } else {
    await waitForHealth(baseUrl);
  }

  page = await launchChrome(1366);
  await page.go(`${baseUrl}/`);

  // 1. Disconnected state assertions (ES & EN)
  for (const lang of ['es', 'en']) {
    await page.click(lang === 'es' ? '#btnLangEs' : '#btnLangEn');
    await sleep(120);
    const connText = await page.eval(`return document.getElementById('connText').textContent`);
    assert(connText === DICT[lang].status_disconnected, `[${lang}] disconnected status mismatch: got "${connText}"`);

    const btns = [
      { nav: 1, sel: '#btnInvToggle' },
      { nav: 1, sel: '#btnInvClear' },
      { nav: 1, sel: '#btnPeopleClear' },
      { nav: 2, sel: '#btnAntRead' },
      { nav: 2, sel: '#btnAntApply' },
      { nav: 3, sel: '#btnRfApply' },
      { nav: 4, sel: '#btnOpApply' },
      { nav: 5, sel: '#btnTestAlarm' },
      { nav: 5, sel: '#btnSndApply' },
      { nav: 6, sel: '#btnLstApply' },
      { nav: 7, sel: '#btnIntApply' },
      { nav: 8, sel: '#btnSyncClock' },
      { nav: 8, sel: '#btnEqApply' },
      { nav: 8, sel: '#btnRestart' },
      { nav: 8, sel: '#btnExportCfg' },
    ];
    for (const b of btns) {
      await page.eval(`document.querySelectorAll('#nav button')[${b.nav}].click(); return 1`);
      await page.click(b.sel);
      await sleep(50);
      const msg = await page.eval(`return document.getElementById('bannerMsg').textContent`);
      assert(msg === DICT[lang].need_connection, `[${lang}] ${b.sel} disconnected expected "${DICT[lang].need_connection}", got "${msg}"`);
    }
  }
  await page.click('#btnLangEs');
  await page.eval(`document.querySelectorAll('#nav button')[0].click(); return 1`);
  await page.shot('state-disconnected', 1366);

  // 2. Connection error state (intercept fetch to simulate unreachable IP)
  await page.eval(`
    window.__origFetch = window.fetch;
    window.fetch = async (url, opts) => {
      if (String(url).includes('/api/connect')) {
        return new Response(JSON.stringify({ error: 'No encontré una Century en esa IP.', code: 'unreachable', ip: '203.0.113.99' }), { status: 504, headers: { 'Content-Type': 'application/json' } });
      }
      return window.__origFetch(url, opts);
    };
    document.getElementById('manualIp').value = '203.0.113.99';
    return 1;
  `);
  await page.click('#btnManualConnect');
  await sleep(200);
  const errMsg = await page.eval(`return document.getElementById('bannerMsg').textContent`);
  assert(errMsg === DICT.es.dev_unreachable.replaceAll('{ip}', '203.0.113.99') || errMsg.includes('No hay ninguna Century respondiendo'), `unreachable error banner mismatch: "${errMsg}"`);
  await page.eval(`window.fetch = window.__origFetch; return 1`);

  // 3. Connect to simulated or real reader
  await page.eval(`document.getElementById('manualIp').value = ${JSON.stringify(targetIP)}; return 1`);
  await page.click('#btnManualConnect');
  await sleep(realMode ? 5500 : 1000);
  const connStatusOn = await page.eval(`return document.getElementById('connStatus').classList.contains('on')`);
  assert(connStatusOn, 'connStatus should be active after connect');

  let realExportBefore = null;
  if (realMode) {
    realExportBefore = await page.eval(`return await (await fetch('/api/export')).text()`);
  }

  // 4. Reload preserves session
  await page.go(`${baseUrl}/`);
  await sleep(1000);
  const connAfterReload = await page.eval(`return document.getElementById('connStatus').classList.contains('on')`);
  assert(connAfterReload, 'Session should persist across page reload when backend is connected');

  // 5. All 9 screens: element visibility, read-only disabled, screenshots & overflow at 4 widths
  for (let i = 0; i < SCREENS.length; i++) {
    await page.eval(`document.querySelectorAll('#nav button')[${i}].click(); return 1`);
    await sleep(150);
    if (SCREENS[i] === 'lists') {
      const hidden = await page.eval(`return ['btnListImport','btnAddEpc','newListEpc'].every(id => document.getElementById(id).offsetParent === null)`);
      assert(hidden, 'List edit controls (btnListImport/btnAddEpc/newListEpc) must be hidden');
      const roDisabled = await page.eval(`return ['lst_epc_list_work_mode','lst_check_count','lst_check_time'].every(id => document.getElementById(id).disabled)`);
      assert(roDisabled, 'Read-only list fields must be disabled');
    }
    if (SCREENS[i] === 'devices') {
      await page.click('#btnSearch');
      await sleep(realMode ? 4500 : 500);
    }
    await page.shot(`scr-${SCREENS[i]}`, 1366);
  }

  // Width overflow checks (760, 1024, 1366, 1920)
  for (const w of [760, 1024, 1366, 1920]) {
    await page.setViewport(w, 900);
    for (let i = 0; i < SCREENS.length; i++) {
      await page.eval(`document.querySelectorAll('#nav button')[${i}].click(); return 1`);
      await sleep(60);
      const ov = await page.eval(`return document.documentElement.scrollWidth - document.documentElement.clientWidth`);
      assert(ov <= 1, `Horizontal overflow at width=${w} screen=${SCREENS[i]}: +${ov}px`);
    }
    await page.eval(`document.querySelectorAll('#nav button')[1].click(); return 1`);
    await page.shot('scr-inventory', w);
  }
  await page.setViewport(1366, 900);

  // 6. Inventory reading & stopped states
  await page.eval(`document.querySelectorAll('#nav button')[1].click(); return 1`);
  await page.click('#btnInvToggle');
  await sleep(1200);
  const readingText = await page.eval(`return document.getElementById('invStatus').textContent`);
  assert(readingText === DICT.es.inv_state_reading, `Expected inventory status "${DICT.es.inv_state_reading}", got "${readingText}"`);
  await page.shot('state-inv-reading', 1366);
  await page.click('#btnInvToggle');
  await sleep(400);
  const stoppedText = await page.eval(`return document.getElementById('invStatus').textContent`);
  assert(stoppedText === DICT.es.inv_state_stopped, `Expected inventory status "${DICT.es.inv_state_stopped}", got "${stoppedText}"`);

  // 7. Apply with no changes (ES & EN)
  for (const lang of ['es', 'en']) {
    await page.click(lang === 'es' ? '#btnLangEs' : '#btnLangEn');
    await page.eval(`document.querySelectorAll('#nav button')[2].click(); return 1`);
    await page.click('#btnAntApply');
    await sleep(100);
    const msg = await page.eval(`return document.getElementById('bannerMsg').textContent`);
    assert(msg === DICT[lang].no_changes, `[${lang}] ant apply no-changes expected "${DICT[lang].no_changes}", got "${msg}"`);
  }
  await page.click('#btnLangEs');

  // 8. Validation: empty and out-of-range numeric field must NOT send PUT
  await page.eval(`
    window.__putCount = 0;
    window.__origFetch2 = window.fetch;
    window.fetch = async (url, opts) => {
      if (opts && String(opts.method || 'GET').toUpperCase() === 'PUT') window.__putCount++;
      return window.__origFetch2(url, opts);
    };
    return 1;
  `);
  // Empty dwell
  await page.eval(`document.querySelectorAll('#nav button')[2].click(); return 1`);
  await page.eval(`const el=document.querySelector('[data-ant-dwell="0"]'); el.dataset.orig=el.value; el.value=''; return 1`);
  await page.click('#btnAntApply');
  await sleep(100);
  const emptyMsg = await page.eval(`return document.getElementById('bannerMsg').textContent`);
  assert(emptyMsg === DICT.es.err_num_empty, `Empty numeric validation expected "${DICT.es.err_num_empty}", got "${emptyMsg}"`);
  // Out-of-range power
  await page.eval(`const d=document.querySelector('[data-ant-dwell="0"]'); d.value=d.dataset.orig; const p=document.querySelector('[data-ant-pwr="0"]'); p.dataset.orig=p.value; p.value='99'; return 1`);
  await page.click('#btnAntApply');
  await sleep(100);
  const rangeMsg = await page.eval(`return document.getElementById('bannerMsg').textContent`);
  assert(rangeMsg === DICT.es.ant_err_power_range, `Range validation expected "${DICT.es.ant_err_power_range}", got "${rangeMsg}"`);
  await page.eval(`const p=document.querySelector('[data-ant-pwr="0"]'); p.value=p.dataset.orig; return 1`);
  const putCount = await page.eval(`window.fetch = window.__origFetch2; return window.__putCount`);
  assert(putCount === 0, `Validation failures must not send PUT requests (sent ${putCount})`);

  // 9. Modal keyboard: Tab stays inside modal, Escape closes modal
  await page.eval(`document.querySelectorAll('#nav button')[8].click(); return 1`);
  await page.click('#btnRestart');
  await sleep(120);
  const modalOn = await page.eval(`return document.getElementById('modalBackdrop').classList.contains('on')`);
  assert(modalOn, 'Restart modal should open');
  await page.shot('state-modal-open', 1366);
  const tabStaysInside = await page.eval(`
    const bd = document.getElementById('modalBackdrop');
    for (let i = 0; i < 6; i++) {
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true }));
    }
    return bd.contains(document.activeElement);
  `);
  assert(tabStaysInside, 'Tab focus must stay inside modal');
  await page.eval(`document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true })); return 1`);
  await sleep(120);
  const modalAfterEsc = await page.eval(`return document.getElementById('modalBackdrop').classList.contains('on')`);
  assert(!modalAfterEsc, 'Escape must close modal');

  // Verify real reader config untouched
  if (realMode && realExportBefore !== null) {
    const realExportAfter = await page.eval(`return await (await fetch('/api/export')).text()`);
    assert(realExportBefore === realExportAfter, 'Real reader export changed during --real E2E run!');
  }

  // Disconnect cleanly
  await page.eval(`await fetch('/api/disconnect', { method: 'POST' }); return 1`);
  assert(page.consoleErrors.length === 0, `Console errors detected: ${page.consoleErrors.join(' | ')}`);

  console.log(`E2E ${realMode ? '(real)' : '(simulado)'} ${saveRef ? '[referencia]' : ''}: ${asserts} asserts, ${failures.length} failures`);
  if (failures.length) process.exitCode = 1;
} finally {
  if (page) page.close();
  if (child) child.kill('SIGTERM');
  if (binPath) try { fs.unlinkSync(binPath); } catch {}
}
