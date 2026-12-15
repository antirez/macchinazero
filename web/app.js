'use strict';

const $ = (selector, root = document) => root.querySelector(selector);
const theme = $('[data-theme-toggle]');
if (theme) {
  // The head script applies the saved theme before the first paint.
  const root = document.documentElement;
  const updateLabel = () => { theme.textContent = root.dataset.theme === 'dark' ? 'Light mode' : 'Dark mode'; };
  updateLabel();
  theme.hidden = false;
  theme.onclick = () => {
    root.dataset.theme = root.dataset.theme === 'dark' ? 'light' : 'dark';
    $('meta[name=color-scheme]').content = root.dataset.theme;
    $('meta[name=theme-color]').content = getComputedStyle(root).getPropertyValue('--outer').trim();
    updateLabel();
    try { localStorage.setItem('theme',root.dataset.theme); } catch {}
  };
}
// A native disclosure keeps all destinations usable without JavaScript.
const communities = $('.community-menu');
if (communities) {
  // Reveal the current community without scrolling the page underneath.
  communities.addEventListener('toggle', () => {
    if (!communities.open) return;
    const list = $('.subscriptions', communities);
    const current = $('[aria-current]', list);
    if (current) list.scrollTop = current.offsetTop - (list.clientHeight - current.offsetHeight) / 2;
  });
  function closeOutside(event) {
    if (communities.open && !communities.contains(event.target)) communities.open = false;
  }
  document.addEventListener('click', closeOutside);
  document.addEventListener('focusin', closeOutside);
  communities.addEventListener('keydown', event => {
    if (event.key === 'Escape' && communities.open) {
      communities.open = false;
      $('summary', communities).focus();
    }
  });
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
      copy.textContent = 'Copied';
    } catch { copy.textContent = 'Select and copy manually'; }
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
      const label = count === 0 ? 'Replies' : count === 1 ? '1 unread reply' : count+' unread replies';
      inbox.classList.toggle('unread',count > 0);
      inbox.title = label;
      inbox.setAttribute('aria-label',label);
      for (const el of seen) {
        visible.delete(el);
        observer?.unobserve(el);
        el.removeAttribute('data-unread');
        el.closest('.comment')?.querySelector('.unread-label')?.remove();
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

// The fragment is authoritative. Older links may carry only ?focus=ID.
function commentID(params) {
  if (!location.hash) return params.get('focus');
  return /^#c([1-9]\d{0,18})$/.exec(location.hash)?.[1];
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

// Thread navigation uses a separate publication boundary in this browser.
// Keep the previous boundary across view changes in this tab.
function markReplies(bar) {
  const {thread, latest, since} = bar.dataset;
  const history = JSON.parse(localStorage.getItem('threads') || '{}');
  const previous = history[thread] || 0;
  const key = 'visit-' + thread;
  const params = new URLSearchParams(location.search);
  // A post from Replies also redirects to a comment. It starts a fresh
  // visit, even when this tab was used to read the thread long ago.
  const focus = commentID(params);
  const ownFocus = focus && document.getElementById('c'+focus)?.hasAttribute('data-own');
  // The Thread tab drops the filter but stays in the same visit.
  const changingView = params.has('show') || location.hash === '#comments' || (focus && !ownFocus);
  const start = +since || (changingView && +sessionStorage.getItem(key)) || previous;
  sessionStorage.setItem(key, start);
  delete history[thread];
  history[thread] = Math.max(previous,+latest);
  const recent = Object.entries(history).sort((a,b) => b[1]-a[1]).slice(0,200);
  localStorage.setItem('threads',JSON.stringify(Object.fromEntries(recent)));
  if (!start) return;
  const link = $('[data-since-link]');
  link.search = '?show=new&since=' + start;
  link.hidden = false;
  // On return from posting, highlight only the targeted comment.
  if (ownFocus || params.has('show')) return;
  // Only live comments from other readers have a publication marker.
  const fresh = [...document.querySelectorAll('.comment[data-seq]')].filter(el => +el.dataset.seq > start);
  if (!fresh.length) return;
  fresh.forEach(el => el.classList.add('new-reply'));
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
const openAll = $('[data-open-all]');
if (openAll) {
  function fold(button, closed) {
    const branch = button.closest('.comment');
    branch.classList.toggle('collapsed',closed);
    button.setAttribute('aria-expanded',!closed);
    // aria-expanded carries the state. Only add what the closed label shows.
    const name = button.getAttribute('aria-label').split(',')[0];
    const count = branch.querySelectorAll('.comment').length+1;
    button.setAttribute('aria-label',closed ? name + ', ' + count + (count === 1 ? ' comment' : ' comments') : name);
    button.textContent = closed ? '[+ ' + count + ']' : '[−]';
  }
  for (const button of document.querySelectorAll('.fold')) {
    button.hidden = false;
    button.onclick = () => {
      fold(button,button.getAttribute('aria-expanded') === 'true');
      openAll.hidden = !$('.comment.collapsed');
    };
  }
  openAll.onclick = () => {
    // Include folded replies hidden inside another closed branch.
    for (const button of document.querySelectorAll('.fold[aria-expanded="false"]')) fold(button,false);
    openAll.hidden = true;
    $('[aria-current="page"]',bar).focus({preventScroll:true});
  };
}

let hideToast;
function toast(message, undo) {
  const box = $('#toast');
  clearTimeout(hideToast);
  box.replaceChildren(message);
  if (undo) {
    const button = document.createElement('button');
    button.textContent = 'Undo';
    button.onclick = () => undo.click();
    box.append(button);
  }
  box.hidden = false;
  hideToast = setTimeout(() => {box.hidden = true;},box.querySelector('a') ? 12000 : 7000);
}

async function copyURL(link) {
  try {
    await navigator.clipboard.writeText(link);
    toast('Link copied');
  } catch {
    window.prompt('Copy link',link);
  }
}

const proposalLink = $('[data-copy-proposal]');
if (proposalLink) {
  proposalLink.hidden = false;
  proposalLink.onclick = () => copyURL(location.origin + location.pathname);
}

// Share the discussion, even when the headline opens an external article.
// Keep one menu outside the scrollable threads so it can't be clipped.
const shareMenu = $('#share-menu');
if (shareMenu) {
  const copyLink = $('[data-copy-link]',shareMenu);
  const more = $('[data-native-share]',shareMenu);
  let trigger, url;
  function closeShare(restoreFocus = false) {
    if (!trigger) return;
    shareMenu.hidden = true;
    trigger.setAttribute('aria-expanded','false');
    if (restoreFocus) trigger.focus({preventScroll:true});
    trigger = null;
  }
  function positionShare() {
    if (!trigger) return;
    const rect = trigger.getBoundingClientRect();
    if (rect.bottom <= 0 || rect.top >= window.innerHeight) return closeShare();
    const {offsetWidth:w, offsetHeight:h} = shareMenu;
    const above = rect.bottom + h + 8 > window.innerHeight;
    shareMenu.style.top = (above ? rect.top - h : rect.bottom) + 'px';
    shareMenu.style.left = Math.max(8,Math.min(rect.right - w,document.documentElement.clientWidth - w - 8)) + 'px';
  }
  for (const button of document.querySelectorAll('[data-share]')) button.disabled = false;
  document.addEventListener('click',e => {
    if (shareMenu.contains(e.target)) return;
    const button = e.target.closest('[data-share]');
    const opening = button && button !== trigger;
    closeShare();
    if (!opening) return;
    trigger = button;
    // In a full thread the comment link is just #cID. Drop any view filters.
    const link = new URL(button.dataset.share,location.href);
    link.search = '';
    url = link.href;
    more.hidden = !navigator.share || navigator.canShare?.({url}) === false;
    button.setAttribute('aria-expanded','true');
    shareMenu.hidden = false;
    positionShare();
    copyLink.focus({preventScroll:true});
  });
  document.addEventListener('focusin',e => {
    if (trigger && e.target !== trigger && !shareMenu.contains(e.target)) closeShare();
  });
  shareMenu.addEventListener('keydown',e => {
    if (e.key === 'Escape') closeShare(true);
    // Continue tabbing from this item, not the end of the document.
    if (e.key === 'Tab' && (e.shiftKey ? e.target === copyLink : more.hidden || e.target === more)) {
      if (e.shiftKey) e.preventDefault();
      closeShare(true);
    }
  });
  window.addEventListener('resize',positionShare);
  document.addEventListener('scroll',positionShare,true);
  copyLink.onclick = () => {
    const link = url;
    closeShare(true);
    return copyURL(link);
  };
  more.onclick = async () => {
    // Keep the native share popover anchored to the visible menu item on macOS.
    more.focus({preventScroll:true});
    try {
      await navigator.share({url});
    } catch (err) {
      if (err.name !== 'AbortError') toast('Sharing unavailable. Try Copy link.');
    }
  };
}

// Leave drafts intact if a vote spends the last credit. The next mining
// reward or vote refund makes the same fields editable again.
function showBalance(balance) {
  $('[data-balance]').textContent = balance;
  $('.story-form')?.dispatchEvent(new Event('balance'));
  const locked = Number(balance) < 1;
  for (const form of document.querySelectorAll('[data-composer]')) {
    $('textarea',form).disabled = locked;
    $('button[value=named]',form).disabled = locked;
    $('button[value=anonymous]',form).disabled = Number(balance) < 12;
    $('[data-locked]',form).hidden = !locked;
    $('[data-hint]',form).hidden = locked;
  }
}

// Native disclosures and submit buttons also work without this enhancement.
document.addEventListener('toggle', e => {
  const picker = e.target;
  if (!picker.matches('.reaction-picker')) return;
  // Only an open menu needs keyboard shortcuts. Keep typing entirely native.
  if (!picker.open) {
    picker.onkeydown = null;
    picker.removeEventListener('focusout', leaveReactionPicker);
    return;
  }
  picker.onkeydown = reactionKey;
  picker.addEventListener('focusout', leaveReactionPicker);
  const room = picker.closest('.comment-controls').getBoundingClientRect().top;
  picker.classList.toggle('below',room < $('.reaction-options',picker).offsetHeight + 8);
},true);
document.addEventListener('click', e => {
  const picker = $('.reaction-picker[open]');
  if (picker && !picker.contains(e.target)) picker.open = false;
});
function leaveReactionPicker(e) {
  const picker = e.currentTarget;
  if (e.relatedTarget && !picker.contains(e.relatedTarget)) picker.open = false;
}
function reactionKey(e) {
  const picker = e.currentTarget;
  if (e.key === 'Escape') {
    picker.open = false;
    $('summary',picker).focus();
  } else if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
    const buttons = [...picker.querySelectorAll('button')];
    if (!buttons.length) return;
    e.preventDefault();
    const i = buttons.indexOf(e.target);
    const next = e.key === 'ArrowRight' ? i+1 : (i < 0 ? buttons.length : i)-1;
    buttons[(next+buttons.length)%buttons.length].focus();
  }
}

function confirmAction(dialog, action) {
  // Escape preserves the previous returnValue unless it is reset on open.
  dialog.returnValue = 'cancel';
  return new Promise(resolve => {
    dialog.onclose = () => resolve(dialog.returnValue === action);
    dialog.showModal();
  });
}

// Keep the submitter so the browser includes the anonymous choice in the
// POST. A plain form.submit() would silently publish under the member’s name.
const anonymousPost = $('#anonymous-post');
if (anonymousPost?.showModal && HTMLFormElement.prototype.requestSubmit) {
  document.addEventListener('click', async e => {
    const button = e.target.closest('button[value=anonymous]');
    if (!button || button.disabled) return;
    e.preventDefault();
    const form = button.form;
    if (form.reportValidity() && await confirmAction(anonymousPost, 'post') && !button.disabled) {
      form.requestSubmit(button);
    }
  });
}

// Server-rendered fragments keep scores, selected controls and balance in
// sync without replacing an open composer, a selection or the scroll position.
document.addEventListener('submit',async e => {
  const form = e.target;
  if (!form.matches('[data-inline]') || !e.submitter) return;
  const button = e.submitter;
  const down = button.value === 'down', report = button.value === 'report';
  const dialog = down ? $('#downvote') : report ? $('#report') : null;
  if ((down || report) && !dialog?.showModal) return;
  e.preventDefault();
  const body = new URLSearchParams(new FormData(form));
  body.set('action',button.value);
  const item = form.closest('article');
  if (item.dataset.busy) return;
  item.dataset.busy = '1';
  try {
    if (down) {
      for (const label of dialog.querySelectorAll('[data-cost]')) label.textContent = button.dataset.cost;
      if (!await confirmAction(dialog,'down')) return;
      body.set('cost',button.dataset.cost);
    }
    if (report) {
      const story = item.classList.contains('story');
      $('#report-title',dialog).textContent = story ? 'Report story' : 'Report comment';
      const title = $('[data-story-title]',dialog);
      title.hidden = !story;
      title.textContent = story ? $('.headline',item).textContent : '';
      const reason = $('select',dialog), send = $('button[value=report]',dialog);
      reason.value = '';
      send.disabled = true;
      reason.onchange = () => { send.disabled = !reason.value; };
      if (!await confirmAction(dialog,'report')) return;
      body.set('confirm','report');
      body.set('cost',dialog.querySelector('[name=cost]').value);
      body.set('reason',reason.value);
      body.set('version',button.dataset.version);
    }
    const res = await fetch('/vote',{method:'POST',body,headers:{'X-Fragment':'vote'}});
    if (res.status === 204) return toast('There is no vote to undo.');
    const doc = new DOMParser().parseFromString(await res.text(),'text/html');
    if (!res.ok) return toast($('.notice [data-vote-help]',doc) || $('.notice',doc)?.textContent || 'Please try again.');
    const data = $('[data-result]',doc);
    if (!data) return location.reload();
    const row = item.classList.contains('comment') ? $('.comment-row',item) : item;
    // The fragment replaces the control in use. Remember whether it has focus,
    // so a keyboard or screen reader user stays in the same place.
    const active = document.activeElement;
    const refocus = form.contains(active) || $('#toast').contains(active);
    const arrow = $('.score',row).classList.contains('down') ? 'down' : 'up';
    $('.score',row).replaceWith($('.score',doc));
    showBalance(data.dataset.balance);
    const actions = $('.actions',row);
    if (actions) {
      const counts = $('.reaction-counts',doc);
      $('.reaction-counts',row)?.remove();
      if (counts) $('.comment-controls',row).prepend(counts);
      actions.replaceWith($('.actions',doc));
    }
    $('.bookmark',row).closest('form').replaceWith($('.bookmark',doc).closest('form'));
    if (report && item.classList.contains('story')) form.replaceWith($('.story-report',doc));
    const undo = $('.score [value=undo]',row);
    if (refocus) {
      let next = undo || $('.score [value='+arrow+']',row);
      if (button.closest('.reaction-picker')) next = $('.reaction-picker summary',row);
      if (button.value === 'save') next = $('.bookmark',row);
      if (report) {
        next = $('form[data-inline]>span',row);
        if (next) next.tabIndex = -1;
      }
      next?.focus({preventScroll:true});
    }
    if (button.value === 'up' || button.value === 'down') toast('Vote counts in 60s · −'+data.dataset.paid+' streetcred',undo);
    if (report) toast('Report sent. The score is unchanged.');
    if (button.value === 'undo') toast('Vote undone');
    if (button.value === 'save') toast(data.dataset.result === 'saved' ? 'Saved' : 'Bookmark removed');
  } catch { toast('Connection interrupted. Reload to check your vote.'); }
  finally { delete item.dataset.busy; }
});

function work(form,done,fail) {
  const worker = new Worker('/static/proof.js');
  const job = form.elements.ticket.dataset;
  const progress = $('output',form);
  worker.onmessage = ({data}) => {
    // Keep live announcements sparse, even for the longest signup puzzle.
    if (progress && data.round && data.round % (job.rounds/8) === 0) {
      progress.textContent = 'Solving puzzle… ' + Math.round(100*data.round/job.rounds) + '%';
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
  $('output',join).textContent = 'Solving puzzle…';
  work(join,() => join.submit(),() => {
    $('button',join).disabled = false;
    $('output',join).textContent = 'Puzzle failed. Reload the page and try again.';
  });
};
// Send no page identifiers or reading history. Long idle gaps do not count.
const visit = $('#visit');
if (visit) {
  // An inline vote can bring the balance back below the limit without a reload.
  const limit = Number(visit.dataset.limit) - Number(visit.dataset.held || 0);
  const status = $('#mining-status');
  let activity = Date.now(), busy = false, lastLength = 0;
  for (const event of ['pointerdown','focusin','scroll','visibilitychange']) {
    document.addEventListener(event,() => {activity = Date.now();},{passive:true});
  }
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
    if (+$('[data-balance]').textContent >= limit) return;
    busy = true;
    try {
      const body = new URLSearchParams({csrf:visit.elements.csrf.value});
      const res = await fetch('/reading',{method:'POST',body});
      if (res.status !== 200 || document.hidden) return finish();
      const challenge = await res.json();
      const ticket = visit.elements.ticket;
      ticket.value = challenge.Ticket;
      Object.assign(ticket.dataset,{seed:challenge.Seed,bits:challenge.Bits,rounds:challenge.Rounds});
      status.textContent = 'Mining…';
      work(visit,async () => {
        let earned;
        try {
          const body = new URLSearchParams(new FormData(visit));
          const credit = await fetch('/visit',{method:'POST',body});
          if (credit.ok) {
            showBalance(await credit.text());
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
    bio.setCustomValidity(length > 160 ? 'Use at most 160 characters.' : '');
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
      if (logout || !(saved > Date.now() - 30*86400000)) localStorage.removeItem(key);
    }
    if (logout) localStorage.setItem('mz:logged-out',String(Date.now()));
    localStorage.setItem('mz:checked',String(today));
  }
} catch {} // Storage may be disabled.
