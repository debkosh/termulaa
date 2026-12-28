(() => {
  const $ = id => document.getElementById(id), id = location.pathname.split('/').pop();
  const term = new Terminal({ theme: TERMINAL_THEMES.dark, fontSize: 14, disableStdin: true, cursorBlink: false, scrollback: 5000 });
  const fit = new FitAddon.FitAddon();
  term.loadAddon(fit); term.open($('terminal'));
  const refit = () => { try { fit.fit(); } catch {} };
  new ResizeObserver(refit).observe($('terminal'));
  let ws = null, how = '', over = false, answering = false, state = '', sent = 0;
  const note = text => { $('note').textContent = text; };
  const post = (what, body) => fetch(`api/run/${id}/${what}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body || {}) });

  // What could make the command read as another: characters that are not seen, or
  // that turn the text around.
  const plain = s => s.replace(/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/gu, c => c === '\n' ? c : `\\u{${c.codePointAt(0).toString(16)}}`);

  // A command too long for the screen is read to its end before it can be run.
  const head = document.querySelector('header'), unread = () => state === 'asked' && head.scrollTop + head.clientHeight < head.scrollHeight - 4;
  let read = false;
  const look = () => { read = read || (state === 'asked' && !unread()); $('start').textContent = read ? 'Run it' : 'Show the rest'; };
  head.onscroll = look;
  new ResizeObserver(look).observe(head);

  function show(now, code) {
    state = now;
    over = !['asked', 'running'].includes(state);
    $('start').hidden = state !== 'asked';
    $('terminal').style.visibility = state === 'running' || state === 'ended' ? '' : 'hidden';
    $('stop').hidden = over;
    $('stop').textContent = state === 'asked' ? 'Not now' : 'Stop';
    if (over || state === 'asked') { $('type').hidden = $('answer').hidden = true; $('line').value = ''; }
    note({ asked: 'Nothing has run yet.', running: 'Running…', declined: 'Not run. The session was told.', gone: 'The session stopped waiting.',
      ended: code ? `It ended with an error (code ${code}). The session was told.` : 'Done. The session carries on.' }[state]);
  }

  // A password goes in a password field, so that no keyboard learns it, and only
  // while the command hides what is typed.
  function field() {
    if (over) return;
    const secret = how !== 'shown', open = how === 'hidden' || answering;
    $('type').hidden = !open; $('answer').hidden = open;
    const type = secret ? 'password' : 'text';
    if ($('line').type !== type) { $('line').value = ''; $('line').type = type; }
    document.querySelector('label').textContent = how === 'hidden' ? 'Your password' : secret ? 'Your answer or password' : 'Your answer (it will show on the screen)';
    note(open && secret ? 'This is not given to the session.' : 'Running…');
    if (open) $('line').focus();
  }

  function connect() {
    ws = new WebSocket(new URL(`ws/run/${id}`, document.baseURI).href.replace(/^http/, 'ws'));
    ws.binaryType = 'arraybuffer';
    ws.onmessage = e => {
      if (typeof e.data !== 'string') { sent = 0; return term.write(new TextDecoder().decode(e.data).replace(/\n/g, '\r\n')); }
      const m = JSON.parse(e.data);
      if (m.type === 'scrollback') { term.reset(); term.write(Uint8Array.from(atob(m.data), c => c.charCodeAt(0))); }
      if (m.type === 'typing') { sent = 0; how = m.how; answering = false; field(); }
      if (m.type === 'refused') { field(); note('It stopped asking just then. Nothing was sent.'); }
      if (m.type === 'exit') show('ended', m.code);
    };
    ws.onclose = () => { if (!over) { $('type').hidden = true; note('Reconnecting…'); setTimeout(load, 1000); } };
  }

  async function load() {
    const res = await fetch(`api/run/${id}`).catch(() => null);
    if (!res || res.status >= 500) return setTimeout(load, 2000);
    if (!res.ok) { over = true; $('who').textContent = 'This is over'; return note(''); }
    const r = await res.json();
    $('who').textContent = `${r.name} needs you to run this`;
    $('why').textContent = r.why; $('command').textContent = plain(r.command); $('folder').textContent = 'In ' + r.folder;
    show(r.state, r.code); refit(); look();
    if (r.state === 'running') connect();
  }

  $('start').onclick = async () => {
    if (!read) return head.scrollBy({ top: head.clientHeight * 0.8 });
    $('start').disabled = true;
    const res = await post('start', { cols: term.cols, rows: term.rows }).catch(() => null);
    $('start').disabled = false;
    if (!res || !res.ok) return note('It did not start. ' + (res ? await res.text() : ''));
    load();
  };
  $('stop').onclick = async () => { await post('stop'); if (!ws) load(); };
  $('answer').onclick = () => { answering = true; field(); };
  $('type').onsubmit = e => {
    e.preventDefault();
    // Until the command has taken one, a second tap would be another try.
    if (!ws || ws.readyState !== 1 || Date.now() - sent < 3000) return;
    sent = Date.now();
    ws.send(JSON.stringify({ type: 'line', text: $('line').value, hidden: $('line').type === 'password' }));
    $('line').value = ''; answering = false;
    if (how !== 'hidden') field(); else note('Sent.');
  };
  setInterval(() => { if (ws && ws.readyState === 1) ws.send('{"type":"ping"}'); }, 20000);
  load();
})();
