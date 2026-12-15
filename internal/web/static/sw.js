// Service worker Zybi CRM: приложение ставится на телефон, при пропаже сети
// показывается понятная страница «нет интернета». Данные не кэшируются —
// всегда показываются актуальные суммы с сервера.
const CACHE = 'zybi-v1';
const OFFLINE = '/static/offline.html';
const PRECACHE = [OFFLINE, '/static/icons/icon-192.png', '/static/icons/favicon.svg'];

self.addEventListener('install', (event) => {
  event.waitUntil(caches.open(CACHE).then((c) => c.addAll(PRECACHE)).then(() => self.skipWaiting()));
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k))))
      .then(() => self.clients.claim())
  );
});

self.addEventListener('fetch', (event) => {
  const req = event.request;
  if (req.method !== 'GET') return;
  const url = new URL(req.url);
  if (url.origin !== self.location.origin) return;

  // Страницы — всегда из сети; без сети — страница «нет интернета».
  if (req.mode === 'navigate') {
    event.respondWith(fetch(req).catch(() => caches.match(OFFLINE)));
    return;
  }
  // Стили, скрипты, иконки: из сети, копия — на случай пропажи сети.
  if (url.pathname.startsWith('/static/')) {
    event.respondWith(
      fetch(req)
        .then((res) => {
          if (res.ok) {
            const copy = res.clone();
            caches.open(CACHE).then((c) => c.put(req, copy));
          }
          return res;
        })
        .catch(() => caches.match(req))
    );
  }
});
