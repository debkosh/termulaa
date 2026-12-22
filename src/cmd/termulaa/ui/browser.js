// The browser agents use, seen and controlled from here (docs/browser.md).
(() => {
  const $ = id => document.getElementById(id);
  const view = $('view'), canvas = $('page'), root = $('browser');
  let typed = $('typed');
  const ctx = canvas.getContext('2d', { alpha: false });
  const key = localStorage.browserKey ||= Array.from(crypto.getRandomValues(new Uint8Array(16)), b => b.toString(16).padStart(2, '0')).join('');
  const TAP_SLOP = 10, HOLD_MS = 500, FILL = ' '.repeat(50);

  // A phone whose screen also takes a pen may not call itself coarse: a touch says so.
  let coarse = matchMedia('(pointer: coarse)').matches;
  addEventListener('pointerdown', e => { if (!coarse && e.pointerType !== 'mouse') { coarse = true; if (fitted && page.w) fit(); } }, true);

  let ws, retry = 0, tabs = [], tab = '', want = location.hash.slice(1), page = { w: 0, h: 0 };
  let scale = 1, x = 0, y = 0, fitted = true, wasMine = false, box = FILL, chosen = false;

  const now = () => tabs.find(t => t.id === tab);
  const mine = () => now()?.held === 'you';
  const send = m => { if (/^(tap|key|text|take|pick)$/.test(m.t)) hidden = false; if (ws?.readyState === 1) ws.send(JSON.stringify(m)); };
  const site = u => { try { return new URL(u).host || u; } catch { return u; } };

  function connect() {
    if (ws && ws.readyState < 2) return;
    const base = new URL('ws/browser/view?as=' + key, document.baseURI);
    base.protocol = base.protocol.replace('http', 'ws');
    ws = new WebSocket(base);
    ws.binaryType = 'arraybuffer';
    ws.onopen = () => { retry = 0; tab = ''; };
    ws.onmessage = e => typeof e.data === 'string' ? hear(JSON.parse(e.data)) : draw(e.data);
    ws.onclose = () => { note('Connecting…'); setTimeout(connect, Math.min(500 * 2 ** retry++, 10000)); };
  }
  document.addEventListener('visibilitychange', () => { if (!document.hidden) { retry = 0; connect(); } });

  function hear(m) {
    switch (m.t) {
      case 'tabs': {
        tabs = m.tabs;
        if (m.tab !== tab) { tab = m.tab; page = { w: 0, h: 0 }; canvas.hidden = true; closeAll(); }
        // A sign-in's own window is followed, and left when it closes.
        const asked = tabs.find(t => t.ask), popup = mine() && tabs.at(-1);
        // What you were on; else what is asked; else the newest.
        if (!now()) pick((tabs.find(t => t.id === want) || tabs.find(t => t.held === 'you') || asked || tabs.at(-1))?.id);
        else if (asked && !chosen && !now().ask && !mine()) pick(asked.id);
        else if (popup && popup.id !== tab && popup.id !== seen && popup.held === 'you') pick(popup.id);
        seen = tabs.at(-1)?.id;
        show();
        break;
      }
      case 'size': page = m; canvas.hidden = false; fitted ? fit() : place(); show(); break;
      case 'focus': focused(m); break;
      case 'aim': if (coarse) aim(m.x, m.y); break;
      case 'list': choices(m); break;
      case 'dialog': dialog(m); break;
    }
  }
  let seen = '';
  const pick = id => { if (id) { want = id; send({ t: 'tab', id }); } };

  async function draw(data) {
    const n = new DataView(data).getInt32(0);
    try {
      const img = await createImageBitmap(new Blob([new Uint8Array(data, 4)], { type: 'image/jpeg' }));
      if (canvas.width !== img.width || canvas.height !== img.height) { canvas.width = img.width; canvas.height = img.height; place(); }
      ctx.drawImage(img, 0, 0);
      img.close();
    } finally { send({ t: 'drawn', n }); }
  }

  // ---- what is on screen
  const inProfile = t => t.profile === 'shared' ? '' : ' · ' + t.profile + ' profile';
  const note = s => { $('note').textContent = s; };
  function show() {
    const t = now(), held = mine();
    root.classList.toggle('held', held);
    $('which').hidden = !t;
    $('empty').hidden = !!t && !!page.w;
    $('empty').firstChild.textContent = t ? 'Opening the page' : 'No agent has a page open';
    $('empty').lastChild.textContent = t ? '' : 'When one opens a page, or needs you to sign in, it shows here.';
    $('ask').hidden = !t?.ask;
    $('more').hidden = !held;
    $('no').hidden = !t?.ask || held;
    $('go').hidden = !t;
    if (!t) { note(''); return; }
    $('which').firstChild.textContent = t.title || site(t.url);
    $('which').lastChild.textContent = site(t.url) + inProfile(t);
    if (t.ask) {
      $('ask').firstChild.textContent = t.agent + ' asks you to sign in to ' + site(t.url);
      $('ask').lastChild.textContent = (t.profile === 'shared' ? '' : `In the ${t.profile} profile. `) + (t.why || '');
    }
    $('go').textContent = held ? (t.ask ? "I'm signed in" : 'Give back') : t.ask ? 'Sign in' : 'Take control';
    note(held ? (t.ask ? '' : t.agent + ' waits') : t.held ? 'Controlled on another device' : t.ask ? '' : t.agent);
    if (held && !wasMine) { closeAll(); if (coarse && t.ask) aim(page.w / 2, page.h * .42); }
    if (!held && wasMine) { keyboard(''); fit(); closeAll(); }
    wasMine = held;
  }
  $('go').onclick = () => {
    const t = now();
    if (!mine()) send({ t: 'take' });
    else send(t.ask ? { t: 'answer', id: t.ask, ok: true } : { t: 'release' });
  };
  $('no').onclick = () => send({ t: 'answer', id: now().ask, ok: false });
  const closeAll = () => { for (const id of ['tabs', 'list', 'menu']) $(id).hidden = true; $('which').ariaExpanded = 'false'; };
  function row(into, title, small, on, act) {
    const b = document.createElement('button'), s = document.createElement('small'), n = document.createElement('b');
    b.type = 'button'; b.role = 'option'; b.ariaSelected = String(on);
    n.textContent = title; b.append(n);
    if (small) { s.textContent = small; b.append(s); }
    b.onclick = act; into.append(b);
    return b;
  }
  $('which').onclick = () => {
    const open = $('tabs').hidden; closeAll();
    if (!open) return;
    $('tabs').replaceChildren();
    const byProfile = new Map();
    for (const t of [...tabs].reverse()) byProfile.set(t.profile, [...byProfile.get(t.profile) || [], t]);
    for (const [profile, its] of byProfile) for (const t of its) {
      if (byProfile.size > 1 && t === its[0]) { const h = document.createElement('h2'); h.textContent = profile; $('tabs').append(h); }
      row($('tabs'), t.title || t.url, (t.ask ? 'Sign in for ' : '') + t.agent + ' · ' + site(t.url), t.id === tab, () => { chosen = true; closeAll(); pick(t.id); })
        .classList.toggle('asks', !!t.ask);
    }
    $('tabs').hidden = false; $('which').ariaExpanded = 'true';
  };
  function choices(m) {
    closeAll(); keyboard('');
    $('list').replaceChildren();
    m.options.forEach((o, index) => row($('list'), o, '', index === m.index, () => { closeAll(); send({ t: 'pick', x: m.x, y: m.y, index }); }));
    $('list').hidden = false;
    $('list').querySelector('[aria-selected=true]')?.scrollIntoView({ block: 'center' });
  }
  function dialog(m) {
    const f = $('dialog'), i = f.querySelector('input');
    f.hidden = !m.type || !mine();
    if (f.hidden) return;
    f.firstChild.textContent = m.type === 'beforeunload' ? 'Leave this page?' : m.message;
    i.hidden = m.type !== 'prompt'; i.value = m.text || '';
    f.querySelector('.no').hidden = m.type === 'alert';
    f.onsubmit = e => { e.preventDefault(); f.hidden = true; send({ t: 'dialog', ok: true, text: i.value }); };
    f.querySelector('.no').onclick = () => { f.hidden = true; send({ t: 'dialog', ok: false }); };
  }

  // ---- where the page is in the view
  const least = () => Math.min(view.clientWidth / page.w, coarse ? 9 : view.clientHeight / page.h, 1.5);
  function place() {
    if (!page.w) return;
    const W = view.clientWidth, H = view.clientHeight, w = page.w * scale, h = page.h * scale;
    x = w <= W ? (W - w) / 2 : Math.min(0, Math.max(W - w, x));
    y = h <= H ? 0 : Math.min(0, Math.max(H - h, y));
    canvas.style.width = page.w + 'px'; canvas.style.height = page.h + 'px';
    canvas.style.transform = `translate(${x}px,${y}px) scale(${scale})`;
  }
  function fit() { fitted = true; scale = least(); x = y = 0; place(); }
  function zoom(to, cx, cy) {
    const px = (cx - x) / scale, py = (cy - y) / scale;
    scale = Math.min(Math.max(to, least()), 4);
    fitted = scale <= least() * 1.01;
    x = cx - px * scale; y = cy - py * scale; place();
  }
  // The field being typed in, whole and above the keyboard.
  let spot = null;
  function toSpot() {
    if (!spot) return;
    scale = Math.max(least(), Math.min(Math.max(scale, .95), (view.clientWidth - 24) / spot.w)); fitted = false;
    x = view.clientWidth / 2 - (spot.x + spot.w / 2) * scale; y = view.clientHeight * .4 - (spot.y + spot.h / 2) * scale; place();
  }
  function aim(px, py) {
    if (scale < .85) { scale = .95; fitted = false; }
    x = view.clientWidth / 2 - px * scale; y = view.clientHeight * .4 - py * scale; place();
  }
  new ResizeObserver(() => { if (page.w) { if (fitted) fit(); else if (root.classList.contains('typing')) toSpot(); else place(); } }).observe(view);
  const at = (cx, cy) => { const r = view.getBoundingClientRect(); return { x: Math.round((cx - r.left - x) / scale), y: Math.round((cy - r.top - y) / scale) }; };

  // ---- fingers: a tap clicks, a hold is the right button, one finger moves
  // the view and then the page under it, two zoom.
  let g = null, lastTap = null, wheel = { dx: 0, dy: 0, at: null };
  const flush = () => { if (wheel.at) { send({ t: 'wheel', ...wheel.at, dx: Math.round(wheel.dx), dy: Math.round(wheel.dy) }); wheel = { dx: 0, dy: 0, at: null }; } };
  const scroll = (p, dx, dy) => { if (!wheel.at) requestAnimationFrame(flush); wheel.at = p; wheel.dx += dx; wheel.dy += dy; };
  view.addEventListener('touchstart', e => {
    e.preventDefault(); closeAll();
    const t = e.touches, r = view.getBoundingClientRect();
    clearTimeout(g?.timer);
    if (t.length === 1) {
      g = { one: true, x0: t[0].clientX, y0: t[0].clientY, x: t[0].clientX, y: t[0].clientY };
      g.timer = setTimeout(() => { if (g?.one && !g.moved && mine()) { g.done = true; navigator.vibrate?.(15); send({ t: 'tap', ...at(g.x, g.y), button: 'right' }); } }, HOLD_MS);
    } else if (t.length === 2) {
      const cx = (t[0].clientX + t[1].clientX) / 2 - r.left, cy = (t[0].clientY + t[1].clientY) / 2 - r.top;
      g = { two: true, d: Math.hypot(t[0].clientX - t[1].clientX, t[0].clientY - t[1].clientY) || 1, s: scale, px: (cx - x) / scale, py: (cy - y) / scale };
    } else g = { done: true };
  }, { passive: false });
  view.addEventListener('touchmove', e => {
    e.preventDefault();
    const t = e.touches, r = view.getBoundingClientRect();
    if (!g || g.done || !page.w) return;
    if (g.two && t.length === 2) {
      const cx = (t[0].clientX + t[1].clientX) / 2 - r.left, cy = (t[0].clientY + t[1].clientY) / 2 - r.top;
      scale = Math.min(Math.max(g.s * Math.hypot(t[0].clientX - t[1].clientX, t[0].clientY - t[1].clientY) / g.d, least()), 4);
      fitted = scale <= least() * 1.01;
      x = cx - g.px * scale; y = cy - g.py * scale; place();
    } else if (g.one) {
      const f = t[0];
      if (!g.moved && Math.hypot(f.clientX - g.x0, f.clientY - g.y0) < TAP_SLOP) return;
      if (!g.moved) { g.moved = true; clearTimeout(g.timer); g.x = f.clientX; g.y = f.clientY; }
      const dx = f.clientX - g.x, dy = f.clientY - g.y, ox = x, oy = y;
      g.x = f.clientX; g.y = f.clientY; x += dx; y += dy; place();
      const lx = dx - (x - ox), ly = dy - (y - oy);
      if (mine() && (Math.abs(lx) > .5 || Math.abs(ly) > .5)) scroll(at(g.x0, g.y0), page.w * scale > view.clientWidth + 1 ? 0 : -lx / scale, -ly / scale);
    }
  }, { passive: false });
  view.addEventListener('touchend', e => {
    e.preventDefault();
    if (e.touches.length) { if (g) g.done = true; return; }
    clearTimeout(g?.timer);
    if (g?.one && !g.moved && !g.done && page.w) tap(g.x0, g.y0);
    g = null;
  }, { passive: false });
  view.addEventListener('touchcancel', () => { clearTimeout(g?.timer); g = null; });
  let tapped = 0, tapAt = null;
  function tap(cx, cy) {
    const again = Date.now() - tapped < 400 && tapAt && Math.hypot(cx - tapAt.cx, cy - tapAt.cy) < 40;
    tapped = Date.now(); tapAt = { cx, cy };
    if (!mine()) {
      if (again) { const r = view.getBoundingClientRect(); fitted ? zoom(1, cx - r.left, cy - r.top) : fit(); }
      else note(now()?.held ? 'Controlled on another device' : 'Watching. Press the button to use the page.');
      return;
    }
    const p = at(cx, cy);
    if (p.x < 0 || p.y < 0 || p.x > page.w || p.y > page.h) return;
    lastTap = again && lastTap ? lastTap : p;
    send({ t: 'tap', ...lastTap, n: again ? 2 : 1 });
  }

  // ---- a phone's keyboard, on a hidden box: what it does to the box is read
  // back as typing, since Android sends no key for most of it.
  function keyboard(field, where) {
    if (!coarse) { if (field) view.focus(); return; }
    if (!root.classList.contains('typing')) low = innerHeight;
    root.classList.toggle('typing', !!field);
    $('keys').hidden = !field;
    typed.blur(); reset();
    if (!field) { place(); return; }
    // Android goes on taking a box that once was a password's for one.
    typed = $(field === 'password' ? 'secret' : 'typed'); reset();
    typed.inputMode = { email: 'email', tel: 'tel', numeric: 'numeric', number: 'decimal', url: 'url' }[field] || 'text';
    typed.focus({ preventScroll: true });
    typed.setSelectionRange(FILL.length, FILL.length);
    spot = where?.w ? where : null;
    toSpot();
  }
  // The site may move a field after the keyboard was put away, or while one types.
  let hidden = false, kind = '';
  function focused(m) {
    if (hidden) return;
    if (m.field && m.field === kind && root.classList.contains('typing')) { spot = m.w ? m : null; toSpot(); return; }
    keyboard(kind = m.field, m);
  }
  const putAway = () => { hidden = true; keyboard(''); };
  function reset() { typed.value = box = FILL; }
  const press = (k, vk, code = k, mods = 0, text = '') => send({ t: 'key', key: k, code, vk, mods, text });
  const enter = () => press('Enter', 13, 'Enter', 0, '\r');
  for (const input of [$('typed'), $('secret')]) {
    input.addEventListener('input', () => {
      const v = input.value;
      let same = 0;
      while (same < v.length && same < box.length && v[same] === box[same]) same++;
      for (let i = box.length - same; i > 0; i--) press('Backspace', 8);
      if (v.length > same) send({ t: 'text', text: v.slice(same) });
      box = v;
      if (box.length < 10) { reset(); typed.setSelectionRange(FILL.length, FILL.length); }
    });
    input.addEventListener('keydown', e => {
      if (e.key === 'Enter') { e.preventDefault(); enter(); }
      if (e.key === 'Tab') { e.preventDefault(); press('Tab', 9); }
    });
    input.addEventListener('blur', reset);
    input.addEventListener('blur', () => check());
  }
  // A phone can close its keyboard without a word: the page grows back, or the
  // box loses the focus. Going from one field to the next does both for a moment.
  let low = 0, wide = innerWidth, closing;
  const closed = () => innerHeight > low + 120 || document.activeElement !== typed;
  const check = () => { clearTimeout(closing); closing = setTimeout(() => { if (root.classList.contains('typing') && closed()) putAway(); }, 250); };
  addEventListener('resize', () => { low = innerWidth === wide ? Math.min(low, innerHeight) : innerHeight; wide = innerWidth; check(); });
  for (const b of $('keys').children) b.addEventListener('pointerdown', e => e.preventDefault());
  for (const b of $('keys').querySelectorAll('[data-key]')) b.onclick = () => b.dataset.key === 'Enter' ? enter() : press(b.dataset.key, +b.dataset.vk);
  $('hide').onclick = putAway;
  $('paste').onclick = async () => {
    try { send({ t: 'text', text: await navigator.clipboard.readText() }); } catch { $('paste').textContent = 'Not allowed'; }
  };
  $('paste').hidden = !navigator.clipboard?.readText || navigator.userAgent.includes('; wv)'); // an app's own browser refuses it
  $('more').onclick = () => { const open = $('menu').hidden; closeAll(); $('menu').hidden = !open; };
  $('menu').onclick = e => {
    const what = e.target.dataset.do; closeAll();
    if (what === 'keyboard') keyboard('text'); else if (what === 'fit') fit(); else if (what) send({ t: what });
  };

  // ---- a desk's mouse and keys
  const mods = e => (e.altKey ? 1 : 0) | (e.ctrlKey ? 2 : 0) | (e.metaKey ? 4 : 0) | (e.shiftKey ? 8 : 0);
  const buttons = ['left', 'middle', 'right'];
  let down = false;
  view.addEventListener('mousedown', e => {
    closeAll(); view.focus();
    if (!mine()) return;
    e.preventDefault();
    if (e.button === 0 && e.detail === 1 && !e.shiftKey) { down = { x: e.clientX, y: e.clientY }; return; }
    send({ t: 'tap', ...at(e.clientX, e.clientY), n: e.detail, button: buttons[e.button], mods: mods(e) });
  });
  addEventListener('mousemove', e => {
    if (!mine() || !down && e.target !== view && e.target !== canvas) return;
    if (down && !down.drag && Math.hypot(e.clientX - down.x, e.clientY - down.y) > 4) { down.drag = true; send({ t: 'mouse', type: 'mousePressed', ...at(down.x, down.y), button: 'left', buttons: 1, n: 1 }); }
    send({ t: 'mouse', type: 'mouseMoved', ...at(e.clientX, e.clientY), button: down.drag ? 'left' : 'none', buttons: down.drag ? 1 : 0 });
  });
  addEventListener('mouseup', e => {
    if (!down) return;
    if (down.drag) send({ t: 'mouse', type: 'mouseReleased', ...at(e.clientX, e.clientY), button: 'left', n: 1 });
    else send({ t: 'tap', ...at(down.x, down.y), n: 1, mods: mods(e) });
    down = false;
  });
  view.addEventListener('contextmenu', e => e.preventDefault());
  view.addEventListener('wheel', e => {
    e.preventDefault();
    const r = view.getBoundingClientRect();
    if (e.ctrlKey) zoom(scale * Math.exp(-e.deltaY / 100), e.clientX - r.left, e.clientY - r.top);
    else if (mine()) scroll(at(e.clientX, e.clientY), e.deltaX, e.deltaY);
    else { x -= e.deltaX; y -= e.deltaY; place(); }
  }, { passive: false });
  view.addEventListener('keydown', e => {
    if (!mine() || (e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'v') return;
    e.preventDefault();
    const text = e.key.length === 1 && !e.ctrlKey && !e.metaKey ? e.key : e.key === 'Enter' ? '\r' : '';
    press(e.key, e.keyCode, e.code, mods(e), text);
  });
  view.addEventListener('paste', e => { if (mine()) send({ t: 'text', text: e.clipboardData.getData('text') }); });

  connect();
})();
