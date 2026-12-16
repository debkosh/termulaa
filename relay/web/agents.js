import { agents, call, el, every, machines, notifies, since, tell } from "/machines.js";

const list = document.getElementById("list"), pane = document.getElementById("agent");
const groups = [["needs", "Needs you"], ["working", "Working"], ["finished", "Finished"]];
const wide = matchMedia("(min-width: 701px)");

let all = [], open = null, drafts = new Map();

function ago(at) {
  const min = Math.floor((Date.now() / 1000 - at) / 60);
  if (min < 1) return "now";
  if (min < 60) return min + " min";
  return min < 24 * 60 ? Math.floor(min / 60) + " h" : since(at);
}

const where = (a) => a.agent ? `${a.agent} on ${a.machine.label}` : `on ${a.machine.label}`;

// --- answering ---

async function send(a, what, body) {
  const at = a.machine.url + "api/agents/" + encodeURIComponent(a.id) + "/" + what;
  let problem = "";
  try { await call(at, body); } catch (e) {
    problem = e.status === 409 ? "Too late: " + e.message + "." : "That did not get through. Try again.";
  }
  await refresh();
  if (open === a.key) say(problem);
  return !problem;
}

function asking(a) {
  const answer = (allow) => (e) => {
    e.target.parentNode.querySelectorAll("button").forEach((b) => { b.disabled = true; });
    send(a, "answer", { ask: a.ask.id, allow });
  };
  return [el("button", { className: "btn main", onclick: answer(true) }, "Allow"), el("button", { className: "btn", onclick: answer(false) }, "Deny")];
}

// --- the list ---

function row(a) {
  const r = el("div", { className: "agent" + (a.key === open ? " on" : "") },
    el("a", { href: "#" + a.key },
      el("div", { className: "name" }, el("i", { className: "dot" }), el("span", {}, a.name), el("time", {}, ago(a.at))),
      el("div", { className: "last" }, a.state === "working" ? where(a) : a.last)));
  if (a.ask) {
    r.append(el("div", { className: "quick" }, a.ask.detail && el("pre", {}, a.ask.detail),
      el("div", { className: "acts" }, ...asking(a), el("a", { className: "btn", href: "#" + a.key }, "Reply"))));
  }
  return r;
}

// What a machine has to do before its agents are here.
const hooks = new Map();

function notes(known) {
  const out = [];
  for (const m of known) {
    if (m.old) out.push(el("p", { className: "say" }, `Update termulaa on ${m.label} to see its agents here.`));
    else if (m.silent) out.push(el("p", { className: "say" }, `${m.label} does not answer.`));
    else if (hooks.get(m.id)) {
      out.push(el("p", { className: "say" }, `Claude Code on ${m.label} is not set up to show its sessions here.`, el("button", {
        className: "btn",
        onclick: async (e) => {
          e.target.disabled = true;
          try { await call(m.url + "api/notify/hooks", {}); hooks.set(m.id, false); } catch { e.target.disabled = false; }
          refresh();
        },
      }, "Set it up")));
    }
  }
  return out;
}

async function askHooks(known) {
  await Promise.all(known.filter((m) => m.online && !m.old && !m.silent && !hooks.has(m.id)).map(async (m) => {
    const h = await call(m.url + "api/notify/hooks").catch(() => null);
    if (h) hooks.set(m.id, h.claude && !h.installed);
  }));
}

let listed;
function showList(known) {
  const now = JSON.stringify([open, all.map((a) => [a.key, a.name, a.state, a.last, ago(a.at), a.ask?.id]), known.map((m) => [m.id, m.label, m.old, m.silent, hooks.get(m.id)])]);
  if (now === listed) return;
  listed = now;
  const focused = list.contains(document.activeElement) && document.activeElement.getAttribute("href");
  list.replaceChildren(...notes(known));
  for (const [state, title] of groups) {
    const some = all.filter((a) => a.state === state);
    if (some.length) list.append(el("section", { className: state }, el("h2", {}, title), ...some.map(row)));
  }
  if (!all.length) {
    list.append(known.length
      ? el("p", { className: "blank" }, "No agents yet. Start Claude Code on one of your machines, and its sessions are here.")
      : el("p", { className: "blank" }, "No machine yet. ", el("a", { href: "/terminals" }, "Add one"), " to see its agents here."));
  }
  if (focused) list.querySelector(`a[href="${CSS.escape(focused)}"]`)?.focus();
}

// --- the one that is open ---

// The page's own parts stay while messages come, so that what is being typed
// does too.
const name = el("h1"), on = el("small"), terminal = el("button", { className: "btn" }, "Open terminal");
const said = el("div", { className: "said", tabIndex: 0 }), problem = el("p", { className: "problem", role: "alert", hidden: true });
const cannot = el("p", { className: "cannot" }), words = el("textarea", { rows: 1, maxLength: 4000 });
const form = el("form", { className: "reply" }, words, el("button", { className: "btn main" }, "Send"));
const parts = [el("div", { className: "who" }, el("a", { className: "btn back", href: "#" }, "Back"), el("div", {}, name, on), terminal), said, problem, cannot, form];

const say = (text) => { problem.textContent = text; problem.hidden = !text; };
const current = () => all.find((a) => a.key === open);

words.addEventListener("input", () => drafts.set(open, words.value));
words.addEventListener("keydown", (e) => {
  if (e.key === "Enter" && !e.shiftKey && !e.isComposing && wide.matches) { e.preventDefault(); form.requestSubmit(); }
});
form.addEventListener("submit", async (e) => {
  e.preventDefault();
  const a = current(), text = words.value.trim(), button = form.querySelector("button");
  if (!a || !text || button.disabled) return;
  button.disabled = true;
  say("");
  if (await send(a, "reply", { text })) {
    drafts.delete(a.key);
    if (open === a.key) words.value = "";
  }
  button.disabled = false;
});

// A termulaa terminal opens by itself; one in tmux is somewhere in the
// machine's terminals, if it is in one at all.
terminal.addEventListener("click", async () => {
  const a = current();
  if (!a.pane.startsWith("%")) {
    const shows = (n) => n && (n.session_id === a.pane || shows(n.first) || shows(n.second));
    for (const t of await call(a.machine.url + "api/tabs").catch(() => [])) {
      const tab = await call(a.machine.url + "api/tabs/" + t.id).catch(() => null);
      if (shows(tab?.layout)) { location.href = a.machine.url + "tab/" + t.id; return; }
    }
  }
  location.href = "/terminals";
});

// A title can be the message's first sentence, or its question, without its
// markup; it is said once then.
const plain = (s) => s.replace(/[*_`#\s]+/g, "");

function message(m, a) {
  if (a.ask?.id === m.id) {
    return el("div", { className: "msg ask" }, el("b", {}, a.ask.title), a.ask.detail && el("pre", {}, a.ask.detail), el("div", { className: "acts" }, ...asking(a)));
  }
  if (!m.body) return el("div", { className: "msg " + m.who }, m.title);
  if (plain(m.body).includes(plain(m.title))) return el("div", { className: "msg " + m.who }, m.body);
  return el("div", { className: "msg " + m.who }, el("b", {}, m.title), el("span", {}, m.body));
}

function whyNot(a) {
  if (a.state === "needs") return `Answer this one on ${a.machine.label}.`;
  if (!a.agent) return "";
  return a.state === "working" ? "It is working. You can reply when it stops." : `It can only be reached on ${a.machine.label} now.`;
}

let read;
async function showAgent() {
  const a = current();
  document.body.classList.toggle("open", !!a);
  if (!a) {
    read = null;
    pane.replaceChildren(el("p", { className: "blank" }, open ? "This session has ended." : ""));
    return;
  }
  if (pane.firstChild !== parts[0] || read?.key !== a.key) {
    pane.replaceChildren(...parts);
    said.replaceChildren();
    say("");
    words.value = drafts.get(a.key) || "";
    read = { key: a.key };
  }
  name.textContent = a.name;
  on.textContent = where(a);
  terminal.hidden = !a.pane;
  words.placeholder = "Reply to " + a.name;
  words.setAttribute("aria-label", words.placeholder);
  form.hidden = !a.can_reply;
  const why = a.can_reply ? "" : whyNot(a), link = /^https?:\/\//.test(a.link || "") && a.link;
  cannot.replaceChildren(why + " ", link ? el("a", { href: link, target: "_blank", rel: "noopener noreferrer" }, "Open its page") : "");
  cannot.hidden = !why && !link;
  const { messages } = await call(a.machine.url + "api/agents/" + encodeURIComponent(a.id));
  if (open !== a.key) return;
  const now = JSON.stringify([messages, a.ask?.id]);
  if (now === read.messages) return;
  const atEnd = !read.messages || said.scrollHeight - said.scrollTop - said.clientHeight < 60;
  read.messages = now;
  said.replaceChildren(...messages.map((m) => message(m, a)));
  if (atEnd) said.scrollTop = said.scrollHeight;
}

// --- what keeps it current ---

const refresh = every(3000, async () => {
  let known;
  try { known = await machines(); } catch (e) {
    if (e.status === 401) location.reload(); // signed out
    throw e;
  }
  all = await agents(known);
  tell(all);
  if (open === null && wide.matches && all.length) open = groups.flatMap(([state]) => all.filter((a) => a.state === state))[0].key;
  showList(known);
  askHooks(known);
  await showAgent();
}, notifies);

function go() {
  open = location.hash.slice(1) || null;
  listed = "";
  refresh();
}
addEventListener("hashchange", go);
open = location.hash.slice(1) || null;
