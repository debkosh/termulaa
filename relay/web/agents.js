import { agents, call, el, every, machines, notifies, settle, shown, since, tell } from "/machines.js";

const list = document.getElementById("list"), pane = document.getElementById("agent");
const groups = [["needs", "Needs you"], ["earlier", "Earlier"]], group = (a) => a.state === "needs" ? "needs" : "earlier";
const wide = matchMedia("(min-width: 701px)");

let all = [], open = null, drafts = new Map();

function ago(at) {
  const min = Math.floor((Date.now() / 1000 - at) / 60);
  if (min < 1) return "now";
  if (min < 60) return min + " min";
  return min < 24 * 60 ? Math.floor(min / 60) + " h" : since(at);
}

// How it is answered. termulaa 0.17 does not say, and gives no way to allow here.
const replyBy = (a) => a.reply ?? (a.can_reply && !a.ask ? "terminal" : "none");

// --- answering ---

async function send(a, what, body) {
  const at = a.machine.url + "api/agents/" + encodeURIComponent(a.id) + "/" + what;
  let problem = "", given;
  try { given = await call(at, body); } catch (e) {
    problem = e.status === 409 ? "Too late: " + e.message + "." : "That did not get through. Try again.";
  }
  await refresh();
  if (open === a.key) say(problem);
  return !problem && (given || true);
}

// --- the list ---

const row = (a) => el("div", { className: "agent" + (a.key === open ? " on" : "") },
  el("a", { href: "#" + a.key },
    el("div", { className: "name" }, el("i", { className: "dot" }), el("span", {}, a.name), el("time", {}, ago(a.at))),
    el("div", { className: "last" }, a.last)));

const notes = (known) => known.filter((m) => m.old || m.silent).map((m) => el("p", { className: "say" },
  m.old ? `Update termulaa on ${m.label} to see its agents here.` : `${m.label} does not answer.`));

let listed;
function showList(known) {
  const now = JSON.stringify([open, all.map((a) => [a.key, a.name, a.state, a.last, ago(a.at)]), known.map((m) => [m.id, m.label, m.old, m.silent])]);
  if (now === listed) return;
  listed = now;
  const focused = list.contains(document.activeElement) && document.activeElement.getAttribute("href");
  list.replaceChildren(...notes(known));
  for (const [state, title] of groups) {
    const some = all.filter((a) => group(a) === state);
    if (some.length) list.append(el("section", { className: state }, el("h2", {}, title), ...some.map(row)));
  }
  if (!all.length) {
    list.append(known.length
      ? document.getElementById("setup").content.cloneNode(true)
      : el("p", { className: "blank" }, "No machine yet. ", el("a", { href: "/terminals" }, "Add one"), " to see its agents here."));
  }
  if (focused) list.querySelector(`a[href="${CSS.escape(focused)}"]`)?.focus();
}

// --- the one that is open ---

// The page's own parts stay while messages come, so that what is being typed
// does too.
const name = el("h1"), on = el("small"), terminal = el("button", { className: "btn" }, "Open terminal"), remove = el("button", { className: "btn" }, "Remove");
const said = el("div", { className: "said", tabIndex: 0 }), problem = el("p", { className: "problem", role: "alert", hidden: true });
const cannot = el("p", { className: "cannot" }), words = el("textarea", { rows: 1, maxLength: 4000 });
const form = el("form", { className: "reply" }, words, el("button", { className: "btn main" }, "Send"));
const parts = [el("div", { className: "who" }, el("a", { className: "btn back", href: "#" }, "Back"), el("div", {}, name, on), terminal, remove), said, problem, cannot, form];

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

// termulaa 0.17.0 says nothing of a terminal and cannot open one.
terminal.addEventListener("click", async () => {
  const a = current();
  if (a.terminal === undefined) { location.href = "/terminals"; return; }
  terminal.disabled = true;
  const opened = await send(a, "terminal", {});
  if (opened) location.href = a.machine.url + "tab/" + opened.tab;
  terminal.disabled = false;
});

remove.addEventListener("click", async () => {
  const a = current();
  try { await call(a.machine.url + "api/agents/" + encodeURIComponent(a.id), null, "DELETE"); } catch (e) {
    if (e.status !== 404) return say("That did not get through. Try again.");
  }
  if (open === a.key) location.hash = "";
});

// A title can be the message's first sentence, or its question, without its
// markup; it is said once then.
const plain = (s) => s.replace(/[*_`#\s]+/g, "");

function message(m) {
  const box = el("div", { className: "msg " + m.who });
  if (!m.body) box.append(m.title);
  else if (plain(m.body).includes(plain(m.title))) box.append(m.body);
  else box.append(el("b", {}, m.title), el("span", {}, m.body));
  if (m.command) {
    const copy = el("button", { type: "button", className: "btn" }, "Copy");
    copy.dataset.copy = m.command;
    box.append(el("div", { className: "run" }, el("small", {}, "Run this in a terminal"), el("div", { className: "addr" }, el("code", {}, m.command), copy)));
  }
  return box;
}

// why says why there is no reply box.
function why(a) {
  const needs = group(a) === "needs";
  switch (replyBy(a)) {
    case "wait": return needs ? "It stopped waiting." : "";
    case "terminal": return "Its terminal is gone.";
    case "link": return "";
  }
  if (!needs) return "It needs no answer.";
  return a.terminal ? "Answer it in its terminal." : `Answer it on ${a.machine.label}.`;
}

let read;
async function showAgent() {
  const a = current();
  document.body.classList.toggle("open", !!a);
  if (!a) {
    read = null;
    pane.replaceChildren(el("p", { className: "blank" }, open ? "This agent is not on the list any more." : ""));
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
  on.textContent = "on " + a.machine.label;
  terminal.hidden = !(a.terminal ?? a.pane);
  remove.hidden = a.reply === undefined; // termulaa 0.17 cannot
  words.placeholder = "Reply to " + a.name;
  words.setAttribute("aria-label", words.placeholder);
  form.hidden = !a.can_reply || replyBy(a) === "none";
  const reason = form.hidden ? why(a) : "", link = /^https?:\/\//.test(a.link || "") && a.link;
  cannot.replaceChildren(reason + " ", link ? el("a", { className: replyBy(a) === "link" ? "btn main" : "", href: link, target: "_blank", rel: "noopener noreferrer" }, "Open its page") : "");
  cannot.hidden = !reason && !link;
  const { messages } = await call(a.machine.url + "api/agents/" + encodeURIComponent(a.id));
  if (open !== a.key) return;
  const now = JSON.stringify(messages);
  if (now === read.messages) return;
  const atEnd = !read.messages || said.scrollHeight - said.scrollTop - said.clientHeight < 60;
  read.messages = now;
  said.replaceChildren(...messages.map((m) => message(m)));
  if (atEnd) said.scrollTop = said.scrollHeight;
}

// --- what keeps it current ---

const refresh = every(3000, async () => {
  let known;
  const up = await shown();
  try { known = await machines(); } catch (e) {
    if (e.status === 401) location.reload(); // signed out
    throw e;
  }
  all = await agents(known);
  tell(all);
  settle(up, all, known);
  if (open === null && wide.matches && all.length) open = groups.flatMap(([state]) => all.filter((a) => group(a) === state))[0].key;
  showList(known);
  await showAgent();
}, notifies);

// An iPhone lays its keyboard over the page and tells only the visual viewport.
const seen = window.visualViewport;
function fit() {
  document.body.classList.toggle("typing", document.activeElement === words && !wide.matches && seen.height < innerHeight * 0.85);
  document.body.style.setProperty("--vv-h", seen.height + "px");
  document.body.style.setProperty("--vv-top", seen.offsetTop + "px");
}
if (seen) for (const what of ["resize", "scroll"]) seen.addEventListener(what, fit);

function go() {
  open = location.hash.slice(1) || null;
  listed = "";
  refresh();
}
addEventListener("hashchange", go);
open = location.hash.slice(1) || null;
