// The Mac's screen, seen and controlled from here (docs/screen.md).
(() => {
  const $ = id => document.getElementById(id);
  const root = $('screen'), view = $('view'), canvas = $('picture'), pointer = $('pointer');
  const ctx = canvas.getContext('2d', { alpha: false });
  const app = window.termulaaApp; // the Android app, when this is shown in it
  const TAP_SLOP = 10, HOLD_MS = 500, AGAIN_MS = 1000, AGAIN_PX = 50, DRAG_MS = 400, FILL = ' '.repeat(50), MOST = 3;
  const OPT = 1, CTRL = 2, CMD = 4, SHIFT = 8;
  const ARROW = 'data:image/svg+xml,' + encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="17" height="25"><path d="M1 1v19l4.5-4 3 7 3-1.300-3-6.700h6z" stroke="#fff"/></svg>');

  let coarse = matchMedia('(pointer: coarse)').matches;
  addEventListener('pointerdown', e => { if (e.pointerType !== 'mouse') coarse = true; }, true);

  let ws, on = false, name = 'this Mac', mac = { w: 0, h: 0 }, gen = -1, locked = false, found = null; // found: whether it was locked when this connected
  let scale = 1, x = 0, y = 0, fitted = true;
  let trackpad = localStorage.screenTrackpad === '1', at = { x: 0, y: 0 }, hot = { x: 1, y: 1 };
  const send = m => { if (ws?.readyState === 1) ws.send(JSON.stringify(m)); };
  const tellApp = m => app?.postMessage(JSON.stringify(m));

  // ---- getting in
  function card(title, text, button, act) {
    const c = $('card');
    c.hidden = !title; $('sign').hidden = true;
    c.children[0].textContent = title; c.children[1].textContent = text || '';
    $('again').hidden = !button; $('again').textContent = button || ''; $('again').onclick = act;
  }
  const called = s => { if (s) name = $('name').textContent = s; };
  const state = s => { $('state').textContent = s; };
  function ask(title = 'Sign in to ' + name, text = 'Your account on this Mac.') {
    card('');
    $('sign').hidden = false;
    $('sign').children[0].textContent = title; $('sign').children[1].textContent = text;
    $('keep').hidden = !saves;
    if (!coarse) ($('user').value ? $('pass') : $('user')).focus();
  }
  $('sign').onsubmit = e => {
    e.preventDefault();
    const user = $('user').value.trim(), pass = $('pass').value;
    $('pass').value = ''; document.activeElement?.blur();
    open(user, pass, saves && $('keep').firstChild.checked);
  };
  let saves = false, saved = false; // whether the app can keep the password, and has
  function start() {
    if (!saved) return ask();
    card('Sign in to ' + name, 'With your fingerprint.');
    tellApp({ t: 'password' });
  }
  if (app) {
    root.classList.add('inapp');
    app.onmessage = e => {
      const m = JSON.parse(e.data);
      if (m.t === 'app') { called(m.name); saves = m.saves; saved = m.saved; begin(); }
      if (m.t === 'password') m.password ? open(m.name, m.password) : ask();
      if (m.t === 'clip') paste(m.text);
    };
  }
  async function begin() {
    card('Opening', '');
    try {
      const r = await fetch('api/screen'), s = await r.json();
      if (!app) called(s.name);
      if (!$('user').value) $('user').value = s.user || '';
      if (!s.available) return off();
      start();
    } catch { away(); }
  }
  const off = () => card('Screen Sharing is off on this Mac', 'Turn it on there: System Settings, General, Sharing.', 'Try again', begin);
  const away = () => card(name + ' is not answering', 'It may be asleep or offline.', 'Try again', begin);

  // Only termulaa on that Mac can read what this makes of them.
  async function seal(to, account) {
    const bytes = s => Uint8Array.from(atob(s), c => c.charCodeAt(0)), text = b => btoa(String.fromCharCode(...new Uint8Array(b)));
    const ec = { name: 'ECDH', namedCurve: 'P-256' }, c = crypto.subtle;
    const mine = await c.generateKey(ec, false, ['deriveBits']);
    const shared = await c.deriveBits({ name: 'ECDH', public: await c.importKey('raw', bytes(to), ec, false, []) }, mine.privateKey, 256);
    const key = await c.importKey('raw', await c.digest('SHA-256', shared), 'AES-GCM', false, ['encrypt']);
    const nonce = crypto.getRandomValues(new Uint8Array(12));
    const sealed = await c.encrypt({ name: 'AES-GCM', iv: nonce }, key, new TextEncoder().encode(JSON.stringify(account)));
    return { key: text(await c.exportKey('raw', mine.publicKey)), nonce: text(nonce), sealed: text(sealed) };
  }

  function open(user, pass, keep) {
    card('Connecting to ' + name, 'This can take a few seconds.', 'Cancel', () => { ws.onclose = null; ws.close(); start(); });
    state('Connecting');
    const url = new URL('ws/screen', document.baseURI);
    url.protocol = url.protocol.replace('http', 'ws');
    const s = ws = new WebSocket(url);
    let said = away;
    s.binaryType = 'arraybuffer';
    s.onmessage = async e => {
      if (typeof e.data !== 'string') return arrived(e.data);
      const m = JSON.parse(e.data);
      switch (m.t) {
        case 'sign': {
          const sealed = await seal(m.key, { name: user, password: pass });
          if (!keep) pass = '';
          s.send(JSON.stringify({ t: 'sign', ...sealed }));
          break;
        }
        case 'refused':
          said = () => { saved = false; tellApp({ t: 'forget' }); ask('The Mac did not accept that', 'Check the name and password.'); };
          break;
        case 'off': said = off; break;
        case 'in':
          on = true; said = dropped; gen = -1; locked = false; found = null; fitted = true;
          card(''); state('Connected'); $('bar').hidden = false;
          if (keep) { saved = true; tellApp({ t: 'save', name: user, password: pass }); }
          pass = '';
          if (!coarse) view.focus();
          break;
        case 'size': sized(m); break;
        case 'cursor': cursor(m); break;
        case 'locked':
          locked = m.on; found ??= m.on;
          $('menu').querySelector('[data-do=lock]').hidden = locked;
          if (locked) home();
          if (root.classList.contains('typing')) keyboard(locked);
          break;
        case 'copied': copied(m.text); break;
        case 'note': note(m.text); break;
      }
    };
    s.onclose = () => {
      if (s !== ws) return;
      on = false; state('Not connected');
      keyboard(false); closeMenu();
      $('bar').hidden = true; canvas.hidden = pointer.hidden = true;
      said();
    };
  }
  // macOS locks it again by itself if it was locked before.
  const dropped = () => { state('Connection lost'); card('The connection dropped', (found || locked ? 'Your Mac is locked.' : 'Your Mac was unlocked when you connected, and still is.') + ' Everything on it is still open.', 'Connect again', begin); };
  function close() {
    if (ws) { ws.onclose = null; ws.close(); }
    if (app) tellApp({ t: 'close' });
    else if (history.length > 1) history.back();
    else location.href = document.baseURI;
  }
  for (const b of document.querySelectorAll('.close')) b.onclick = close;
  let noted;
  function note(text, ms = 2500) { $('note').textContent = text; $('note').hidden = false; clearTimeout(noted); noted = setTimeout(() => { $('note').hidden = true; }, ms); }

  // ---- the picture: parts of it, as JPEGs, drawn in the order they come
  let line = Promise.resolve();
  function sized(m) {
    line = line.then(() => {
      const old = gen >= 0 && mac.w === m.mw && mac.h === m.mh && canvas.width ? document.createElement('canvas') : null;
      if (old) { old.width = canvas.width; old.height = canvas.height; old.getContext('2d').drawImage(canvas, 0, 0); }
      const moved = mac.w !== m.mw || mac.h !== m.mh;
      canvas.width = m.w; canvas.height = m.h; gen = m.gen;
      if (old) ctx.drawImage(old, 0, 0, m.w, m.h);
      mac = { w: m.mw, h: m.mh };
      if (moved) home();
      canvas.hidden = false;
      if (fitted) fit(); else place();
    });
  }
  // Until something is tapped: the middle, or the lock screen's password box.
  const home = () => { at = { x: mac.w / 2, y: mac.h * (locked ? .9 : .5) }; };
  function arrived(data) {
    const d = new DataView(data), of = d.getUint8(0), n = d.getUint32(1), parts = [];
    for (let i = 5; i < data.byteLength;) {
      const size = d.getUint32(i + 4);
      parts.push({ x: d.getUint16(i), y: d.getUint16(i + 2), img: createImageBitmap(new Blob([new Uint8Array(data, i + 8, size)], { type: 'image/jpeg' })) });
      i += 8 + size;
    }
    line = line.then(async () => {
      for (const p of parts) { const img = await p.img; if (of === gen) ctx.drawImage(img, p.x, p.y); img.close(); }
    }).catch(() => {}).then(() => drawn(n));
  }
  // A page nobody sees asks for no more.
  let owed = 0;
  const drawn = n => { if (document.hidden) owed = n; else send({ t: 'drawn', n }); };
  document.addEventListener('visibilitychange', () => { if (!document.hidden && owed) { send({ t: 'drawn', n: owed }); owed = 0; } });

  function cursor(m) {
    const src = m.png ? 'data:image/png;base64,' + m.png : ARROW;
    pointer.src = src; hot = m.png ? { x: m.x, y: m.y } : { x: 1, y: 1 };
    view.style.cursor = m.png ? `url(${src}) ${m.x} ${m.y}, default` : 'default';
  }
  pointer.src = ARROW;

  // ---- where the picture is in the view
  const least = () => Math.min(view.clientWidth / mac.w, view.clientHeight / mac.h);
  function place() {
    if (!mac.w) return;
    const W = view.clientWidth, H = view.clientHeight, w = mac.w * scale, h = mac.h * scale;
    x = w <= W ? (W - w) / 2 : Math.min(0, Math.max(W - w, x));
    y = h <= H ? (H - h) / 2 : Math.min(0, Math.max(H - h, y));
    canvas.style.width = mac.w + 'px'; canvas.style.height = mac.h + 'px';
    canvas.style.transform = `translate(${x}px,${y}px) scale(${scale})`;
    pointer.hidden = !(trackpad && coarse && on);
    pointer.style.transform = `translate(${x + at.x * scale - hot.x}px,${y + at.y * scale - hot.y}px)`;
    $('fit').hidden = fitted;
    if (!showing) showing = setTimeout(show, 80);
  }
  // What the Mac's pictures are to be of, and how large, with some to spare.
  let showing = 0;
  function show() {
    showing = 0;
    const W = view.clientWidth / scale, H = view.clientHeight / scale, left = -x / scale - W / 5, top = -y / scale - H / 5;
    const r = { x: Math.max(0, left), y: Math.max(0, top) };
    send({ t: 'view', s: g?.two ? 0 : Math.min(1, scale * devicePixelRatio), ...r, w: Math.min(mac.w, left + W * 1.4) - r.x, h: Math.min(mac.h, top + H * 1.4) - r.y });
  }
  function fit() { fitted = true; scale = least(); place(); }
  function zoom(to, cx, cy, px = (cx - x) / scale, py = (cy - y) / scale) {
    scale = Math.min(Math.max(to, least()), MOST);
    fitted = scale <= least() * 1.01;
    x = cx - px * scale; y = cy - py * scale; place();
  }
  // Above a keyboard it is large enough to read, where the last tap was, and
  // afterwards as it was before.
  const READ = 1000;
  let before = null;
  new ResizeObserver(() => {
    if (!mac.w) return;
    const typing = root.classList.contains('typing');
    if (typing) {
      before ??= { scale, x, y, fitted };
      fitted = false;
      scale = Math.max(scale, Math.max(view.clientWidth, READ) / mac.w);
      return follow(.4);
    }
    if (before) { ({ scale, x, y, fitted } = before); before = null; }
    if (fitted) return fit();
    scale = Math.max(scale, least()); place();
  }).observe(view);
  const spot = (cx, cy) => {
    const r = view.getBoundingClientRect();
    return { x: Math.round(Math.min(mac.w - 1, Math.max(0, (cx - r.left - x) / scale))), y: Math.round(Math.min(mac.h - 1, Math.max(0, (cy - r.top - y) / scale))) };
  };
  // The view goes along so that the pointer stays in it.
  function follow(edge = .12) {
    const W = view.clientWidth, H = view.clientHeight, px = x + at.x * scale, py = y + at.y * scale;
    x += Math.max(0, W * edge - px) + Math.min(0, W * (1 - edge) - px);
    y += Math.max(0, H * edge - py) + Math.min(0, H * (1 - edge) - py);
    place();
  }

  // ---- fingers
  const buzz = () => navigator.vibrate?.(15);
  let g = null, last = { when: 0, x: 0, y: 0, at: null };
  function click(p, buttons = 1) { at = p; send({ t: 'tap', ...p, buttons, mods: mods() }); place(); }
  let wheel = null;
  function scroll(p, dx, dy) {
    if (!wheel) { wheel = { dx: 0, dy: 0 }; requestAnimationFrame(() => { const w = wheel; wheel = null; const m = { dx: Math.trunc(w.dx), dy: Math.trunc(w.dy) }; rest = { dx: w.dx - m.dx, dy: w.dy - m.dy }; send({ t: 'wheel', ...w.p, ...m }); }); wheel.dx += rest.dx; wheel.dy += rest.dy; }
    wheel.p = p; wheel.dx += dx; wheel.dy += dy;
  }
  let rest = { dx: 0, dy: 0 };
  const middle = t => { const r = view.getBoundingClientRect(); return { x: (t[0].clientX + t[1].clientX) / 2 - r.left, y: (t[0].clientY + t[1].clientY) / 2 - r.top, d: Math.hypot(t[0].clientX - t[1].clientX, t[0].clientY - t[1].clientY) || 1 }; };
  view.addEventListener('touchstart', e => {
    if (!on) return;
    e.preventDefault(); closeMenu();
    const t = e.touches;
    clearTimeout(g?.timer);
    if (t.length === 1) {
      const f = t[0], again = Date.now() - last.when < AGAIN_MS && Math.hypot(f.clientX - last.x, f.clientY - last.y) < AGAIN_PX;
      g = { one: true, x0: f.clientX, y0: f.clientY, x: f.clientX, y: f.clientY, when: Date.now(), again, drags: Date.now() - last.when < DRAG_MS && (again || trackpad) };
      g.timer = setTimeout(() => { if (g?.one && !g.moved) { g.done = true; buzz(); click(trackpad ? at : spot(g.x, g.y), 4); } }, HOLD_MS);
    } else if (t.length === 2 && !g?.drag && !g?.done) {
      const m = middle(t);
      g = { two: true, when: Date.now(), m0: m, m, s: scale, px: (m.x - x) / scale, py: (m.y - y) / scale, at: trackpad ? at : spot((t[0].clientX + t[1].clientX) / 2, (t[0].clientY + t[1].clientY) / 2) };
    } else if (g) g.done = true;
  }, { passive: false });
  view.addEventListener('touchmove', e => {
    if (!on) return;
    e.preventDefault();
    const t = e.touches;
    if (!g || g.done) return;
    if (g.two && t.length === 2) {
      const m = middle(t);
      if (!g.what) {
        if (Math.abs(m.d - g.m0.d) > 24) g.what = 'zoom';
        else if (Math.hypot(m.x - g.m0.x, m.y - g.m0.y) > TAP_SLOP) g.what = 'scroll';
      }
      if (g.what === 'zoom') zoom(g.s * m.d / g.m0.d, m.x, m.y, g.px, g.py);
      if (g.what === 'scroll') scroll(g.at, (g.m.x - m.x) / scale, (g.m.y - m.y) / scale);
      g.m = m;
    } else if (g.one) {
      const f = t[0];
      if (!g.moved) {
        if (Math.hypot(f.clientX - g.x0, f.clientY - g.y0) < TAP_SLOP) return;
        g.moved = true; clearTimeout(g.timer);
        if (g.drags) { g.drag = true; buzz(); at = trackpad ? at : last.at; send({ t: 'mouse', ...at, buttons: 1 }); }
      }
      const dx = f.clientX - g.x, dy = f.clientY - g.y;
      g.x = f.clientX; g.y = f.clientY;
      if (trackpad) {
        const quick = Math.min(2.5, 1 + Math.hypot(dx, dy) / 12);
        at = { x: Math.min(mac.w - 1, Math.max(0, at.x + dx * quick / scale)), y: Math.min(mac.h - 1, Math.max(0, at.y + dy * quick / scale)) };
        follow(); move();
      } else if (g.drag) { at = spot(f.clientX, f.clientY); move(); } else { x += dx; y += dy; place(); }
    }
  }, { passive: false });
  let moving = 0;
  function move() { moving ||= requestAnimationFrame(() => { moving = 0; send({ t: 'mouse', x: Math.round(at.x), y: Math.round(at.y), buttons: g?.drag ? 1 : 0 }); }); }
  const lift = () => { if (g?.drag) { g.drag = false; send({ t: 'mouse', x: Math.round(at.x), y: Math.round(at.y), buttons: 0 }); } };
  view.addEventListener('touchend', e => {
    if (!on) return;
    e.preventDefault();
    clearTimeout(g?.timer);
    const quick = g && Date.now() - g.when < HOLD_MS;
    if (g?.two && !g.what && !g.done && quick) { g.done = true; buzz(); click(g.at, 4); }
    if (e.touches.length) { lift(); if (g) g.done = true; return; }
    lift();
    if (g?.one && !g.moved && !g.done) {
      const p = trackpad ? { x: Math.round(at.x), y: Math.round(at.y) } : g.again ? last.at : spot(g.x0, g.y0);
      last = { when: Date.now(), x: g.x0, y: g.y0, at: p };
      click(p);
    }
    const two = g?.two;
    g = null;
    if (two) place();
  }, { passive: false });
  view.addEventListener('touchcancel', () => { clearTimeout(g?.timer); lift(); g = null; });

  // ---- a phone's keyboard, on a hidden box: what it does to the box is read
  // back as typing, since Android sends no key for most of it.
  let typed = $('typed'), box = FILL, low = 0, wide = innerWidth, closing;
  function keyboard(show) {
    if (show) low = root.classList.contains('typing') ? low : innerHeight;
    root.classList.toggle('typing', show);
    $('keys').hidden = !show;
    if (!show) { typed.blur(); hold(0, 0); reset(); return; }
    // On the lock screen what is typed is a password, which a keyboard must not learn.
    typed = $(locked ? 'secret' : 'typed'); reset();
    typed.focus({ preventScroll: true });
    typed.setSelectionRange(FILL.length, FILL.length);
  }
  function reset() { typed.value = box = FILL; }
  const key = k => { send({ t: 'key', press: k, mods: mods() }); used(); };
  function text(s) { if (mods()) for (const c of s) key(c); else send({ t: 'text', text: s }); }
  for (const input of [$('typed'), $('secret')]) {
    input.addEventListener('input', () => {
      const v = input.value;
      let same = 0;
      while (same < v.length && same < box.length && v[same] === box[same]) same++;
      for (let i = [...box.slice(same)].length; i > 0; i--) key('Backspace');
      if (v.length > same) text(v.slice(same));
      box = v;
      if (box.length < 10) { reset(); typed.setSelectionRange(FILL.length, FILL.length); }
    });
    input.addEventListener('keydown', e => {
      if (e.key.length > 1 && /^(Enter|Tab|Escape|Arrow|Home|End|Page|F\d)/.test(e.key)) { e.preventDefault(); key(e.key); reset(); }
      else if ((e.ctrlKey || e.metaKey || e.altKey) && e.key.length === 1) { e.preventDefault(); send({ t: 'key', press: e.key, mods: modsOf(e) }); }
    });
    input.addEventListener('blur', () => check());
  }
  // A phone can close its keyboard without a word: the page grows back.
  const check = () => { clearTimeout(closing); closing = setTimeout(() => { if (root.classList.contains('typing') && (innerHeight > low + 120 || document.activeElement !== typed)) keyboard(false); }, 250); };
  addEventListener('resize', () => { low = innerWidth === wide ? Math.min(low, innerHeight) : innerHeight; wide = innerWidth; check(); });

  // Cmd and the like: a tap holds one for the next key, a second tap keeps it.
  let next = 0, kept = 0;
  const mods = () => next | kept;
  function hold(n, k) {
    next = n; kept = k;
    for (const b of $('keys').querySelectorAll('[data-mod]')) {
      const m = +b.dataset.mod;
      b.classList.toggle('next', !!(next & m)); b.classList.toggle('locked', !!(kept & m));
      b.ariaPressed = String(!!(mods() & m));
    }
  }
  const used = () => { if (next) hold(0, kept); };
  for (const b of document.querySelectorAll('#keys button')) b.addEventListener('pointerdown', e => e.preventDefault());
  for (const b of document.querySelectorAll('[data-key]')) b.onclick = () => key(b.dataset.key);
  for (const b of document.querySelectorAll('[data-mod]')) {
    b.onclick = () => { const m = +b.dataset.mod; if (kept & m) hold(next, kept & ~m); else if (next & m) hold(next & ~m, kept | m); else hold(next | m, kept); };
  }
  $('type').onclick = () => { if (coarse) keyboard(true); else view.focus(); };
  $('hide').onclick = () => keyboard(false);
  $('fit').onclick = fit;

  // ---- the menu
  const closeMenu = () => { $('menu').hidden = true; $('more').ariaExpanded = 'false'; };
  $('more').onclick = () => { const opened = $('menu').hidden; $('menu').hidden = !opened; $('more').ariaExpanded = String(opened); };
  function setTrackpad(to) {
    trackpad = to; localStorage.screenTrackpad = to ? '1' : '0';
    const b = $('menu').querySelector('[data-do=trackpad]');
    b.ariaChecked = String(to); b.lastChild.textContent = to ? 'On' : 'Off';
    if (to && mac.w) { at = spot(innerWidth / 2, innerHeight / 2); follow(); } else place();
  }
  setTrackpad(trackpad);
  const paste = s => { if (s) send({ t: 'paste', text: s }); else note('Nothing to paste'); };
  async function copied(s) {
    if (!s) return note('Nothing copied');
    if (app) tellApp({ t: 'copy', text: s });
    else try { await navigator.clipboard.writeText(s); } catch { return note('This browser did not allow it'); }
    note('Copied');
  }
  const acts = {
    trackpad() { setTrackpad(!trackpad); if (trackpad) note('Tap with two fingers to right-click, move two to scroll. Tap, then press and move to drag.', 7000); },
    actual: () => zoom(1, view.clientWidth / 2, view.clientHeight / 2, at.x, at.y),
    async paste() {
      if (app) return tellApp({ t: 'clip' });
      try { paste(await navigator.clipboard.readText()); } catch { note('This browser did not allow it'); }
    },
    copy: () => send({ t: 'copy' }),
    lock: () => send({ t: 'lock' }),
  };
  root.addEventListener('click', e => { const what = e.target.closest('[data-do]')?.dataset.do; if (what) { closeMenu(); acts[what](); } });
  if (!coarse) for (const [what, says] of [['paste', 'Paste to the Mac'], ['copy', 'Copy from the Mac']]) $('menu').querySelector(`[data-do=${what}]`).textContent = says;

  // ---- a desk's mouse and keys
  const modsOf = e => (e.altKey ? OPT : 0) | (e.ctrlKey ? CTRL : 0) | (e.metaKey ? CMD : 0) | (e.shiftKey ? SHIFT : 0);
  let down = 0;
  const mouse = e => { at = spot(e.clientX, e.clientY); send({ t: 'mouse', ...at, buttons: down }); };
  const bit = e => [1, 2, 4][e.button] || 0;
  view.addEventListener('mousedown', e => { if (!on || e.target.closest('button')) return; e.preventDefault(); closeMenu(); view.focus(); down |= bit(e); mouse(e); });
  addEventListener('mousemove', e => { if (on && (down || view.contains(e.target))) mouse(e); });
  addEventListener('mouseup', e => { if (down) { down &= ~bit(e); mouse(e); } });
  view.addEventListener('contextmenu', e => e.preventDefault());
  view.addEventListener('wheel', e => {
    if (!on) return;
    e.preventDefault();
    const r = view.getBoundingClientRect();
    if (e.ctrlKey) zoom(scale * Math.exp(-e.deltaY / 100), e.clientX - r.left, e.clientY - r.top);
    else scroll(spot(e.clientX, e.clientY), e.deltaX / scale, e.deltaY / scale);
  }, { passive: false });
  view.addEventListener('keydown', e => {
    if (!on || e.target !== view) return;
    e.preventDefault();
    if (e.key.length > 1) send({ t: 'key', press: e.key, mods: modsOf(e) });
    else if (e.ctrlKey || e.metaKey) send({ t: 'key', press: e.altKey && e.code.startsWith('Key') ? e.code[3].toLowerCase() : e.key, mods: modsOf(e) });
    else send({ t: 'text', text: e.key });
  });

  if (app) { card('Opening', ''); tellApp({ t: 'app' }); } else begin();
})();
