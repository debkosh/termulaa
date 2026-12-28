// Shows what machines push while the web app is closed. An iPhone ends the
// subscription of an app whose push shows nothing, so each one shows something.

addEventListener("install", () => skipWaiting());
addEventListener("activate", (e) => e.waitUntil(clients.claim()));

addEventListener("push", (e) => e.waitUntil((async () => {
  const { title, body, machine, agent, asks, page } = e.data.json();
  const key = machine + "/" + encodeURIComponent(agent); // as in machines.js
  // An iPhone does not replace by tag.
  for (const n of await registration.getNotifications()) if (n.data?.key === key) n.close();
  await registration.showNotification(title, { body, data: { key, asks, page: page || "/#" + key } });
})()));

addEventListener("notificationclick", (e) => {
  e.notification.close();
  const { page } = e.notification.data;
  e.waitUntil((async () => {
    const [open] = await clients.matchAll({ type: "window", includeUncontrolled: true });
    if (!open) return clients.openWindow(page);
    await open.focus();
    return open.navigate(page);
  })());
});
