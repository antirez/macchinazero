// Start the network request while the browser wakes the worker.
self.addEventListener('activate', event => {
  event.waitUntil((async () => {
    try {
      await self.registration.navigationPreload?.enable();
    } catch { /* Fetch directly if preloading is unavailable. */ }
    await self.clients.claim();
  })());
});

self.addEventListener('fetch', event => {
  const request = event.request;
  if (request.method !== 'GET' || request.mode !== 'navigate' ||
      request.destination !== 'document' || new URL(request.url).origin !== self.location.origin) return;

  event.respondWith((async () => {
    try {
      // Preserve redirects and HTTP errors. Only a failed connection needs a fallback.
      return await event.preloadResponse || await fetch(request);
    } catch {
      return new Response(offlineHTML, {
        status: 503,
        headers: {
          'Content-Type': 'text/html; charset=utf-8',
          'Content-Language': offlineLanguage,
          'Cache-Control': 'no-store',
          'Content-Security-Policy': offlinePolicy,
          'Cross-Origin-Opener-Policy': 'same-origin',
          'Referrer-Policy': 'no-referrer'
        }
      });
    }
  })());
});
