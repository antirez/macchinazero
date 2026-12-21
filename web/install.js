'use strict';

// Apple reads these links when adding the site to the Home Screen, so
// include Safari tabs too. Advertise just this screen's two orientations.
if (typeof globalThis.navigator?.standalone === 'boolean') {
  const sizes = /*launch-sizes*/[];
  const w = Math.round(Math.min(screen.width, screen.height) * devicePixelRatio);
  const h = Math.round(Math.max(screen.width, screen.height) * devicePixelRatio);
  for (const [orientation, size] of [['portrait', w+'x'+h], ['landscape', h+'x'+w]]) {
    if (!sizes.includes(size)) continue;
    const link = document.createElement('link');
    link.rel = 'apple-touch-startup-image';
    link.media = '(orientation: ' + orientation + ')';
    link.href = '/static/launch/' + size + '.png';
    document.head.append(link);
  }
}

const installButton = document.getElementById('install');
if (globalThis.matchMedia?.('(display-mode: standalone)')?.matches || globalThis.navigator?.standalone) {
  document.documentElement.classList.add('installed');
  if (document.getElementById('refresh')) import('/static/refresh.js?v=3' + (document.documentElement.lang === 'it' ? '&lang=it' : '')).catch(() => {});
} else if (installButton && window.isSecureContext) {
  // Only expose a native prompt when the browser has actually offered one.
  // Safari provides manual installation through its Share menu.
  if (navigator.standalone === false) {
    installButton.hidden = false;
    installButton.onclick = () => document.getElementById('install-help').showModal();
  }
  function hideInstall() {
    installButton.hidden = true;
    installButton.onclick = null;
  }
  window.addEventListener('beforeinstallprompt',event => {
    event.preventDefault();
    installButton.hidden = false;
    installButton.onclick = async () => {
      hideInstall();
      try { await event.prompt(); } catch { /* The prompt may have expired. */ }
    };
  });
  window.addEventListener('appinstalled',hideInstall);
}

// Keep the first visit independent of service worker support and installation.
if (globalThis.navigator && 'serviceWorker' in navigator && !document.querySelector('[data-clear-device]')) {
  window.addEventListener('load', async () => {
    try {
      if (!navigator.serviceWorker.controller) await navigator.serviceWorker.register('/sw.js');
    } catch { /* The browser may block storage. */ }
  });
}
