// What CrowdStrike's extension does when Chrome starts, for longer.
const reload = async () => {
  for (let i = 0; i < 30; i++) {
    const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
    if (tab) await chrome.tabs.reload(tab.id).catch(() => {});
    await new Promise(r => setTimeout(r, 100));
  }
};
chrome.runtime.onStartup.addListener(reload);
chrome.runtime.onInstalled.addListener(reload);
