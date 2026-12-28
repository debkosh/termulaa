// A command that asks for a password, from the agent's side and the person's phone
// (docs/run.md), and then a search for the password in all that was kept.
import { createRequire } from 'module';
import { spawn, execFileSync } from 'child_process';
import { fileURLToPath } from 'url';
import path from 'path';
import fs from 'fs';

const { chromium } = createRequire(import.meta.url)('playwright');
const here = path.dirname(fileURLToPath(import.meta.url)), T = path.resolve(here, '../../../.tmp/run-e2e'), H = T + '/home', PORT = 17398;
const MARK = 'Marker-' + Math.random().toString(36).slice(2), WRONG = 'Wrong-' + MARK;
fs.rmSync(T, { recursive: true, force: true });
fs.mkdirSync(H + '/.termulaa', { recursive: true });
fs.writeFileSync(H + '/.termulaa/config.json', JSON.stringify({ port: PORT }));
const env = { ...process.env, HOME: H, CLAUDE_CODE_SESSION_ID: '', CLAUDE_PROJECT_DIR: '', TMUX_PANE: '', KEYKOSH_ROOT: '' };
const root = path.resolve(here, '../../..'), tag = fs.readFileSync(root + '/VERSION', 'utf8').trim();
execFileSync(root + '/build/build.sh', ['termulaa'], { stdio: 'ignore' });
const prog = `${root}/dist/${process.platform}/termulaa-${process.arch === 'x64' ? 'amd64' : process.arch}-v${tag}`;

let pass = 0, fail = 0;
const ok = (n, v, x = '') => { v ? pass++ : fail++; console.log(v ? 'PASS' : 'FAIL', n, v ? '' : x); };
const sleep = ms => new Promise(r => setTimeout(r, ms));
const until = async (f, ms = 8000) => { const e = Date.now() + ms; while (Date.now() < e) { try { const v = await f(); if (v) return v; } catch {} await sleep(50); } return false; };
const log = fs.openSync(T + '/server.log', 'w');
const server = spawn(prog, ['-port', String(PORT)], { env, stdio: ['ignore', log, log] });
const kept = [];
function agent(command, why = 'To seal the new sign-in keys, so the move can go on.') {
  const p = spawn(prog, ['run', command, why], { env, cwd: T }), a = { p, out: '', err: '' };
  p.stdout.on('data', d => a.out += d); p.stderr.on('data', d => a.err += d);
  a.end = new Promise(r => p.on('close', c => r(a.code = c)));
  a.page = () => until(() => a.err.match(/http:\/\/127\S+/)?.[0]);
  kept.push(a);
  return a;
}
const phones = await chromium.launch();
async function open(a) {
  const page = await (await phones.newContext({ viewport: { width: 390, height: 780 }, deviceScaleFactor: 2, hasTouch: true, isMobile: true })).newPage();
  page.setDefaultTimeout(6000);
  page.on('pageerror', e => ok('page error', false, e.message));
  await page.addInitScript(() => { const send = WebSocket.prototype.send; WebSocket.prototype.send = function (d) { window.sock = this; return send.call(this, d); }; });
  await page.goto(await a.page());
  return page;
}
const secret = p => p.waitForSelector('#line[type=password]:visible'), note = p => p.textContent('#note'), shot = (p, n) => p.screenshot({ path: `${T}/${n}.png` });
const ended = p => p.waitForFunction(() => /Done|error/.test(document.getElementById('note').textContent));

const parts = {
  async right() {
    const a = agent(`printf 'Before the password\\n'; read -s -p 'Passphrase: ' p; echo; echo "it was $p"; echo sealed; exit 3`), p = await open(a);
    ok('it shows who, why and the command', (await p.textContent('header')).includes('To seal') && (await p.textContent('#command')).includes('Passphrase'));
    await sleep(500); ok('and has run nothing', !(await p.textContent('.xterm-rows')).includes('Before'));
    await shot(p, '1-asked'); await p.tap('#start');
    await secret(p); await sleep(200); await shot(p, '2-password');
    await p.fill('#line', MARK); await p.tap('#type button'); await ended(p); await sleep(200); await shot(p, '3-ended');
    await a.end;
    ok('the agent gets the exit code', a.code === 3, a.code);
    ok('and only what came after', a.out.includes('sealed') && !a.out.includes('Before'), a.out);
    ok('without the password, though the command printed it', !a.out.includes(MARK) && a.out.includes('it was ••••••'), a.out);
  },
  async early() {
    const a = agent(`echo starting; sleep 2; read -s -p 'Password: ' p; echo; [ "$p" = '${MARK.slice(0, 7)}'* ] ; echo "length \${#p}"`), p = await open(a);
    await p.tap('#start'); await until(() => p.evaluate(() => window.sock || document.querySelector('.xterm-rows').textContent.includes('starting')));
    ok('no password field before the command asks', !await p.isVisible('#line'));
    await p.evaluate(() => { const W = WebSocket; const s = new W(new URL('ws/run/' + location.pathname.split('/').pop(), document.baseURI).href.replace(/^http/, 'ws')); window.early = []; s.onmessage = e => { if (typeof e.data === 'string') early.push(e.data); }; return new Promise(r => s.onopen = () => { window.s2 = s; r(); }); });
    await p.evaluate(m => s2.send(JSON.stringify({ type: 'line', text: m, hidden: true })), MARK);
    ok('one sent early is refused', await until(() => p.evaluate(() => early.some(m => m.includes('refused'))), 1500));
    await secret(p); await p.fill('#line', MARK); await p.tap('#type button'); await a.end;
    ok('and works once asked for', a.out.includes('length ' + MARK.length), a.out);
    await p.evaluate(m => s2.readyState === 1 && s2.send(JSON.stringify({ type: 'line', text: m, hidden: true })), MARK);
  },
  async wrong() {
    const a = agent(`for i in 1 2 3; do read -s -p 'Password: ' p; echo; case "$p" in Wrong*) echo Sorry, try again.;; *) echo in; exit 0;; esac; done`), p = await open(a);
    await p.tap('#start'); await secret(p); await p.fill('#line', WRONG); await p.tap('#type button');
    await p.waitForFunction(() => document.querySelector('.xterm-rows').textContent.includes('Sorry'));
    ok('a wrong one is asked for again, in an empty field', await p.inputValue('#line') === '');
    await sleep(300); await p.fill('#line', MARK); await p.tap('#type button'); await a.end;
    ok('the agent sees only the last try', a.code === 0 && a.out.trim() === 'in', a.out);
  },
  async answer() {
    const a = agent(`read -p 'Go on? ' y; echo "said $y"`), p = await open(a);
    await p.tap('#start'); await p.tap('#answer');
    ok('a plain question gets a plain field', await p.evaluate(() => document.getElementById('line').type) === 'text');
    await p.fill('#line', 'yes'); await p.tap('#type button'); await a.end;
    ok('and its answer', a.out.includes('said yes'), a.out);
  },
  async no() {
    const a = agent('touch ran'), p = await open(a);
    await p.tap('#stop'); await a.end;
    ok('Not now: the agent is told, and nothing ran', a.code === 255 && a.err.includes('not now') && !fs.existsSync(T + '/ran'), a.err);
  },
  async gone() {
    const a = agent('touch ran2'), p = await open(a);
    a.p.kill('SIGINT'); await a.end; await sleep(300);
    await p.tap('#start'); await sleep(500);
    ok('an agent that stopped waiting has nothing run', !fs.existsSync(T + '/ran2') && (await note(p)).includes('stopped waiting'), await note(p));
    const b = agent(`read -s -p 'Password: ' p; touch ran3`), q = await open(b);
    await q.tap('#start'); await secret(q); b.p.kill('SIGINT'); await b.end;
    ok('and one that stops midway ends its command', await until(async () => /error|Done/.test(await note(q))) && !fs.existsSync(T + '/ran3'), await note(q));
  },
};
try {
  ok('server starts', await until(async () => (await fetch(`http://127.0.0.1:${PORT}/health`)).ok, 20000));
  await Promise.all(Object.entries(parts).map(([n, f]) => f().catch(e => ok(n, false, e.stack))));
  await sleep(300);
  const tabs = await (await fetch(`http://127.0.0.1:${PORT}/api/tabs`)).json();
  ok('no terminal is left in the list', !tabs?.length, JSON.stringify(tabs));
} catch (e) { ok('run', false, e.stack); }
await phones.close(); server.kill('SIGINT'); await sleep(1500);
const holds = [];
(function look(d) { for (const f of fs.readdirSync(d, { withFileTypes: true })) { const p = d + '/' + f.name; f.isDirectory() ? look(p) : f.isFile() && fs.readFileSync(p).includes(MARK) && holds.push(p); } })(T);
ok('the password is in no file termulaa wrote, its log too', !holds.length, holds.join(' '));
ok('nor in what any agent was given', !kept.some(a => (a.out + a.err).includes(MARK)));
console.log(`${pass} passed, ${fail} failed`);
process.exit(fail ? 1 : 0);
