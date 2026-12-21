// Keep editing native (selection, IME, line wrapping and form submission).
// One list for the entire document, with a paint-only mirror for each draft
// that actually contains a mention.
(() => {
  const selector = 'textarea[name=text]';
  const viewer = document.querySelector('.login[href="/account"] > span')?.textContent;
  const list = document.createElement('ul');
  list.id = 'mention-options';
  list.role = 'listbox';
  const {label,communityLabel,communities} = document.currentScript.dataset;
  const communityNames = communities ? communities.split(' ') : [];
  list.hidden = true;
  document.body.append(list);

  // Skip code and URLs before looking for tags, as in format.go.
  // An unfinished inline code span also suppresses completion while typing.
  const tokens = /\\`|`[^`\n]*(?:`|$)|\[[^\[\]]+\]\(https?:\/\/\S+\)|https?:\/\/\S+|[us]\/(?:[a-zA-Z0-9]\w*)?|@[a-zA-Z0-9]\w*|#[A-Za-z]\w*/gu;
  function spans(text) {
    const found = [];
    if (!/[us]\/|[@#]/.test(text)) return found;
    let offset = 0, fenced = false;
    for (const line of text.split('\n')) {
      if (fenced) fenced = line.trim() !== '```';
      else if (line.startsWith('```')) fenced = line.length < 6 || !line.endsWith('```');
      else if (!line.startsWith('    ')) {
        for (const match of line.matchAll(tokens)) {
          const raw = match[0], alias = raw[0] === '@' || raw[0] === '#';
          const community = raw[0] === 's' || raw[0] === '#';
          if (!alias && !community && raw[0] !== 'u') continue;
          const before = line[match.index-1], end = match.index+raw.length;
          const quoted = !alias && match.index === 1 && before === '>';
          if (before && !quoted && !/\p{White_Space}/u.test(before) && (alias || !'([{"\'“‘«*'.includes(before))) continue;
          if (/^(?:[\/@-]|\.?[_\p{L}\p{N}\p{M}])/u.test(line.slice(end))) continue;
          const name = raw.slice(alias ? 1 : 2).toLowerCase();
          if (community ? name.length > 20 || name.includes('_') : name.length > 16) continue;
          found.push({start:offset+match.index,end:offset+end,name,alias,prefix:community ? 's/' : 'u/'});
        }
      }
      offset += line.length+1;
    }
    return found;
  }

  const mirrors = new WeakMap();
  function align(field) {
    const mirror = mirrors.get(field);
    if (!mirror) return;
    const style = getComputedStyle(field);
    for (const key of ['fontFamily','fontSize','fontWeight','lineHeight','letterSpacing','wordSpacing','tabSize','textAlign','direction','padding']) {
      mirror.style[key] = style[key];
    }
    mirror.style.left = field.offsetLeft+field.clientLeft+'px';
    mirror.style.top = field.offsetTop+field.clientTop+'px';
    mirror.style.width = field.clientWidth+'px';
    mirror.style.height = field.clientHeight+'px';
    mirror.scrollTo(field.scrollLeft,field.scrollTop);
  }
  const resize = new ResizeObserver(entries => {
    for (const entry of entries) align(entry.target);
    position();
  });

  function paint(field, found) {
    let mirror = mirrors.get(field);
    if (!found.length) {
      if (mirror) {
        resize.unobserve(field);
        mirrors.delete(field);
        mirror.remove();
      }
      return;
    }
    if (!mirror) {
      mirror = document.createElement('span');
      mirror.className = 'mention-mirror';
      mirror.setAttribute('aria-hidden','true');
      if (getComputedStyle(field.parentElement).position === 'static') field.parentElement.classList.add('mention-host');
      field.after(mirror);
      mirrors.set(field,mirror);
      resize.observe(field);
    }
    const text = field.value, content = document.createDocumentFragment();
    let last = 0;
    for (const span of found) {
      span.mark = document.createElement('mark');
      span.mark.textContent = text.slice(span.start,span.end);
      content.append(text.slice(last,span.start),span.mark);
      last = span.end;
    }
    content.append(text.slice(last),'\u200b');
    mirror.replaceChildren(content);
    align(field);
  }

  let active, selected, participants;
  function close() {
    if (!active) return;
    active.field.removeAttribute('aria-controls');
    active.field.removeAttribute('aria-activedescendant');
    active.field.removeAttribute('aria-autocomplete');
    active = null;
    list.hidden = true;
  }
  function position() {
    if (!active || list.hidden) return;
    const lines = active.mark.getClientRects(), rect = lines[lines.length-1];
    const box = active.field.getBoundingClientRect();
    if (!rect || rect.bottom < box.top || rect.top > box.bottom) return close();
    const view = window.visualViewport;
    const left = view?.offsetLeft || 0, top = view?.offsetTop || 0;
    const right = left+(view?.width || innerWidth), bottom = top+(view?.height || innerHeight);
    const above = rect.top-top, below = bottom-rect.bottom;
    if (above <= 0 || below <= 0) return close();
    list.style.maxHeight = Math.max(0,Math.max(above,below)-16)+'px';
    const up = below < list.offsetHeight+12 && above > below;
    list.style.top = (up ? rect.top-list.offsetHeight-6 : rect.bottom+6)+'px';
    list.style.left = Math.max(left+6,Math.min(rect.left,right-list.offsetWidth-8))+'px';
  }
  function show(names) {
    if (!names.length) return;
    list.setAttribute('aria-label',active.prefix === 's/' ? communityLabel : label);
    const options = names.slice(0,5).map((name,i) => {
      const row = document.createElement('li');
      row.role = 'option';
      row.id = 'mention-option-'+i;
      row.dataset.name = name;
      row.textContent = active.prefix+name;
      return row;
    });
    active.field.setAttribute('aria-controls',list.id);
    active.field.setAttribute('aria-autocomplete','list');
    list.replaceChildren(...options);
    list.hidden = false;
    list.scrollTop = 0;
    selected = -1;
    position();
  }
  function suggest(field, span) {
    active = {...span,field};
    if (span.prefix === 's/') {
      show(communityNames.filter(name => name.startsWith(span.name)));
      return;
    }
    const names = new Set();
    function add(name) {
      if (name && name !== viewer && name.startsWith(span.name)) names.add(name);
    }
    // A reply target comes first, then the original poster and the other
    // public bylines on this thread. Never infer anonymous identities.
    const author = 'a.author[href^="/u/"]';
    add(field.closest('.comment-row')?.querySelector('.comment-heading '+author)?.pathname.slice(3));
    if (document.querySelector('.lead')) {
      participants ??= new Set(Array.from(document.querySelectorAll('.lead '+author+', .comments .comment-heading '+author),a => a.pathname.slice(3)));
      for (const name of participants) {
        add(name);
        if (names.size === 5) break;
      }
    }
    show([...names]);
  }
  function update(field, typing) {
    if (!field.matches(selector)) return;
    close();
    const found = spans(field.value);
    const span = field.selectionStart === field.selectionEnd && found.find(s => s.end === field.selectionStart);
    if (typing && span?.alias && (field.maxLength < 0 || field.value.length < field.maxLength)) {
      field.setRangeText(span.prefix,span.start,span.start+1,'preserve');
      return update(field,false);
    }
    paint(field,found);
    if (span && document.activeElement === field) suggest(field,span);
  }
  function choose(row) {
    const {field,start,end} = active;
    const text = active.prefix+row.dataset.name;
    const room = field.maxLength < 0 ? Infinity : field.maxLength-field.value.length+end-start;
    if (text.length > room) return close();
    field.setRangeText(text+(end === field.value.length && room > text.length ? ' ' : ''),start,end,'end');
    field.dispatchEvent(new Event('input',{bubbles:true}));
    close();
  }
  list.addEventListener('pointerdown',e => e.preventDefault());
  list.addEventListener('click',e => {
    if (active && e.target.role === 'option') choose(e.target);
  });
  document.addEventListener('keydown',e => {
    if (!active || e.isComposing || e.target !== active.field) return;
    if (e.key === 'Escape') {
      e.preventDefault();
      close();
    } else if (!list.hidden && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
      e.preventDefault();
      const rows = list.children;
      if (selected >= 0) rows[selected].ariaSelected = 'false';
      selected = e.key === 'ArrowDown' ? (selected+1)%rows.length : (selected <= 0 ? rows.length : selected)-1;
      const row = rows[selected];
      row.ariaSelected = 'true';
      active.field.setAttribute('aria-activedescendant',row.id);
      row.scrollIntoView({block:'nearest',behavior:'instant'});
    } else if (!list.hidden && selected >= 0 && (e.key === 'Enter' || e.key === 'Tab')) {
      e.preventDefault();
      choose(list.children[selected]);
    } else if (['ArrowLeft','ArrowRight','Home','End','Tab','Enter'].includes(e.key)) close();
  });
  document.addEventListener('input',e => { if (!e.isComposing) update(e.target,true); },true);
  document.addEventListener('compositionend',e => update(e.target,true));
  document.addEventListener('click',e => update(e.target,false));
  document.addEventListener('selectionchange',() => {
    if (active && (active.field.selectionStart !== active.end || active.field.selectionEnd !== active.end)) close();
  });
  document.addEventListener('focusout',e => { if (active?.field === e.target) close(); });
  document.addEventListener('scroll',e => {
    const mirror = mirrors.get(e.target);
    if (mirror) mirror.scrollTo(e.target.scrollLeft,e.target.scrollTop);
    if (active && e.target !== list && !e.target.classList?.contains('mention-mirror')) position();
  },true);
  window.visualViewport?.addEventListener('resize',position);
  window.visualViewport?.addEventListener('scroll',position);
  // Restoring a comment should paint its tags without opening suggestions.
  document.addEventListener('draftrestored',e => paint(e.target,spans(e.target.value)));
  // The expanded writer restores and discards local drafts programmatically.
  document.getElementById('writing')?.addEventListener('balance',e => {
    for (const field of e.target.querySelectorAll(selector)) paint(field,spans(field.value));
  });
  document.addEventListener('reset',e => requestAnimationFrame(() => {
    for (const field of e.target.querySelectorAll(selector)) update(field,false);
  }));
  for (const field of document.querySelectorAll('textarea[data-draft],#edit-comment textarea[name=text],#story-text')) {
    if (field.value) update(field,false);
  }
})();
