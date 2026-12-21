// Shared by the site and the self-contained offline page, before first paint.
const siteTheme = (() => {
  const system = window.matchMedia?.('(prefers-color-scheme: dark)');
  const root = document.documentElement;
  const scheme = document.querySelector('meta[name=color-scheme]');
  // Without scripts the two media queries follow the device. Once running,
  // use a single color so an explicit choice can override either query.
  const [color, darkColor] = document.querySelectorAll('meta[name=theme-color]');
  const colors = {light:color.content, dark:darkColor.content};
  const listeners = [];
  let mode = 'system';

  function apply() {
    const dark = mode === 'system' ? system?.matches : mode === 'dark';
    root.dataset.theme = scheme.content = dark ? 'dark' : 'light';
    color.content = colors[scheme.content];
    for (const update of listeners) update(mode, scheme.content);
  }
  function restore() {
    try {
      const saved = localStorage.getItem('theme');
      mode = saved === 'light' || saved === 'dark' ? saved : 'system';
    } catch { /* Keep the current choice if storage is blocked. */ }
    apply();
  }
  restore();
  color.removeAttribute('media');
  darkColor.remove();
  system?.addEventListener?.('change', () => { if (mode === 'system') apply(); });
  window.addEventListener('storage', event => {
    if (event.key === 'theme' || event.key === null) restore();
  });
  window.addEventListener('pageshow', event => { if (event.persisted) restore(); });

  return {
    subscribe(update) {
      listeners.push(update);
      update(mode, scheme.content);
    },
    select(choice) {
      mode = choice;
      apply();
      try {
        if (mode === 'system') localStorage.removeItem('theme');
        else localStorage.setItem('theme', mode);
      } catch { /* The choice still works for this page. */ }
    }
  };
})();
