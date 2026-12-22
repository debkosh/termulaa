// What both checks need: termulaa from this tree with a home of its own, the
// stand-in site, and an emulated phone.
import { createRequire } from 'module';
import { spawn, execFileSync } from 'child_process';
import { fileURLToPath } from 'url';
import path from 'path';
import fs from 'fs';

export const { chromium } = createRequire(import.meta.url)('playwright');

export async function setup(part, PORT, SITE) {
  const here = path.dirname(fileURLToPath(import.meta.url));
  const src = path.resolve(here, '../../../src'), T = path.resolve(here, '../../../.tmp/browser-e2e/' + part), H = T + '/home';
  fs.rmSync(T, { recursive: true, force: true });
  fs.mkdirSync(H, { recursive: true });
  // termulaa has the scratch home; Chrome on a Mac wants the real one.
  const chrome = process.env.TERMULAA_BROWSER || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
  fs.writeFileSync(T + '/chrome.sh', `#!/bin/sh\nHOME='${process.env.HOME}' exec '${chrome}' "$@"\n`, { mode: 0o755 });
  const go = k => execFileSync('go', ['env', k]).toString().trim();
  const env = { ...process.env, GOPATH: go('GOPATH'), GOCACHE: go('GOCACHE'), GOMODCACHE: go('GOMODCACHE'), HOME: H,
    TERMULAA_BROWSER: T + '/chrome.sh', KEYKOSH_ROOT: '', CLAUDE_CODE_SESSION_ID: '', TMUX_PANE: '' };
  const log = fs.openSync(T + '/termulaa.log', 'w');
  let pass = 0, fail = 0, seen;
  // What the phone showed and heard goes with a failure.
  const ok = (n, v, x = '') => {
    v ? pass++ : fail++; console.log(v ? 'PASS' : 'FAIL', n, v ? '' : x);
    if (!v && seen) { const f = `${T}/fail-${fail}`; seen.screenshot({ path: f + '.png' }).catch(() => {}); seen.evaluate(() => heard.join('\n')).then(h => fs.writeFileSync(f + '.txt', h), () => {}); }
  };
  const sleep = ms => new Promise(r => setTimeout(r, ms));
  const until = async (f, ms = 8000) => { const e = Date.now() + ms; while (Date.now() < e) { try { const v = await f(); if (v) return v; } catch {} await sleep(80); } return false; };
  process.on('unhandledRejection', e => ok('unhandled', false, e.message));

  const t = { ok, sleep, until, H, siteOut: '' };
  const site = spawn('node', [here + '/site.mjs', String(SITE)]);
  site.stdout.on('data', d => t.siteOut += d);
  const base = `127.0.0.1:${PORT}`;
  let server, phones;
  t.start = () => { server = spawn('go', ['run', './cmd/termulaa', '-port', String(PORT)], { env, cwd: src, detached: true, stdio: ['ignore', log, log] }); return until(async () => (await fetch(`http://${base}/health`)).ok, 60000); };
  t.stop = () => { try { process.kill(-server.pid, 'SIGINT'); } catch {} };
  t.agent = (as, name, profile = '') => chromium.connectOverCDP(`ws://${base}/ws/browser/agent?${new URLSearchParams({ as, name, profile })}`);
  t.login = (as, name, url, profile = '', why = 'To read the asset portal and list its APIs for the connector.') =>
    fetch(`http://${base}/api/browser/login`, { method: 'POST', body: JSON.stringify({ url, why, as, name, profile }) }).then(r => r.json());
  t.cli = (...args) => new Promise(done => { const p = spawn('go', ['run', './cmd/termulaa', 'browser', ...args], { cwd: src, env }); let o = ''; p.stdout.on('data', d => o += d); p.stderr.on('data', d => o += d); p.on('close', c => done({ c, o })); });
  t.phone = async init => {
    phones = await chromium.launch();
    const phone = await (await phones.newContext({ viewport: { width: 390, height: 780 }, deviceScaleFactor: 3, hasTouch: true, isMobile: true, permissions: ['clipboard-read'] })).newPage();
    phone.setDefaultTimeout(6000);
    phone.on('pageerror', e => ok('page error', false, e.message));
    await phone.addInitScript(() => {
      window.heard = [];
      const note = s => heard.push((performance.now() | 0) + ' ' + s), send = WebSocket.prototype.send;
      WebSocket.prototype.send = function (d) { note('> ' + d.slice(0, 400)); return send.call(this, d); };
      const S = WebSocket; window.WebSocket = class extends S { constructor(u) { super(u); note('open'); this.addEventListener('message', e => note('< ' + (typeof e.data === 'string' ? e.data.slice(0, 700) : 'picture ' + e.data.byteLength))); this.addEventListener('close', () => note('closed')); } };
      for (const k of ['pointerdown', 'touchstart', 'touchend', 'touchcancel']) addEventListener(k, e => note(k + ' ' + (e.target.id || e.target.tagName)), true);
    });
    if (init) await phone.addInitScript(init);
    await phone.goto(`http://${base}/browser`);
    return seen = phone;
  };
  t.shot = (phone, n) => phone.screenshot({ path: `${T}/${n}.png` });
  t.run = async body => {
    try { ok('server starts', await t.start()); await body(); } catch (e) { ok('run', false, e.stack); }
    await phones?.close(); t.stop(); site.kill(); await sleep(1500);
    console.log(`${pass} passed, ${fail} failed`);
    process.exit(fail ? 1 : 0);
  };
  return t;
}
