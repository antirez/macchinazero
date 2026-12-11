// Loaded as a blocking script in <head> so the saved theme is applied
// before the first paint. app.js is deferred and would run too late.
try { if (localStorage.getItem('theme') === 'dark') document.documentElement.dataset.theme = 'dark'; } catch {}
