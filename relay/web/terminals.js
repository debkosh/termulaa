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
  if (m.expired) {
    return el("div", { className: "card machine expired" }, el("b", {}, name), el("span", { className: "dim" }, "expired " + day(m.pairing_ends)),
      el("p", { className: "dim" }, m.waiting ? `Connected and waiting, from ${m.from}. It is back as soon as you extend it.`
        : m.asked ? `Last tried ${since(m.asked)}, from ${m.from}.` : `Last seen ${since(m.last_seen)}. It is back when it next connects.`),
      el("div", { className: "acts" }, extend(m), el("button", { className: "btn bad", onclick: () => forget(m, name) }, "Remove")));
  }
  if (!m.online) {
    return el("div", { className: "card machine off" }, el("b", {}, name), el("span", { className: "dim" }, "offline since " + since(m.last_seen)),
      el("button", { className: "btn", onclick: () => forget(m, name) }, "Forget"));
  }
  const button = el("button", { className: "btn", onclick: () => newTerminal(m, button) }, "New terminal");
  return el("div", { className: "card machine" },
    el("b", {}, el("a", { href: m.url }, name)),
    el("span", { className: "dim" }, m.tabs ? count(m.tabs.length) : "does not answer"),
    m.tabs && el("div", { className: "acts" }, ...m.tabs.map((t) => el("a", { className: "btn", href: m.url + "tab/" + t.id }, t.name)), button, m.browser && el("a", { className: "btn", href: m.url + "browser" }, "Browser")),
    m.pairing_ends && el("div", { className: "ends" }, el("p", {}, `The pairing of ${name} ends on ${day(m.pairing_ends)}, and it goes offline then.`), extend(m)));
}

const TERMS = [[365, "a year"], [90, "90 days"], [30, "30 days"], [7, "a week"]];
function extend(m) {
  const days = el("select", { name: "days", ariaLabel: "How long" }, ...TERMS.map(([n, text]) => el("option", { value: n }, text)));
  return el("form", { className: "extend", method: "post", action: `/terminals/${m.id}/extend` }, el("button", { className: "btn" }, "Extend for"), days);
}

async function forget(m, name) {
  if (!confirm(m.expired ? `Remove ${name}? It can't come back until you run Add a machine's command on it.` : `Forget ${name}? It is listed again if it connects again.`)) return;
  await fetch(`/terminals/${m.id}/forget`, { method: "POST" });
  shown = "";
  refresh();
}

let shown;
const refresh = every(5000, async () => {
  const list = await machines();
  await Promise.all(list.filter((m) => m.online).map(async (m) => {
    m.tabs = await call(m.url + "api/tabs").then((tabs) => tabs.sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }) || (a.id < b.id ? -1 : 1)), () => null);
    // A termulaa from before it, or a machine with no Chrome, has none.
    m.browser = await call(m.url + "api/browser").then((b) => b.available, () => false);
  }));
  list.sort((a, b) => b.online - a.online);
  const now = JSON.stringify(list.map((m) => [m.id, m.label, m.online || since(m.last_seen), m.pairing_ends, m.expired, m.waiting, m.from, m.asked && since(m.asked), m.browser, m.tabs?.map((t) => [t.id, t.name])]));
  if (now === shown || document.activeElement?.closest(".extend")) return;
  shown = now;
  const expired = list.filter((m) => m.expired);
  box.replaceChildren(...list.filter((m) => !m.expired).map(card));
  if (expired.length) {
    box.append(el("h2", {}, "Pairing expired"), el("p", { className: "dim" }, "Nothing on these can be reached, and they can't notify you, until you extend them."), ...expired.map(card));
  }
  if (!list.length) box.append(el("p", { className: "empty" }, "No machine yet. Press Add a machine, run the command you get on a computer, and its terminals are here."));
});
