import { notifies } from "/machines.js";

const button = document.getElementById("browser-notify"), says = document.getElementById("browser-says");
const show = () => { button.textContent = notifies() ? "Turn off" : "Turn on"; };

button.addEventListener("click", async () => {
  if (notifies()) {
    localStorage.removeItem("notify");
    show();
    return;
  }
  // Phones have the constructor and throw: they only notify for an installed app.
  try {
    if (await Notification.requestPermission() !== "granted") {
      says.textContent = "This browser does not let this site notify you. Allow it in the browser's settings for this site.";
      return;
    }
    new Notification("termulaa", { body: "You hear here when an agent needs you.", icon: "/icon.svg" });
    localStorage.setItem("notify", "on");
  } catch {
    says.textContent = "This browser can't. On a phone, the app tells you.";
  }
  show();
});
show();
