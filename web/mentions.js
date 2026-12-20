'use strict';

// Optional @username autocomplete for post and comment textareas. Typing
// still works without this script or without suggestions.
(() => {
  const fields = document.querySelectorAll('textarea[name="text"]:not([readonly]):not([disabled])');
  if (!fields.length) return;

  const menu = document.createElement('div');
  menu.id = 'mention-menu';
  menu.className = 'mention-menu';
  menu.setAttribute('role','listbox');
  menu.setAttribute('aria-label','Mention suggestions');
  menu.hidden = true;
  document.body.append(menu);

  let active = null, options = [], selected = -1, timer, request;

  const word = /[A-Za-z0-9_]/;

  function token(area) {
    const {value, selectionStart, selectionEnd} = area;
    if (selectionStart !== selectionEnd) return null;
    let start = selectionStart;
    while (start > 0 && word.test(value[start-1])) start--;
    if (start === 0 || value[start-1] !== '@') return null;
    const at = start - 1;
    const before = value.slice(Math.max(0, at-3), at);
    if (/[\p{L}\p{M}\p{N}_@\\]$/u.test(before)) return null;
    let end = selectionStart;
    while (end < value.length && word.test(value[end])) end++;
    return {area, start:at, end, prefix:value.slice(start, selectionStart).toLowerCase()};
  }

  function close() {
    clearTimeout(timer);
    request?.abort();
    request = undefined;
    options = [];
    selected = -1;
    menu.hidden = true;
    menu.replaceChildren();
    if (active) {
      active.removeAttribute('aria-activedescendant');
      active.setAttribute('aria-expanded','false');
    }
    active = null;
  }

  function highlight() {
    for (const [i, option] of options.entries()) {
      option.setAttribute('aria-selected',String(i === selected));
    }
    if (active) {
      const current = options[selected];
      if (current) active.setAttribute('aria-activedescendant',current.id);
      else active.removeAttribute('aria-activedescendant');
    }
  }

  function position(area) {
    const rect = area.getBoundingClientRect();
    const width = Math.min(Math.max(rect.width,180),260);
    const left = Math.max(8,Math.min(rect.left,document.documentElement.clientWidth - width - 8));
    menu.style.width = width + 'px';
    menu.style.left = left + 'px';
    menu.style.top = (rect.bottom + 4) + 'px';
    const height = menu.offsetHeight;
    if (rect.bottom + height + 12 > window.innerHeight && rect.top > height + 8) {
      menu.style.top = Math.max(8,rect.top - height - 4) + 'px';
    }
  }

  function choose(index) {
    const area = active, option = options[index];
    if (!area || !option) return;
    const current = token(area);
    if (!current) return setTimeout(close,0);
    const name = option.dataset.name;
    const next = area.value[current.end] || '';
    const space = next === '' || !/[\s.,;:!?)]/.test(next) ? ' ' : '';
    area.setRangeText('@'+name+space,current.start,current.end,'end');
    area.dispatchEvent(new Event('input',{bubbles:true}));
    area.focus();
    close();
  }

  function show(area, names) {
    if (!names.length) {
      close();
      return;
    }
    active = area;
    options = names.map((name, index) => {
      const option = document.createElement('div');
      option.id = 'mention-option-' + index;
      option.className = 'mention-option';
      option.setAttribute('role','option');
      option.dataset.name = name;
      const mark = document.createElement('span');
      mark.textContent = '@' + name;
      option.append(mark);
      return option;
    });
    selected = 0;
    menu.replaceChildren(...options);
    menu.hidden = false;
    area.setAttribute('aria-expanded','true');
    highlight();
    position(area);
  }

  async function suggest(area) {
    const current = token(area);
    if (!current || current.prefix.length < 2 || current.prefix.length > 16 ||
        !/^[a-z0-9][a-z0-9_]*$/.test(current.prefix)) return close();
    const controller = new AbortController();
    request = controller;
    try {
      const res = await fetch('/mentions/suggest?q=' + encodeURIComponent(current.prefix),
        {signal:controller.signal, headers:{Accept:'application/json'}});
      if (!res.ok) throw new Error();
      const data = await res.json();
      if (request !== controller || document.activeElement !== area) return;
      const now = token(area);
      if (!now || now.start !== current.start || now.prefix !== current.prefix) return;
      show(area, Array.isArray(data.users) ? data.users.filter(name => typeof name === 'string') : []);
    } catch (error) {
      if (error.name !== 'AbortError' && request === controller) close();
    }
  }

  function schedule(area) {
    clearTimeout(timer);
    request?.abort();
    const current = token(area);
    if (!current || current.prefix.length < 2) return close();
    if (active && active !== area) close();
    timer = setTimeout(() => suggest(area),120);
  }

  function move(step) {
    if (!options.length) return;
    selected = (selected + step + options.length) % options.length;
    highlight();
  }

  for (const area of fields) {
    area.setAttribute('role','combobox');
    area.setAttribute('aria-autocomplete','list');
    area.setAttribute('aria-controls',menu.id);
    area.setAttribute('aria-expanded','false');
    area.addEventListener('input',() => schedule(area));
    area.addEventListener('focus',() => schedule(area));
    area.addEventListener('blur',() => { if (active === area) close(); });
    area.addEventListener('keyup',event => {
      if (['ArrowLeft','ArrowRight','Home','End'].includes(event.key)) schedule(area);
    });
    area.addEventListener('click',() => schedule(area));
    area.addEventListener('keydown',event => {
      if (active !== area || event.isComposing || event.keyCode === 229) return;
      if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
        event.preventDefault();
        move(event.key === 'ArrowDown' ? 1 : -1);
      } else if (event.key === 'Enter' || event.key === 'Tab') {
        if (event.shiftKey) return;
        if (!options.length) return;
        event.preventDefault();
        choose(selected);
      } else if (event.key === 'Escape') {
        event.preventDefault();
        close();
      }
    });
  }

  menu.addEventListener('mousedown',event => event.preventDefault());
  menu.addEventListener('click',event => {
    const option = event.target.closest('[role="option"]');
    if (option) choose(options.indexOf(option));
  });
  window.addEventListener('scroll',event => {
    if (!menu.hidden && !menu.contains(event.target)) close();
  },true);
  window.addEventListener('resize',() => { if (!menu.hidden) close(); });
  window.addEventListener('pageshow',close);
})();
