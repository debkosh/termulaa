// An extension that reloads the front tab as Chrome starts leaves an agent's first
// page alone. In Playwright's Chromium: Chrome itself takes no extension this way.
import fs from 'fs';
import path from 'path';
import { fileURLToPath } from 'url';
import { chromium, setup } from './common.mjs';

const here = path.dirname(fileURLToPath(import.meta.url)), dir = path.resolve(here, '../../../.tmp/browser-e2e'), program = dir + '/chromium.sh';
fs.mkdirSync(dir, { recursive: true });
fs.writeFileSync(program, `#!/bin/sh\nexec '${chromium.executablePath()}' "$@" --load-extension='${here}/reloader'\n`, { mode: 0o755 });
process.env.TERMULAA_BROWSER = program;
const t = await setup('startup', 17397, 18103), { ok, sleep, agent } = t;
await t.run(async () => {
  // onStartup is for a profile that has been used before.
  for (const start of ['first', 'second', 'third']) {
    const a = await agent('aaa', 'assets'), page = await a.contexts()[0].newPage();
    let loads = 0; page.on('load', () => loads++);
    const went = await page.goto('http://localhost:18103/login').then(() => '', e => e.message.split('\n')[0]);
    await sleep(2000);
    ok(`its ${start} start: the page loads, once`, !went && loads === 1, `${went} loaded ${loads} times`);
    ok('and the agent sees only its own tab', a.contexts()[0].pages().length === 1);
    await a.close();
    if (start !== 'third') { t.stop(); await sleep(2500); ok('restarts', await t.start()); }
  }
});
