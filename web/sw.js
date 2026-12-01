// sw.js は通知のクリックを受けて herdr のペインに移動する Service Worker。
// 通知を出したページがリロードなどでなくなっていても動くよう、クリックはページではなくここで受ける。
// ここで処理すれば、Chrome がサイトを新しいウインドウで開くことはない。

self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", e => e.waitUntil(self.clients.claim()));

self.addEventListener("notificationclick", e => {
  e.notification.close();
  const pane = e.notification.data && e.notification.data.pane;
  if (!pane) return;
  e.waitUntil((async () => {
    try {
      const res = await fetch(`/api/sessions/${encodeURIComponent(pane)}/focus`, {method: "POST"});
      if (!res.ok) throw new Error(String(res.status));
    } catch (_) {
      await self.registration.showNotification("ペインに移動できませんでした", {body: "hitsujiban の画面から移動してください"});
    }
  })());
});
