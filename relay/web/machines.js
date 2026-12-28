// Your machines and what they say of their agents, and telling you when one
// starts to need you. Every page of the site loads it, a terminal's too.

// el makes an element. Its children are elements or text, never HTML: much of
// what is shown here was written by an agent.
export function el(tag, props = {}, ...children) {
  const e = Object.assign(document.createElement(tag), props);
  e.append(...children.filter((c) => c != null && c !== false));
  return e;
}

export async function call(path, body, method = "POST") {
  const res = await fetch(path, {
    signal: AbortSignal.timeout(10000),
    ...(body !== undefined && { method, headers: { "Content-Type": "application/json" }, body: body && JSON.stringify(body) }),
  });
  if (!res.ok) throw Object.assign(new Error((await res.text()).trim()), { status: res.status });
  return res.status === 200 ? res.json() : null;
}

export const machines = async () => (await call("/api/machines")).machines;

// agents lists the agents of every machine that is connected, newest first, and
// puts on a machine what kept it from answering.
export async function agents(list) {
  const each = await Promise.all(list.filter((m) => m.online).map(async (m) => {
    try {
      return (await call(m.url + "api/agents")).agents.map((a) => ({ ...a, machine: m, key: m.id.slice(0, 8) + "/" + encodeURIComponent(a.id) }));
    } catch (e) {
      m[e.status === 404 ? "old" : "silent"] = true;
      return [];
    }
  }));
  return each.flat().sort((a, b) => b.at - a.at);
}

// shown is what a push has put up. Ask before asking the machines, or a new
// question would be held against an old list.
export async function shown() {
  try { return await (await navigator.serviceWorker?.getRegistration())?.getNotifications() ?? []; } catch { return []; }
}

// settle takes back those whose question needs no answer any more. A machine that
// does not answer now says nothing of its own.
export function settle(notes, list, known) {
  for (const n of notes) {
    if (!n.data?.asks) continue;
    const a = list.find((a) => a.key === n.data.key), m = known.find((m) => n.data.key.startsWith(m.id.slice(0, 8) + "/"));
    if (a ? a.state !== "needs" : m?.online && !m.old && !m.silent) n.close();
  }
}

const midnight = (t) => new Date(t).setHours(0, 0, 0, 0);

export function since(at) {
  const t = at * 1000, days = Math.round((midnight(Date.now()) - midnight(t)) / 864e5);
  if (days === 0) return new Date(t).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  return days === 1 ? "yesterday" : day(at);
}

export const day = (at) => new Date(at * 1000).toLocaleDateString([], { day: "numeric", month: "long" });

// every runs turn now, and again ms after it is done while the page is seen,
// and slower while it is not, if hidden says it is of use then too. What it
// returns runs turn at once, and is done when turn is.
export function every(ms, turn, hidden = () => false) {
  let timer, going, again;
  const go = async () => {
    do {
      again = false;
      if (!document.hidden || hidden()) await turn().catch(() => {}); // offline: the next one tries again
    } while (again);
    going = null;
    timer = setTimeout(run, document.hidden ? 15000 : ms);
  };
  const run = () => {
    if (going) again = true;
    else { clearTimeout(timer); going = go(); }
    return going;
  };
  document.addEventListener("visibilitychange", () => { if (!document.hidden) run(); });
  run();
  return run;
}

// Notifications in this browser are its own choice, so it keeps it.
export const notifies = () => localStorage.getItem("notify") === "on" && "Notification" in window && Notification.permission === "granted";

let known; // what each agent was at when last heard of

export function tell(list) {
  const before = known;
  known = new Map([...(before || []), ...list.map((a) => [a.key, a.state + a.at])]);
  if (!before || !notifies()) return;
  for (const a of list) {
    if (a.state !== "needs" || before.get(a.key) === known.get(a.key)) continue;
    // The same tag in every open page, so it is there once.
    const n = new Notification(a.name, { body: a.last, tag: a.key, icon: "/icon.svg" });
    n.onclick = () => { window.focus(); location.href = "/#" + a.key; n.close(); };
  }
}

// The Agents page asks for the list itself.
if (!document.body.classList.contains("agents")) {
  every(15000, async () => { if (notifies()) tell(await agents(await machines())); }, notifies);
}
