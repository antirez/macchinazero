(() => {
  const box = document.getElementById('from-communities');
  const key = 'home-communities-folded';
  try { box.open = localStorage.getItem(key) !== '1'; } catch {}
  // The initial open attribute and the restore above also queue a toggle.
  let open = box.open;
  box.addEventListener('toggle', () => {
    if (open === box.open) return;
    open = box.open;
    try {
      if (open) localStorage.removeItem(key);
      else localStorage.setItem(key, '1');
    } catch {}
    if (open) box.scrollIntoView({block:'nearest'});
  });
})();
