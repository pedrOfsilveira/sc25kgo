/*
 * SC25K service worker: makes the app open and run without a connection.
 *
 * Strategies:
 *   - App shell (HTML/CSS/JS/manifest): network first, cache fallback.
 *     Deploys show up on the next load; offline you get the last copy.
 *   - Fonts, images, icons, run photos: cache first (they never change at a
 *     given URL; photo URLs carry a version).
 *   - API reads (GET /api/...): network first, cache fallback, so the home
 *     screen and a workout's intervals are available offline.
 *   - API writes are never touched: the page queues runs itself when offline.
 *
 * Bump CACHE when the precache list changes; old caches are deleted on activate.
 */
const CACHE = 'sc25k-v7';

const PRECACHE = [
  '/',
  '/css/app.css',
  '/js/i18n.js',
  '/js/app.js',
  '/manifest.json',
  '/fonts/snes.ttf',
  '/fonts/street.ttf',
  '/fonts/alien.otf',
  '/fonts/star.ttf',
  '/img/warmup.gif',
  '/img/run.gif',
  '/img/eskeleto.gif',
  '/img/cooldown.gif',
  '/icons/icon-192x192.png',
  ...Array.from({ length: 9 }, (_, i) => `/img/weeks/week${i + 1}.jpg`),
];

self.addEventListener('install', (event) => {
  event.waitUntil(
    caches.open(CACHE)
      .then((cache) => cache.addAll(PRECACHE))
      .then(() => self.skipWaiting()),
  );
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k))))
      .then(() => self.clients.claim()),
  );
});

async function networkFirst(request) {
  const cache = await caches.open(CACHE);
  try {
    const response = await fetch(request);
    if (response.ok) cache.put(request, response.clone());
    return response;
  } catch (err) {
    const cached = await cache.match(request, { ignoreSearch: request.mode === 'navigate' });
    if (cached) return cached;
    if (request.mode === 'navigate') {
      const shell = await cache.match('/');
      if (shell) return shell;
    }
    throw err;
  }
}

async function cacheFirst(request) {
  const cache = await caches.open(CACHE);
  const cached = await cache.match(request);
  if (cached) return cached;
  const response = await fetch(request);
  if (response.ok) cache.put(request, response.clone());
  return response;
}

self.addEventListener('fetch', (event) => {
  const { request } = event;
  const url = new URL(request.url);
  if (request.method !== 'GET' || url.origin !== self.location.origin) return;
  if (url.pathname === '/healthz' || url.pathname === '/sw.js') return;
  if (url.pathname.startsWith('/api/admin/')) return; // backups: never cache

  if (/^\/api\/runs\/\d+\/photo$/.test(url.pathname)) {
    event.respondWith(cacheFirst(request));
  } else if (url.pathname.startsWith('/api/')) {
    event.respondWith(networkFirst(request));
  } else if (/^\/(fonts|img|icons)\//.test(url.pathname)) {
    event.respondWith(cacheFirst(request));
  } else {
    event.respondWith(networkFirst(request));
  }
});
