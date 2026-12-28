// Notifications on an iPhone: only the web app on its Home Screen gets them, so
// in Safari this shows the way there.
import { call } from "/machines.js";

const home = navigator.standalone === true, can = home && "serviceWorker" in navigator && "PushManager" in window;
const line = document.getElementById("iphone-line"), card = document.getElementById("this-iphone");

const worker = can && navigator.serviceWorker.register("/sw.js").then(() => navigator.serviceWorker.ready);
// The server's id for this iPhone, kept so that one removed there stays removed.
const mine = () => localStorage.getItem("iphone");

async function subscription() {
  return can ? (await worker.catch(() => null))?.pushManager.getSubscription() : null;
}

async function forget() {
  await (await subscription())?.unsubscribe();
  localStorage.removeItem("iphone");
}

async function turnOn() {
  // First, as the iPhone asks only right after a tap.
  if (await Notification.requestPermission() !== "granted") return;
  const { key } = await call("/api/push", null, "GET");
  const { id } = await call("/api/push", await (await worker).pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key }));
  localStorage.setItem("iphone", id);
}

async function turnOff() {
  if (mine()) await call("/api/push/" + mine(), null, "DELETE");
  await forget();
}

async function show(problem) {
  const refused = can && Notification.permission === "denied", on = !refused && !!mine() && !!await subscription();
  if (line) {
    line.hidden = on || refused || home && !can || localStorage.getItem("iphone-line") === "no";
    line.querySelector("a").hidden = home;
    line.querySelector(".btn:not(a)").hidden = !home;
  }
  if (!card) return;
  const button = card.querySelector("button");
  card.querySelector(".dim").textContent = problem ||
    (!home ? "Notifications need termulaa on the Home Screen"
      : !can ? "Notifications need iOS 16.4 or later"
      : refused ? "Notifications are off. Turn them on in the iPhone's Settings, under Notifications, termulaa."
      : on ? "gets notifications" : "Notifications are off");
  card.querySelector("ol").hidden = home;
  button.hidden = !can || refused;
  button.textContent = on ? "Turn off" : "Turn on";
  for (const c of document.querySelectorAll("[data-iphone]")) c.hidden = c.dataset.iphone === mine();
  const paired = document.getElementById("paired");
  paired.hidden = !paired.querySelector(".card:not([hidden])");
}

async function change(button) {
  button.disabled = true;
  let problem;
  try { await (button.textContent === "Turn off" ? turnOff() : turnOn()); } catch { problem = "That did not get through. Try again."; }
  button.disabled = false;
  await show(problem);
  if (problem && line) line.querySelector("b").textContent = problem;
}

line?.querySelector(".btn:not(a)").addEventListener("click", (e) => change(e.target));
line?.querySelector(".x").addEventListener("click", () => { localStorage.setItem("iphone-line", "no"); line.hidden = true; });
card?.querySelector("button").addEventListener("click", (e) => change(e.target));

// Whoever signs out here is not to be told here any more.
document.querySelector('form[action="/auth/logout"]').addEventListener("submit", async (e) => {
  e.preventDefault();
  await turnOff().catch(forget).catch(() => {}); // Apple tells the server of one that is gone
  e.target.submit();
});

// The iPhone may have changed the subscription since it was last open.
const sub = await subscription();
if (sub && mine()) {
  try { await call("/api/push/" + mine(), sub, "PUT"); } catch (e) { if (e.status === 404) await forget(); }
}
show();
