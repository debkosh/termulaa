// A command that asks for a password, from the agent's side and the person's phone
// through a server (docs/run.md), and then a search for the password in all that
// was kept. Needs Go and Playwright where node finds it (NODE_PATH).
import { createRequire } from 'module';
import { spawn, execFileSync } from 'child_process';
import { createHash } from 'crypto';
import { fileURLToPath } from 'url';
import path from 'path';
import fs from 'fs';

const { chromium } = createRequire(import.meta.url)('playwright');
const here = path.dirname(fileURLToPath(import.meta.url)), T = path.resolve(here, '../../../.tmp/run-e2e'), H = T + '/home', PORT = 17398, RELAY = 17397, SITE = `http://127.0.0.1:${RELAY}`;
const MARK = 'Marker-' + Math.random().toString(36).slice(2), WRONG = 'Wrong-' + MARK;
fs.rmSync(T, { recursive: true, force: true });
fs.mkdirSync(H + '/.termulaa', { recursive: true });
fs.writeFileSync(H + '/.termulaa/config.json', JSON.stringify({ port: PORT }));
const env = { ...process.env, HOME: H, CLAUDE_CODE_SESSION_ID: '', CLAUDE_PROJECT_DIR: '', TMUX_PANE: '', KEYKOSH_ROOT: '' };
const root = path.resolve(here, '../../..'), tag = fs.readFileSync(root + '/VERSION', 'utf8').trim();
const arch = process.arch === 'x64' ? 'amd64' : process.arch, build = what => execFileSync(root + '/build/build.sh', [what], { stdio: 'ignore' });
build('relay'); // first: each build empties dist/
const relay = T + '/relay-server';
fs.copyFileSync(`${root}/dist/${process.platform}/termulaa-relay-${arch}-v${tag}`, relay);
build('termulaa');
const prog = `${root}/dist/${process.platform}/termulaa-${arch}-v${tag}`;

let pass = 0, fail = 0;
const ok = (n, v, x = '') => { v ? pass++ : fail++; console.log(v ? 'PASS' : 'FAIL', n, v ? '' : x); };
const sleep = ms => new Promise(r => setTimeout(r, ms));
const until = async (f, ms = 8000) => { const e = Date.now() + ms; while (Date.now() < e) { try { const v = await f(); if (v) return v; } catch {} await sleep(50); } return false; };
const log = fs.openSync(T + '/server.log', 'w');
const PASS = 'site-' + Math.random().toString(36).slice(2);
execFileSync(relay, ['user', '--data', T + '/relay', 'add', 'admin'], { input: PASS + '\n', env, stdio: ['pipe', 'ignore', 'inherit'] });
const servers = [spawn(relay, ['serve', '--data', T + '/relay', '--addr', `127.0.0.1:${RELAY}`], { env, stdio: ['ignore', log, log] }), spawn(prog, ['-port', String(PORT)], { env, stdio: ['ignore', log, log] })];
const local = (at, body) => fetch(`http://127.0.0.1:${PORT}/api/run${at}`, { method: 'POST', body: JSON.stringify(body || {}) });
const kept = [];
let cookies = [], machine = '';
function agent(command, more = {}, why = 'To seal the new sign-in keys, so the move can go on.') {
  const p = spawn(prog, ['run', command, why], { env: { ...env, ...more }, cwd: T }), a = { p, out: '', err: '' };
  p.stdout.on('data', d => a.out += d); p.stderr.on('data', d => a.err += d);
  a.end = new Promise(r => p.on('close', c => r(a.code = c)));
  a.page = () => until(() => a.err.match(/http:\/\/127\S+/)?.[0]);
  kept.push(a);
  return a;
}
const phones = await chromium.launch();
async function open(a) {
  const ctx = await phones.newContext({ viewport: { width: 390, height: 780 }, deviceScaleFactor: 2, hasTouch: true, isMobile: true });
  await ctx.addCookies(cookies);
  const page = await ctx.newPage();
  page.setDefaultTimeout(6000);
  page.on('pageerror', e => ok('page error', false, e.message));
  await page.addInitScript(() => { const send = WebSocket.prototype.send; WebSocket.prototype.send = function (d) { window.sock = this; return send.call(this, d); }; });
  await page.goto(`${SITE}/rc/t/${machine}/run/${(await a.page()).split('/').pop()}`);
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
    const again = await local(`/${a.err.match(/run\/(\S+)/)[1]}/wait`), text = await again.text();
    ok('and nobody can ask for it again', again.status === 409 && !text.includes(Buffer.from(MARK).toString('base64').slice(0, 12)) && !text.includes('output'), text);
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
  async keys() {
    // One that reads each key itself, and prints it.
    const a = agent(`python3 -c "
import sys,tty,termios
print('Secret? ',end='',flush=True)
old=termios.tcgetattr(0); tty.setraw(0); s=''
while True:
    c=sys.stdin.read(1)
    if c in '\\r\\n': break
    s+=c
termios.tcsetattr(0,termios.TCSANOW,old); print('got',s)"`), p = await open(a);
    while (await p.textContent('#start') !== 'Run it') await p.tap('#start');
    await p.tap('#start'); await p.waitForFunction(() => document.querySelector('.xterm-rows').textContent.includes('Secret')); await sleep(300); await p.tap('#answer');
    ok('one that reads keys gets a password field too', await p.evaluate(() => document.getElementById('line').type) === 'password');
    await p.fill('#line', MARK); await p.tap('#type button'); await a.end;
    ok('and what was typed is masked', a.out.includes('got ••••••') && !a.out.includes(MARK), a.out + a.err);
  },
  async twice() {
    const a = agent(`read -s -p 'Password: ' p; sleep 1; read -s -p 'Again: ' q; echo; echo "second \${#q}"`), p = await open(a);
    await p.tap('#start'); await secret(p); await p.fill('#line', MARK);
    await p.evaluate(() => { const b = document.querySelector('#type button'); b.click(); b.click(); });
    await p.waitForFunction(() => document.querySelector('.xterm-rows').textContent.includes('Again')); await sleep(300);
    ok('a double tap on Send sends one line', a.code === undefined, a.out);
    await p.fill('#line', MARK); await p.tap('#type button'); await a.end;
    ok('and the next prompt has its own', a.out.includes('second ' + MARK.length), a.out);
  },
  async long() {
    const a = agent(Array.from({ length: 40 }, (_, i) => `true step ${i}`).join('\n') + '\necho \u202eend >ran4'), p = await open(a);
    ok('a long command cannot be run before its end is seen', await p.textContent('#start') === 'Show the rest');
    await shot(p, '4-long'); await p.tap('#start'); await sleep(200);
    ok('nor by the first tap', !fs.existsSync(T + '/ran4'));
    for (let i = 0; i < 20 && await p.textContent('#start') !== 'Run it'; i++) { await p.tap('#start'); await sleep(50); }
    ok('and then it can', await p.textContent('#start') === 'Run it');
    ok('text that would turn around is spelled out', (await p.textContent('#command')).includes('\\u{202e}end'));
    await p.tap('#stop'); await a.end;
  },
  async unwaited() {
    const { id } = await (await local('', { name: 'x', command: 'touch ran5', folder: T })).json();
    const r = await local(`/${id}/start`, {}); await sleep(300);
    ok('one that nobody waits for does not start', !r.ok && !fs.existsSync(T + '/ran5'), r.status);
  },
  async env() {
    const a = agent('echo "has $ONLY_THE_AGENT in $PWD"', { ONLY_THE_AGENT: 'it' }), p = await open(a);
    await p.tap('#start'); await a.end;
    ok("it has the agent's environment and folder", a.out.includes('has it in ') && a.out.includes('.tmp/run-e2e'), a.out);
  },
  async keykosh() {
    let bin; try { bin = execFileSync('/bin/sh', ['-c', 'command -v keykosh']).toString().trim(); } catch { return console.log('SKIP keykosh is not here'); }
    const K = T + '/kosh', e = { ...env, KEYKOSH_ROOT: '' };
    execFileSync(bin, ['--no-shell', 'init', K], { env: e, input: `${MARK}\n${MARK}\n`, stdio: ['pipe', 'ignore', 'inherit'] });
    fs.mkdirSync(K + '/demo'); fs.writeFileSync(K + '/demo/x.env', 'A=1\n');
    execFileSync(bin, ['-C', K, 'seal'], { env: e, stdio: 'ignore' }); fs.rmSync(K + '/demo/x.env');
    const a = agent('keykosh unlock', { KEYKOSH_ROOT: K }), p = await open(a);
    await p.tap('#start'); await secret(p); await p.fill('#line', MARK); await p.tap('#type button'); await a.end;
    ok('keykosh unlocks a scratch kosh', a.code === 0 && fs.readFileSync(K + '/demo/x.env', 'utf8') === 'A=1\n', a.code + a.out + a.err);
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
  await until(async () => (await fetch(SITE + '/api/session')).ok, 20000);
  const json = { 'Content-Type': 'application/json' };
  const login = await fetch(SITE + '/api/auth/login', { method: 'POST', headers: json, body: JSON.stringify({ username: 'admin', password: PASS }) });
  cookies = login.headers.getSetCookie().map(c => { const [name, ...v] = c.split(';')[0].split('='); return { name, value: v.join('='), url: SITE }; });
  const Cookie = cookies.map(c => `${c.name}=${c.value}`).join('; ');
  const { token } = await (await fetch(SITE + '/rc/api/tokens', { method: 'POST', headers: { ...json, Cookie }, body: JSON.stringify({ label: 'scratch', ttl: 1 }) })).json();
  machine = createHash('sha256').update(token).digest('hex');
  servers.push(spawn(prog, ['-rc', '-rc-server', SITE, '-rc-token', token, '-rc-target', `127.0.0.1:${PORT}`, '-rc-label', 'scratch', '-rc-tunnels', '2'], { env, stdio: ['ignore', log, log] }));
  ok('the machine is on the scratch server', await until(async () => (await fetch(`${SITE}/rc/t/${machine}/api/tabs`, { headers: { Cookie } })).ok, 15000));
  await Promise.all(Object.entries(parts).map(([n, f]) => f().catch(e => ok(n, false, e.stack))));
  await sleep(300);
  const tabs = await (await fetch(`http://127.0.0.1:${PORT}/api/tabs`)).json();
  ok('no terminal is left in the list', !tabs?.length, JSON.stringify(tabs));
} catch (e) { ok('run', false, e.stack); }
await phones.close(); servers.reverse().forEach(p => p.kill('SIGINT')); await sleep(1500);
const holds = [];
(function look(d) { for (const f of fs.readdirSync(d, { withFileTypes: true })) { const p = d + '/' + f.name; f.isDirectory() ? look(p) : f.isFile() && fs.readFileSync(p).includes(MARK) && holds.push(p); } })(T);
ok('the password is in no file termulaa or the server wrote, logs too', !holds.length, holds.join(' '));
ok('nor in what any agent was given', !kept.some(a => (a.out + a.err).includes(MARK)));
console.log(`${pass} passed, ${fail} failed`);
process.exit(fail ? 1 : 0);
