import { call, day, el, every, machines, since } from "/machines.js";

const box = document.getElementById("machines");
const count = (n) => n === 1 ? "1 terminal" : n + " terminals";

async function newTerminal(m, button) {
  button.disabled = true;
  try {
    location.href = m.url + "tab/" + (await call(m.url + "api/tabs", { name: "Terminal " + (m.tabs.length + 1) })).id;
  } catch {
    button.disabled = false;
    button.textContent = "It did not answer. Try again";
  }
}

function card(m) {
  const name = m.label || "No name";
  if (!m.online) {
    return el("div", { className: "card machine off" }, el("b", {}, name), el("span", { className: "dim" }, "offline since " + since(m.last_seen)),
      el("button", { className: "btn", onclick: () => forget(m, name) }, "Forget"));
  }
  const button = el("button", { className: "btn", onclick: () => newTerminal(m, button) }, "New terminal");
  return el("div", { className: "card machine" },
    el("b", {}, el("a", { href: m.url }, name)),
    el("span", { className: "dim" }, m.tabs ? count(m.tabs.length) : "does not answer"),
    m.tabs && el("div", { className: "acts" }, ...m.tabs.map((t) => el("a", { className: "btn", href: m.url + "tab/" + t.id }, t.name)), button, m.browser && el("a", { className: "btn", href: m.url + "browser" }, "Browser"), m.screen && el("a", { className: "btn", href: m.url + "screen" }, "Screen")),
    m.pairing_ends && el("p", { className: "ends" }, `The pairing of ${name} ends on ${day(m.pairing_ends)}, and it goes offline then. To pair it again, press Add a machine and run the command on that computer.`));
}

async function forget(m, name) {
  if (!confirm(`Forget ${name}? It is listed again if it connects again.`)) return;
  await fetch(`/terminals/${m.id}/forget`, { method: "POST" });
  shown = "";
  refresh();
}

let shown;
const refresh = every(5000, async () => {
  const list = await machines();
  await Promise.all(list.filter((m) => m.online).map(async (m) => {
    m.tabs = await call(m.url + "api/tabs").then((tabs) => tabs.sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }) || (a.id < b.id ? -1 : 1)), () => null);
    // A termulaa from before it, or a machine with no Chrome or no shared screen, has none.
    [m.browser, m.screen] = await Promise.all(["api/browser", "api/screen"].map((at) => call(m.url + at).then((r) => r.available, () => false)));
  }));
  list.sort((a, b) => b.online - a.online);
  const now = JSON.stringify(list.map((m) => [m.id, m.label, m.online || since(m.last_seen), m.pairing_ends, m.browser, m.screen, m.tabs?.map((t) => [t.id, t.name])]));
  if (now === shown) return;
  shown = now;
  box.replaceChildren(...list.map(card));
  if (!list.length) box.append(el("p", { className: "empty" }, "No machine yet. Press Add a machine, run the command you get on a computer, and its terminals are here."));
});
