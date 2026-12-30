'use strict';

// Shared with app.js. Install handlers before the first item so the page
// stays interactive while the browser is still parsing the discussion.
const $ = (selector, root = document) => root.querySelector(selector);

let hideToast;
function toast(message, undo) {
  const box = $('#toast');
  clearTimeout(hideToast);
  box.replaceChildren(message);
  if (undo) {
    const button = document.createElement('button');
    button.textContent = /*t:undo*/'Undo';
    button.onclick = () => undo.click();
    box.append(button);
  }
  box.hidden = false;
  hideToast = setTimeout(() => {box.hidden = true;},box.querySelector('a') ? 12000 : 7000);
}

async function copyURL(link) {
  try {
    await navigator.clipboard.writeText(link);
    toast(/*t:link_copied*/'Link copied');
  } catch {
    window.prompt(/*t:copy_link*/'Copy link',link);
  }
}

function dismissOutside(picker) {
  function closeOutside(event) {
    if (!picker.contains(event.target)) picker.open = false;
  }
  picker.addEventListener('toggle', () => {
    // A tap on plain text need not produce a click in mobile Safari.
    for (const type of ['pointerdown','focusin']) {
      if (picker.open) document.addEventListener(type, closeOutside);
      else document.removeEventListener(type, closeOutside);
    }
  });
  picker.addEventListener('keydown', event => {
    if (event.key === 'Escape' && picker.open) {
      picker.open = false;
      $('summary', picker).focus({preventScroll:true});
    }
  });
}

function initThemePicker(picker) {
  if (!picker || typeof siteTheme === 'undefined') return;
  const summary = $('summary', picker);
  const buttons = picker.querySelectorAll('button');
  const label = $('[role=group]', picker).getAttribute('aria-label');
  const names = Object.fromEntries([...buttons].map(button => [button.value, button.textContent]));
  siteTheme.subscribe((mode, scheme) => {
    for (const button of buttons) button.setAttribute('aria-pressed', button.value === mode);
    const detail = mode === 'system' ? ' (' + names[scheme].toLowerCase() + ')' : '';
    summary.title = label + ': ' + names[mode] + detail;
    summary.setAttribute('aria-label',summary.title);
  });
  for (const button of buttons) {
    button.onclick = () => {
      siteTheme.select(button.value);
      picker.open = false;
      summary.focus({preventScroll:true});
    };
  }
  dismissOutside(picker);
  picker.hidden = false;
}

initThemePicker($('header .theme-picker'));

// A native disclosure keeps all destinations usable without JavaScript.
const communities = $('.community-menu');
if (communities) {
  dismissOutside(communities);
  // Reveal the current community without scrolling the page underneath.
  communities.addEventListener('toggle', () => {
    if (!communities.open) return;
    const list = $('.subscriptions', communities);
    const current = $('[aria-current]', list);
    if (current) list.scrollTop = current.offsetTop - (list.clientHeight - current.offsetHeight) / 2;
  });
}

// The fragment is authoritative. Older links may carry only ?focus=ID.
function commentID(params) {
  if (!location.hash) return params.get('focus');
  return /^#c([1-9]\d{0,18})$/.exec(location.hash)?.[1];
}

function initThread(bar) {
  whenParsed(bar,'[data-since-link]',() => {
    try { threadVisit(bar); } catch { /* Browser history is optional. */ }
  });
  whenParsed(bar,'[data-open-all]',button => enableFolding(bar,button));
}

function enableFolding(bar, openAll) {
  function fold(button, closed) {
    const branch = button.closest('.comment');
    branch.classList.toggle('collapsed',closed);
    button.setAttribute('aria-expanded',!closed);
    button.setAttribute('aria-label',closed ? /*t:expand_branch*/'Expand branch' : /*t:collapse_branch*/'Collapse branch');
    button.textContent = closed ? '[+ ' + (button.dataset.count || 1) + ']' : '[−]';
  }
  document.addEventListener('click',event => {
    const button = event.target.closest('.fold');
    if (!button) return;
    fold(button,button.getAttribute('aria-expanded') === 'true');
    openAll.hidden = !$('.comment.collapsed');
  });
  openAll.onclick = () => {
    // Include folded replies hidden inside another closed branch.
    for (const button of document.querySelectorAll('.fold[aria-expanded="false"]')) fold(button,false);
    openAll.hidden = true;
    $('[aria-current="page"]',bar).focus({preventScroll:true});
  };
  document.documentElement.classList.add('fold-ready');
}

// Share the discussion, even when the headline opens an external article.
// Keep one menu outside the scrollable threads so it can't be clipped.
function enableSharing(shareMenu) {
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
    const {width:w, height:h} = shareMenu.getBoundingClientRect();
    const above = rect.bottom + h + 8 > window.innerHeight;
    const maxLeft = document.documentElement.clientWidth - w - 8;
    const left = rect.left <= maxLeft ? rect.left : rect.right - w;
    shareMenu.style.top = (above ? rect.top - h : rect.bottom) + 'px';
    shareMenu.style.left = Math.max(8,Math.min(left,maxLeft)) + 'px';
  }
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
      if (err.name !== 'AbortError') toast(/*t:sharing_unavailable_try_copy_link*/'Sharing unavailable. Try Copy link.');
    }
  };
}

// Thread navigation uses a separate publication boundary in this browser.
// Keep the previous boundary across view changes in this tab.
function threadVisit(bar, record = false) {
  const {thread, latest, since} = bar.dataset;
  const history = JSON.parse(localStorage.getItem('threads') || '{}');
  const previous = history[thread] || 0;
  const key = 'visit-' + thread;
  const params = new URLSearchParams(location.search);
  // A post from Replies also redirects to a comment. It starts a fresh
  // visit, even when this tab was used to read the thread long ago.
  const focus = commentID(params);
  const ownFocus = record && focus && document.getElementById('c'+focus)?.hasAttribute('data-own');
  // The Thread tab drops the filter but stays in the same visit.
  const changingView = params.has('show') || location.hash === '#comments' || (focus && !ownFocus);
  const start = +since || (changingView && +sessionStorage.getItem(key)) || previous;
  const link = $('[data-since-link]',bar);
  const search = '?show=new&since=' + start;
  if (start && link.search !== search) link.search = search;
  if (link.hidden !== !start) link.hidden = !start;
  if (!record) return;
  // A partial response must not advance the reader's last visit.
  sessionStorage.setItem(key, start);
  delete history[thread];
  history[thread] = Math.max(previous,+latest);
  const recent = Object.entries(history).sort((a,b) => b[1]-a[1]).slice(0,200);
  localStorage.setItem('threads',JSON.stringify(Object.fromEntries(recent)));
  if (!ownFocus && !params.has('show')) return start;
}

// The menu precedes the story. One listener covers every arriving share button.
const shareMenu = $('#share-menu');
if (shareMenu) {
  enableSharing(shareMenu);
  document.documentElement.classList.add('share-ready');
  // Watch only direct children of main. WebKit can paint the tabs before
  // running a script after them, so start watching before the story.
  whenParsed($('main'),'[data-thread]',initThread,false);
}

// The stream can pause inside a control. Watch only the unfinished markup
// and disconnect as soon as the requested element is parsed.
function whenParsed(root, selector, ready, subtree = true) {
  const found = $(selector,root);
  if (found) return ready(found);
  if (document.readyState !== 'loading') return;
  const observer = new MutationObserver(() => {
    const el = $(selector,root);
    if (!el) return;
    observer.disconnect();
    ready(el);
  });
  observer.observe(root,{childList:true,subtree});
}

// Keep drafts intact when spending the last credit or receiving a refund.
function updateComposer(form) {
  const balance = Number($('[data-balance]').textContent);
  const locked = balance < 1;
  const text = $('textarea',form);
  text.disabled = locked && !text.hasAttribute('data-draft');
  $('button[value=named]',form).disabled = locked;
  $('button[value=anonymous]',form).disabled = balance < 12;
  $('[data-locked]',form).hidden = !locked;
  $('[data-hint]',form).hidden = locked;
}

const balanceCounter = $('[data-balance]');
const syncBalance = balanceCounter && trackBalance(balanceCounter,updateBalanceControls);

function showBalance(response) {
  const value = response.headers.get('X-Streetcred');
  if (value) syncBalance(...value.split(':').map(Number));
}

function updateBalanceControls() {
  // Another tab can post while this page is still streaming its forms.
  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded',updateBalanceControls,{once:true});
  }
  const balance = Number(balanceCounter.textContent);
  // A vote on the story can finish before the top-level editor arrives.
  if ($('.lead')) {
    const separate = $('[data-separate-price]');
    if (separate) separate.disabled = balance < Number(separate.dataset.separatePrice);
    whenParsed($('main'),'.thread-compose button[value=anonymous],.thread-compose>p',button => {
      if (button.form) updateComposer(button.form);
    });
  } else {
    $('.story-form')?.dispatchEvent(new Event('balance'));
    for (const el of document.querySelectorAll('[data-below-balance]')) {
      el.hidden = balance >= Number(el.dataset.belowBalance);
    }
    for (const el of document.querySelectorAll('[data-min-balance]')) {
      el.hidden = balance < Number(el.dataset.minBalance);
    }
    const available = $('[data-available]');
    if (available) {
      available.textContent = balance;
      const amount = $('form[action="/send"] input[name=amount]');
      if (amount) amount.max = balance;
      const holds = $('[data-holds]');
      if (holds) {
        holds.hidden = !Number(balanceCounter.dataset.held);
        const value = $('span',holds);
        if (value) value.textContent = balanceCounter.dataset.held;
      }
    }
  }
  // Closed replies (including ones still in transit) check on opening.
  for (const form of document.querySelectorAll('details.composer[open] [data-composer]')) {
    if ($('.cancel-reply',form)) updateComposer(form);
  }
}

// Keep the native disclosure usable without JavaScript. Cancel only hides
// the editor, so returning to a reply restores the draft and selection.
document.addEventListener('click', e => {
  const control = e.target.closest('details.composer>summary,.cancel-reply');
  if (!control) return;
  e.preventDefault();
  const editor = control.closest('details.composer');
  if (control.matches('summary')) {
    editor.open = true;
    whenParsed(editor,'.cancel-reply',cancel => {
      if (cancel.form) updateComposer(cancel.form);
      cancel.hidden = false;
      if (editor.open) $('textarea:enabled,.inline a,.cancel-reply',editor).focus();
    });
  } else {
    editor.open = false;
    $('summary',editor).focus();
  }
});

// Native disclosures and submit buttons also work without this enhancement.
document.addEventListener('toggle', e => {
  const picker = e.target;
  if (!picker.matches('details[name=reactions]')) return;
  // Only an open menu needs keyboard shortcuts. Keep typing entirely native.
  if (!picker.open) {
    picker.onkeydown = null;
    picker.removeEventListener('focusout', leaveReactionPicker);
    picker.closest('.reactions')?.style.removeProperty('margin-bottom');
    return;
  }
  picker.onkeydown = reactionKey;
  picker.addEventListener('focusout', leaveReactionPicker);
  // The thread scrolls horizontally, so it also clips menus at both ends.
  whenParsed(picker,'.reaction-options',panel => {
    if (!picker.open) return;
    const row = picker.closest('.reactions');
    const rect = row.getBoundingClientRect();
    const list = picker.closest('.comments')?.getBoundingClientRect();
    const height = panel.offsetHeight;
    const below = rect.top - Math.max(8,list?.top ?? 0) < height;
    picker.classList.toggle('below',below);
    if (!below) return;
    // A single short reply may have no room on either side. Give the
    // menu its own space until it closes, leaving the trigger in place.
    if (list && rect.bottom + height > list.bottom) row.style.marginBottom = height + 'px';
    if (rect.bottom + height > window.innerHeight) panel.scrollIntoView({block:'nearest',inline:'nearest'});
  });
},true);
// A tap on plain text in mobile Safari can end without a click.
document.addEventListener('pointerup', e => {
  const picker = $('details[name=reactions][open]');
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

// Warn before accidentally abandoning a rejected draft without storing a
// copy of private text on disk or adding any work to typing.
function warnUnsent(event) {
  for (const form of document.querySelectorAll('form[data-unsent]')) {
    const {text, title, url} = form.elements;
    if (text.value || title?.value || url?.value) {
      event.preventDefault();
      event.returnValue = true;
      return;
    }
  }
}

function keepDraft(form) {
  form.dataset.unsent = '';
  window.addEventListener('beforeunload',warnUnsent);
}

// Lock just the publication buttons. Balance and price updates can still
// change their individual disabled states while the author keeps writing.
function waitToPost(form, seconds, notice) {
  keepDraft(form);
  const end = Date.now() + seconds * 1000;
  if (!notice) {
    notice = document.createElement('p');
    notice.className = 'post-wait';
    $('.post-options',form).before(notice);
  }
  notice.setAttribute('role','timer');
  const locks = [];
  for (const button of form.querySelectorAll('button[name=byline]')) {
    const lock = document.createElement('fieldset');
    lock.className = 'post-lock';
    lock.disabled = true;
    button.before(lock);
    lock.append(button);
    locks.push(lock);
  }
  function tick() {
    const left = Math.ceil((end - Date.now()) / 1000);
    if (left <= 0) {
      for (const lock of locks) lock.replaceWith(lock.firstElementChild);
      notice.remove();
      return;
    }
    const time = left >= 60 ? Math.floor(left/60) + ' min ' + left%60 + ' sec'
      : left + ' ' + (left === 1 ? /*t:wait_second*/'second' : /*t:wait_seconds*/'seconds');
    notice.textContent = /*t:wait_to_post*/'You can post again in %s.'.replace('%s', time);
    setTimeout(tick,1000);
  }
  tick();
  notice.scrollIntoView({block:'nearest'});
}

// Native submissions from older tabs get a server-rendered retry form.
document.addEventListener('DOMContentLoaded',() => {
  const notice = $('[data-retry-after]');
  if (notice) waitToPost(notice.closest('form'),Number(notice.dataset.retryAfter),notice);
});

// Submit the original form in place. Never retry a write automatically or
// navigate away from the draft on a refusal or a lost response.
async function sendPost(form, button, published) {
  if (form.inert || button.matches(':disabled')) return;
  const comment = !!form.elements.root;
  const editing = !!form.elements.version;
  const body = new URLSearchParams(new FormData(form));
  if (button.name) body.set(button.name,button.value);
  const options = $('.post-options',form);
  let error = $('#writer-error, .post-error',form);
  if (error) error.hidden = true;
  form.inert = true;
  let message = editing ? /*t:uncertain_edit*/'Could not confirm the save. Check the story before trying again.' :
    comment ? /*t:uncertain_comment*/'Could not confirm publication. Check the discussion before trying again.' :
    /*t:uncertain_story*/'Could not confirm publication. Check New before trying again.';
  try {
    const result = await fetch(form.action,{method:'POST',body,redirect:'error',
      headers:{'X-Fragment':comment ? 'comment' : 'story'}});
    const seconds = Number(result.headers.get('Retry-After'));
    if (result.status === 429 && seconds > 0) {
      waitToPost(form,seconds);
      return;
    }
    const path = result.headers.get('Location');
    const saved = result.status === (editing ? 204 : 201);
    // Duplicate links open the existing discussion. Keep the article draft.
    if (path?.startsWith('/item/') && (saved || (!editing && !comment && result.status === 200))) {
      delete form.dataset.unsent;
      if (saved && published) {
        try { published(); }
        catch { alert(/*t:clear_draft*/'Published. Clear site data to remove the draft on this device.'); }
      }
      if (location.pathname + location.search === path.split('#')[0]) {
        // A fragment change alone would leave the new comment out of the DOM.
        history.replaceState(history.state,'',path);
        location.reload();
      } else if (published) location.replace(path);
      else location.assign(path);
      return;
    }
    if (result.status >= 400 && result.status < 500 && result.headers.get('Content-Type')?.startsWith('text/plain')) {
      message = await result.text();
    }
  } catch { /* The write may already have reached the server. */ }
  finally { form.inert = false; }
  if (!published) keepDraft(form);
  if (!error) {
    error = document.createElement('p');
    error.className = 'notice post-error';
    error.setAttribute('role','alert');
    options.before(error);
  }
  error.textContent = message;
  error.hidden = false;
  error.scrollIntoView({block:'nearest'});
}

// Server-rendered fragments keep scores, selected controls and balance in
// sync without replacing an open composer, a selection or the scroll position.
document.addEventListener('submit',async e => {
  const form = e.target;
  if (e.defaultPrevented || !e.submitter) return;
  const button = e.submitter;
  if (button.name === 'byline' || button.name === 'lookup') {
    e.preventDefault();
    return sendPost(form,button);
  }
  if (!form.matches('[data-inline]')) return;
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
      $('#report-title',dialog).textContent = story ? /*t:report_story*/'Report story' : /*t:report_comment*/'Report comment';
      const title = $('[data-story-title]',dialog);
      title.hidden = !story;
      title.textContent = story ? $('.headline',item).textContent : '';
      const reason = $('select',dialog), send = $('button[value=report]',dialog);
      reason.value = '';
      reason.onchange = () => {
        send.disabled = !reason.value;
        send.textContent = !reason.value ? /*t:send_report*/'Send report' : reason.value === 'privacy'
          ? /*t:send_report_free*/'Send report · Free' : /*t:send_report_paid*/'Send report · 1 streetcred';
      };
      reason.onchange();
      if (!await confirmAction(dialog,'report')) return;
      body.set('confirm','report');
      body.set('cost',dialog.querySelector('[name=cost]').value);
      body.set('reason',reason.value);
      body.set('version',button.dataset.version);
    }
    const res = await fetch('/vote',{method:'POST',body,headers:{'X-Fragment':'vote'}});
    if (res.status === 204) return toast(/*t:there_is_no_vote_to_undo*/'There is no vote to undo.');
    const doc = new DOMParser().parseFromString(await res.text(),'text/html');
    if (!res.ok) return toast($('.notice [data-vote-help]',doc) || $('.notice',doc)?.textContent || /*t:please_try_again*/'Please try again.');
    const data = $('[data-result]',doc);
    if (!data) return location.reload();
    const row = item.classList.contains('comment') ? $('.comment-row',item) : item;
    $('.score',row).replaceWith($('.score',doc));
    showBalance(res);
    // The score can arrive before the rest of the row. Patch only the
    // controls already present, leaving the share link and drafts in place.
    $('.bookmark',row)?.replaceWith($('.bookmark',doc));
    const reactions = $('.reactions',row);
    if (reactions) {
      const refocus = reactions.contains(button) && reactions.contains(document.activeElement);
      reactions.replaceWith($('.reactions',doc));
      if (refocus) $('.reaction-picker summary',row)?.focus({preventScroll:true});
    }
    const reportControl = '.story-report,.actions [value=report],.actions .report-status';
    const updated = $(reportControl,doc);
    if (updated) $(reportControl,row)?.replaceWith(updated);
    const undo = $('.score [value=undo]',row);
    if (button.value === 'up' || button.value === 'down') toast(/*t:vote_counts_in_60s*/'Vote counts in 60s · −'+data.dataset.paid+' streetcred',undo);
    if (report) toast(body.get('reason') === 'privacy' ? /*t:privacy_report_sent*/'Privacy report sent for review.' : /*t:report_sent_the_score_is_unchanged*/'Report sent. The score is unchanged.');
    if (button.value === 'undo') toast(/*t:vote_undone*/'Vote undone');
    if (button.value === 'save') toast(data.dataset.result === 'saved' ? /*t:saved*/'Saved' : /*t:bookmark_removed*/'Bookmark removed');
  } catch { toast(/*t:connection_interrupted_reload_to_check_your_vote*/'Connection interrupted. Reload to check your vote.'); }
  finally { delete item.dataset.busy; }
});
