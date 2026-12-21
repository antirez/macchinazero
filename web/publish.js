'use strict';

// Warn before accidentally abandoning a rejected draft without adding work
// to typing. This also covers browsers where draft storage is disabled.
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
    form.querySelector('.post-options').before(notice);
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
    notice.textContent = /*t:wait_to_post*/'You can post again in %s.'.replace('%s',time);
    setTimeout(tick,1000);
  }
  tick();
  notice.scrollIntoView({block:'nearest'});
}

// Native submissions from older tabs get a server-rendered retry form.
document.addEventListener('DOMContentLoaded',() => {
  const notice = document.querySelector('[data-retry-after]');
  if (notice) waitToPost(notice.closest('form'),Number(notice.dataset.retryAfter),notice);
});

// Native forms still work without this script. Keep the editor in place
// until the server confirms the write. The browser itself may retry a POST
// after a broken connection. Keep the same key until publication succeeds.
const publicationKeys = new WeakMap();
document.addEventListener('submit',async event => {
  const form = event.target;
  if (event.defaultPrevented || !form.matches('[data-composer],#edit-comment,#anonymous-comment,.story-form,.duplicate form,.post-retry')) return;
  event.preventDefault();
  if (form.inert) return;
  const button = event.submitter;
  const editing = !!form.elements.version;
  const comment = form.matches('[data-composer],#edit-comment,#anonymous-comment') || !!form.elements.root;
  const lookup = button?.name === 'lookup';
  if (!editing && !form.elements.pass && (!button || button.matches(':disabled') || (!lookup && button.name !== 'byline'))) return;
  const body = new URLSearchParams(new FormData(form));
  if (button?.name) body.set(button.name,button.value);
  const headers = {'X-Fragment':comment ? 'comment' : 'story'};
  if (!editing && !lookup) {
    if (!publicationKeys.has(form)) publicationKeys.set(form,crypto.getRandomValues(new Uint32Array(4)).join('-'));
    headers['X-Publication-Key'] = publicationKeys.get(form);
  }

  let error = form.querySelector('#writer-error,.publish-error');
  if (!error) {
    error = document.createElement('p');
    error.className = 'notice publish-error';
    error.setAttribute('role','alert');
    form.append(error);
    form.addEventListener('input',() => { error.hidden = true; });
  }
  error.hidden = true;
  form.inert = true;
  const unknown = lookup ? /*t:lookup_failed*/'Could not check the link. Check your connection and try again.' :
    editing && comment ? /*t:comment_edit_unconfirmed*/'Could not confirm the save. Check the comment before trying again.' :
    editing ? /*t:could_not_confirm_the_save_check_the*/'Could not confirm the save. Check the story before trying again.' :
    comment ? /*t:comment_unconfirmed*/'Could not confirm publication. Check the discussion before trying again.' :
    /*t:could_not_confirm_publication_check_new_before*/'Could not confirm publication. Check New before trying again.';
  let message = unknown;
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(),30000);
  try {
    const result = await fetch(form.action,{method:'POST',body,headers,redirect:'error',signal:controller.signal});
    const seconds = Number(result.headers.get('Retry-After'));
    if (result.status === 429 && seconds > 0 && button?.name === 'byline') {
      form.inert = false;
      waitToPost(form,seconds);
      return;
    }
    const path = result.headers.get('Location');
    const item = path?.startsWith('/item/');
    // Finding an existing discussion leaves the original story draft intact.
    if (!comment && !editing && result.status === 200 && item) {
      delete form.dataset.unsent;
      form.inert = false;
      location.replace(path);
      return;
    }
    if (result.status === (editing ? 204 : 201) && (editing && comment ? path?.startsWith('/edit?') : item)) {
      delete form.dataset.unsent;
      publicationKeys.delete(form);
      form.dispatchEvent(new Event('published'));
      if (form.matches('[data-composer]')) {
        // Keep the originating feed in Back history, without a second
        // submit of the old text when it comes back from the page cache.
        form.elements.text.value = '';
        window.addEventListener('pageshow',() => {
          form.inert = false;
          form.elements.text.dispatchEvent(new Event('input',{bubbles:true}));
        },{once:true});
        location.assign(path);
        if (path.split('#')[0] === location.pathname + location.search) location.reload();
      } else location.replace(path);
      return;
    }
    if (result.status < 500 && result.headers.get('Content-Type')?.startsWith('text/plain')) message = await result.text();
  } catch {
    if (navigator.onLine === false) message = /*t:publish_offline*/'You appear to be offline. Your text is still here.' + ' ' + unknown;
  } finally { clearTimeout(timeout); }
  form.inert = false;
  if (!editing && !lookup) keepDraft(form);
  error.textContent = message;
  error.hidden = false;
  error.scrollIntoView({block:'nearest'});
});
