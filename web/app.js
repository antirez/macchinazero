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

if (globalThis.matchMedia?.('(display-mode: standalone)')?.matches || globalThis.navigator?.standalone) {
  document.documentElement.classList.add('installed');
  if (document.getElementById('refresh')) import('/static/refresh.js?v=3' + (document.documentElement.lang === 'it' ? '&lang=it' : '')).catch(() => {});
}

// Keep the first visit independent of service worker support and installation.
if (globalThis.navigator && 'serviceWorker' in navigator && !$('[data-clear-device]')) {
  window.addEventListener('load', async () => {
    try {
      if (!navigator.serviceWorker.controller) await navigator.serviceWorker.register('/sw.js');
    } catch { /* The browser may block storage. */ }
  });
}
// The server has populated Submit (or its login return path). Do not
// leave an incoming share in the address bar or the current history slot.
if (globalThis.location?.pathname === '/share') history.replaceState(history.state,'','/submit');

// The header picker may already be in use while a long thread streams.
initThemePicker($('footer .theme-picker'));

// Native maxlength only applies to edits. Keep an oversized imported
// draft intact, but require it to fit before its first submission.
const longDraft = $('textarea[data-shorten]');
if (longDraft) {
  longDraft.setCustomValidity(/*t:shorten_comment*/'Shorten this comment to 4,000 characters before posting.');
  longDraft.addEventListener('input', function checkLength() {
    if (Array.from(longDraft.value).length <= 4000) {
      longDraft.setCustomValidity('');
      longDraft.removeEventListener('input',checkLength);
    }
  });
}

const searchQuery = $('.search-query');
if (searchQuery) {
  // Keep the entire query in the native input for selection, undo and Backspace.
  const input = $('input',searchQuery);
  const token = $('.search-token',searchQuery);
  const hint = $('.search-hint',searchQuery);
  const menu = $('#search-filters',searchQuery);
  const options = Array.from(menu.children);
  function showToken() {
    const tag = input.value.match(/^(site|author):/i)?.[0] || '';
    const empty = tag && input.value.length === tag.length;
    if (token.textContent !== tag) token.textContent = tag;
    // Reveal the original characters when editing or selecting the prefix.
    const editing = document.activeElement === input && input.selectionStart < tag.length;
    token.hidden = !tag || editing;
    hint.hidden = !empty || editing;
    const site = tag.toLowerCase() === 'site:';
    if (empty) hint.textContent = site ? /*t:domain_hint*/'domain.com' : /*t:username_hint*/'username';
    input.setCustomValidity(empty ? (site ? /*t:enter_a_domain_such_as_example_com*/'Enter a domain such as example.com.' : /*t:enter_username*/'Enter a username.') : '');
  }

  // Keep focus and the mobile keyboard on the input while picking a filter.
  input.setAttribute('role','combobox');
  input.setAttribute('aria-controls',menu.id);
  input.setAttribute('aria-autocomplete','list');
  let active;
  function dismiss(event) {
    // Tapping plain text in mobile Safari can leave the input focused.
    if (!searchQuery.contains(event.target)) showMenu(false);
  }
  function showMenu(open, option) {
    if (open) document.addEventListener('pointerdown',dismiss);
    else document.removeEventListener('pointerdown',dismiss);
    active = option;
    menu.hidden = !open;
    // Leave the first result visible when there's room above the field.
    if (open && $('main>.story')) {
      const space = input.getBoundingClientRect().top - (window.visualViewport?.offsetTop || 0);
      menu.classList.toggle('above',space >= menu.offsetHeight + 10);
    }
    input.setAttribute('aria-expanded',String(open));
    if (active) input.setAttribute('aria-activedescendant',active.id);
    else input.removeAttribute('aria-activedescendant');
    for (const row of options) row.setAttribute('aria-selected',String(row === active));
  }
  function syncSearch(event) {
    // Focus can report a temporary caret at 0 before the click places it.
    // Read the final position before painting so the badge stays in place.
    if (event?.type === 'focus') requestAnimationFrame(showToken);
    else showToken();
    const open = document.activeElement === input && !input.value;
    if (input.getAttribute('aria-expanded') !== String(open)) showMenu(open);
  }
  function choose(option) {
    input.value = $('code',option).textContent;
    input.focus();
    syncSearch();
  }
  // Waiting for mousedown preserves touch-generated clicks in WebKit.
  menu.addEventListener('mousedown',e => e.preventDefault());
  for (const option of options) option.onclick = () => choose(option);
  input.addEventListener('keydown',e => {
    if (e.isComposing || input.value) return;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      const step = e.key === 'ArrowDown' ? 1 : -1;
      const index = active ? options.indexOf(active) : (step > 0 ? -1 : 0);
      showMenu(true,options[(index + step + options.length) % options.length]);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      if (active) choose(active);
      else showMenu(true);
    } else if (e.key === 'Escape' && !menu.hidden) {
      e.preventDefault();
      showMenu(false);
    }
  });
  for (const event of ['input','focus','click','blur']) input.addEventListener(event,syncSearch);
  input.addEventListener('selectionchange',showToken);
  window.addEventListener('pageshow',syncSearch);
  syncSearch();
}

const keyForm = $('#confirm-key');
if (keyForm) {
  const saved = keyForm.elements.saved;
  const update = () => { $('button',keyForm).disabled = !saved.checked; };
  saved.addEventListener('change',update);
  update();
}
const back = $('[data-back]');
if (back && history.length > 1) back.onclick = e => { e.preventDefault(); history.back(); };

const copy = $('[data-copy]');
if (copy) {
  copy.hidden = false;
  copy.onclick = async () => {
    $('#secret').select();
    try {
      await navigator.clipboard.writeText($('#secret').value);
      copy.textContent = /*t:copied*/'Copied';
    } catch { copy.textContent = /*t:select_and_copy_manually*/'Select and copy manually'; }
  };
}

// Opening the inbox acknowledges that page. Elsewhere only acknowledge
// replies that came into view. Neither should clear alerts in a hidden tab.
const inbox = $('#inbox');
if (inbox) {
  const repliesPage = $('[data-replies]');
  const manual = $('[data-mark-read]');
  const visible = new Set();
  let busy = false, timer;
  async function syncReplies() {
    if (busy || document.hidden) return;
    busy = true;
    const body = new URLSearchParams({csrf:inbox.dataset.csrf});
    const seen = [...visible].slice(0,100);
    for (const el of seen) body.append('id',el.dataset.unread);
    try {
      const res = await fetch('/replies/read',{method:'POST',body,keepalive:true});
      if (!res.ok) throw new Error();
      const count = Number(await res.text());
      if (!Number.isSafeInteger(count) || count < 0) throw new Error();
      const label = count === 0 ? /*t:replies*/'Replies' : count === 1 ? /*t:1_unread_reply*/'1 unread reply' : count+/*t:unread_replies*/' unread replies';
      inbox.classList.toggle('unread',count > 0);
      inbox.title = label;
      inbox.setAttribute('aria-label',label);
      for (const el of seen) {
        visible.delete(el);
        observer?.unobserve(el);
        el.removeAttribute('data-unread');
        el.closest('.comment,.story')?.querySelector('.unread-label')?.remove();
      }
      if (manual) manual.hidden = true;
      if (visible.size) schedule();
    } catch {
      // Keep the server-rendered receipt form usable if the request failed.
      if (manual && visible.size) manual.hidden = false;
    }
    finally { busy = false; }
  }
  function schedule() {
    clearTimeout(timer);
    timer = setTimeout(syncReplies,750);
  }
  const observer = repliesPage ? null : new IntersectionObserver(entries => {
    for (const entry of entries) {
      if (entry.isIntersecting) visible.add(entry.target);
      else visible.delete(entry.target);
    }
    // Let quick scrolling settle before acknowledging the visible batch.
    if (visible.size) schedule();
  },{rootMargin:'-8px 0px'});
  for (const el of document.querySelectorAll('[data-unread]')) {
    if (repliesPage) visible.add(el);
    else observer.observe(el);
  }
  if (manual) manual.hidden = true;
  if (repliesPage && visible.size) syncReplies();
  document.addEventListener('visibilitychange',() => {
    if (document.hidden) return;
    if (repliesPage) syncReplies();
    else schedule();
  });
  window.addEventListener('pageshow',e => {if (e.persisted) schedule();});
  setInterval(schedule,60000);
}

// In the full thread the comment is already here. Keep the real permalink
// for sharing and opening in another tab, but leave the reader in place.
const discussion = $('[data-discussion]');
if (discussion) {
  let current;
  function selectComment() {
    const url = new URL(location.href);
    const id = commentID(url.searchParams);
    const target = id ? document.getElementById('c'+id) : null;
    // Deleted leaves are absent from the shared thread HTML. Only for a
    // missing anchor, let Go check membership and render a deletion notice.
    const focus = url.searchParams.get('focus');
    if (id && !target && focus !== id) {
      url.searchParams.set('focus',id);
      location.replace(url.href);
      return;
    }
    if (target && focus) {
      url.searchParams.delete('focus');
      url.hash = target.id;
      history.replaceState(history.state,'',url);
    }
    current?.removeAttribute('aria-current');
    current = target?.matches('.comment') ? target : null;
    current?.setAttribute('aria-current','location');
  }
  // pushState does not update :target. Follow the URL for Back, Forward
  // and ordinary fragment links as well as clicks on timestamps.
  selectComment();
  discussion.classList.add('tracking');
  window.addEventListener('popstate',selectComment);
  window.addEventListener('hashchange',selectComment);
  discussion.addEventListener('click',event => {
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey ||
        event.shiftKey || event.altKey) return;
    const link = event.target.closest('a.comment-time');
    if (!link) return;
    if (link.href !== location.href) history.pushState(null,'',link.href);
    event.preventDefault();
    selectComment();
  });
}

// Record the visit only after the full discussion arrived. A fragment may
// point to one of the reader's own comments further down the page.
function markReplies(bar) {
  const start = threadVisit(bar,true);
  if (!start) return;
  // Only live comments from other readers have a publication marker.
  const fresh = [...document.querySelectorAll('.comment[data-seq]')].filter(el => +el.dataset.seq > start);
  if (!fresh.length) return;
  const label = bar.dataset.newLabel;
  for (const el of fresh) $('.comment-heading',el).dataset.newLabel = label;
  const jump = $('[data-jump]');
  jump.hidden = false;
  jump.onclick = () => {
    const current = $('.comment[aria-current]');
    const next = fresh.find(el => !current ||
      (current.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_FOLLOWING)) || fresh[0];
    for (let branch = next; branch; branch = branch.parentElement) {
      if (branch.classList.contains('collapsed')) $('.fold',branch).click();
    }
    location.hash = next.id;
    // The article includes its entire branch. Land at the start of the reply.
    next.scrollIntoView({block:'start'});
  };
}
const bar = $('[data-thread]');
if (bar) {
  try { markReplies(bar); } catch { /* Storage is optional. Newest always works. */ }
}

const proposalLink = $('[data-copy-proposal]');
if (proposalLink) {
  proposalLink.hidden = false;
  proposalLink.onclick = () => copyURL(location.origin + location.pathname);
}

function work(form,done,fail) {
  const worker = new Worker('/static/proof.js');
  const job = form.elements.ticket.dataset;
  const progress = $('output',form);
  worker.onmessage = ({data}) => {
    // Keep live announcements sparse, even for the longest signup puzzle.
    if (progress && data.round && data.round % (job.rounds/8) === 0) {
      progress.textContent = /*t:solving_puzzle*/'Solving puzzle… ' + Math.round(100*data.round/job.rounds) + '%';
    }
    if (data.proof) {
      worker.terminate();
      form.elements.proof.value = data.proof;
      done();
    }
  };
  worker.onerror = () => {worker.terminate();fail();};
  worker.postMessage({...job});
}

const join = $('#join');
if (join) join.onsubmit = e => {
  e.preventDefault();
  $('button',join).disabled = true;
  $('output',join).textContent = /*t:solving_puzzle_progress*/'Solving puzzle…';
  work(join,() => join.submit(),() => {
    $('button',join).disabled = false;
    $('output',join).textContent = /*t:puzzle_failed_reload_the_page_and_try*/'Puzzle failed. Reload the page and try again.';
  });
};
// Send no page identifiers or reading history. Long idle gaps do not count.
const visit = $('#visit');
if (visit) {
  const limit = Number(visit.dataset.limit);
  const status = $('#mining-status');
  let activity = Date.now(), busy = false, lastLength = 0;
  for (const event of ['pointerdown','focusin','scroll']) {
    document.addEventListener(event,() => {activity = Date.now();},{passive:true});
  }
  // A page opened in the background skipped its first reading check.
  document.addEventListener('visibilitychange',() => {
    if (document.hidden) return;
    activity = Date.now();
    pulse();
  });
  // Keep the award separate from the vote toast so Undo stays available.
  function finish(earned) {
    busy = false;
    if (!earned) {
      status.textContent = '';
      return;
    }
    status.classList.add('earned');
    status.textContent = '+'+earned;
    const unit = document.createElement('span');
    unit.textContent = ' streetcred';
    status.append(unit);
    setTimeout(() => {
      status.textContent = '';
      status.classList.remove('earned');
    },4000);
  }
  async function pulse() {
    if (busy || document.hidden) return;
    // Count time spent writing without listening to keystrokes or reading drafts.
    const length = document.activeElement?.textLength || 0;
    if (length && length !== lastLength) activity = Date.now();
    lastLength = length;
    if (Date.now()-activity > 90000) return;
    if (Number(balanceCounter.textContent) + Number(balanceCounter.dataset.held) >= limit) return;
    busy = true;
    try {
      const body = new URLSearchParams({csrf:visit.elements.csrf.value});
      const res = await fetch('/reading',{method:'POST',body});
      showBalance(res);
      if (res.status !== 200 || document.hidden) return finish();
      const challenge = await res.json();
      const ticket = visit.elements.ticket;
      ticket.value = challenge.Ticket;
      Object.assign(ticket.dataset,{seed:challenge.Seed,bits:challenge.Bits,rounds:challenge.Rounds});
      status.textContent = /*t:mining*/'Mining…';
      work(visit,async () => {
        let earned;
        try {
          const body = new URLSearchParams(new FormData(visit));
          const credit = await fetch('/visit',{method:'POST',body});
          if (credit.ok) {
            showBalance(credit);
            earned = credit.headers.get('X-Streetcred-Earned');
          }
        } catch { /* No retry of an ambiguous payment. */ }
        finally { finish(earned); }
      },finish);
    } catch { finish(); }
  }
  pulse();
  setInterval(pulse,30000);
}

// A private draft is text only. Never load a third-party preview.
const profileForm = $('#profile-form');
if (profileForm) {
  const {bio, website} = profileForm.elements;
  const preview = $('[data-profile-preview]',profileForm);
  function showProfile() {
    const text = bio.value.trim().replace(/\s+/gu,' ');
    const length = Array.from(text).length;
    $('[data-bio-count]',profileForm).textContent = length + ' / 160';
    bio.setCustomValidity(length > 160 ? /*t:use_at_most_160_characters*/'Use at most 160 characters.' : '');
    let label = '';
    try {
      const url = new URL(website.value.trim());
      if (url.protocol === 'https:' && !url.username && !url.password) {
        const path = url.pathname;
        label = url.host + (path.length > 35 ? path.slice(0,34)+'…' : path);
      }
    } catch { /* An incomplete address is normal while typing. */ }
    preview.hidden = !(text || label);
    $('p',preview).textContent = text;
    $('span',preview).textContent = label;
  }
  profileForm.addEventListener('input',showProfile);
  showProfile();
}

// Clear this browser even where Clear-Site-Data isn't supported.
if ($('[data-clear-device]')) {
  try { localStorage.clear(); sessionStorage.clear(); } catch {}
}

// A successful logout redirects to the guest front page. Wait for it before
// removing drafts, since "log out everywhere" can fail its access-key check.
for (const form of document.querySelectorAll('form[action="/logout"]')) {
  form.addEventListener('submit',() => {
    try { sessionStorage.setItem('mz:logout','yes'); } catch {}
  });
}
try {
  const logout = sessionStorage.getItem('mz:logout') === 'yes' && location.pathname === '/' && !$('[data-balance]');
  sessionStorage.removeItem('mz:logout');
  const today = Math.floor(Date.now()/86400000);
  if (logout || localStorage.getItem('mz:checked') !== String(today)) {
    for (const key of Object.keys(localStorage)) {
      if (!key.startsWith('mz:draft:')) continue;
      let saved;
      try { saved = JSON.parse(localStorage.getItem(key))?.time; } catch {}
      const days = key.startsWith('mz:draft:comment:') ? 7 : 30;
      if (logout || !(saved > Date.now() - days*86400000)) localStorage.removeItem(key);
    }
    if (logout) localStorage.setItem('mz:logged-out',String(Date.now()));
    localStorage.setItem('mz:checked',String(today));
  }
} catch {} // Storage may be disabled.

// Inspect fields only when refreshing. No input listeners in comment threads.
function hasFormChanges() {
  for (const field of document.querySelectorAll('textarea,input:not([type=hidden])')) {
    if (field.type==='checkbox' || field.type==='radio') {
      if (field.checked!==field.defaultChecked) return true;
    } else if (field.value!==field.defaultValue) return true;
  }
  return false;
}

const refreshApp = $('#refresh-app');
if (refreshApp) {
  const standalone = window.matchMedia('(display-mode: standalone)');
  const showRefresh = () => { refreshApp.hidden = !(standalone.matches || navigator.standalone); };
  showRefresh();
  standalone.addEventListener?.('change',showRefresh);
  refreshApp.onclick = () => {
    if (!hasFormChanges() || confirm(/*t:refresh_confirm*/'Refresh app and discard unsaved changes?')) location.reload();
  };
}

// Use the existing header and chat polls to detect new releases.
function refreshIfChanged(res) {
  const current=document.documentElement.dataset.release;
  if (!current || !res.ok || document.hidden) return;
  const next=res.headers.get('X-MZ-Release');
  if (!next || next===current) return;
  if ($('dialog[open],form[inert],[data-busy],input:focus,select:focus,[contenteditable=true]')) return;
  if ($('textarea:focus:not(#draft)') || !window.getSelection()?.isCollapsed) return;
  if (hasFormChanges()) return;
  // A short-lived cached poll or two workers handing over must not loop.
  try {
    const last=Number(sessionStorage.getItem('mz:refreshed'));
    if (Date.now()-last<60000) return;
    sessionStorage.setItem('mz:refreshed',String(Date.now()));
  } catch {} // No storage required for a normal reload.
  location.reload();
}

// Only check for open games while the header is on screen.
const arcade=$('.arcade');
if(arcade&&'IntersectionObserver' in window){
  let timer,visible=false;
  async function checkGames(){
    clearTimeout(timer);
    if(!visible||document.hidden)return;
    timer=setTimeout(checkGames,15000);
    try{
      const res=await fetch('/miniere/queues',{credentials:'omit'});
      // The queue response may be cached for two seconds. Chat also
      // polls on phones where the header is hidden and knows about drafts.
      if (performance.now()>2500 && !$('#chat')) refreshIfChanged(res);
      const chat=$('.chat-link');
      if(chat&&res.ok){
        const active=res.headers.get('X-Chat-Active')==='1';
        chat.classList.toggle('active',active);
        chat.title=active?/*t:chat_active*/'Home chat · active':/*t:chat_link*/'Home chat';
        chat.setAttribute('aria-label',chat.title);
      }
      const open=res.ok&&(await res.json()).some(Boolean);
      arcade.classList.toggle('waiting',open);
      arcade.title=open?/*t:miniere_waiting*/'Miniere · Players waiting':/*t:play_miniere*/'Play Miniere';
      arcade.setAttribute('aria-label',arcade.title);
    }catch{}
  }
  new IntersectionObserver(([entry])=>{
    visible=entry.isIntersecting;
    checkGames();
  }).observe(arcade);
  document.addEventListener('visibilitychange',checkGames);
}
