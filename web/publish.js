'use strict';

// Native forms still work without this script. Keep the editor in place
// until the server confirms the write. The browser itself may retry a POST
// after a broken connection. Keep the same key until publication succeeds.
const publicationKeys = new WeakMap();
document.addEventListener('submit',async event => {
  const form = event.target;
  if (event.defaultPrevented || !form.matches('[data-composer],#edit-comment,#anonymous-comment,.story-form,.duplicate form')) return;
  event.preventDefault();
  if (form.inert) return;
  const button = event.submitter;
  const editing = !!form.elements.version;
  const comment = form.matches('[data-composer],#edit-comment,#anonymous-comment');
  const lookup = button?.name === 'lookup';
  if (!editing && !form.elements.pass && (!button || button.disabled || (!lookup && button.name !== 'byline'))) return;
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
    const path = result.headers.get('Location');
    const item = path?.startsWith('/item/');
    // Finding an existing discussion leaves the original story draft intact.
    if (!comment && !editing && result.status === 200 && item) {
      form.inert = false;
      location.replace(path);
      return;
    }
    if (result.status === (editing ? 204 : 201) && (editing && comment ? path?.startsWith('/edit?') : item)) {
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
  error.textContent = message;
  error.hidden = false;
  error.scrollIntoView({block:'nearest'});
});

// A discussion can have thousands of reply boxes. Only initialize boxes
// with an existing local draft or on first focus, never one listener per row.
if (document.currentScript.dataset.comments) commentDrafts(document.currentScript.dataset.comments);

function commentDrafts(account) {
  const prefix = 'mz:draft:comment:' + account + ':';
  const slots = new Map();
  let logout;
  try { logout = localStorage.getItem('mz:logged-out'); } catch {}

  function setup(form) {
    if (slots.has(form)) return;
    const field = form.elements.text;
    const key = prefix + form.elements.parent.value;
    const summary = form.closest('details.composer')?.querySelector('summary');
    const line = document.createElement('div');
    line.className = 'reply-draft';
    line.hidden = true;
    const label = document.createElement('span');
    label.setAttribute('role','status');
    const actions = document.createElement('span');
    line.append(label,actions);
    form.append(line);
    const marker = document.createElement('small');
    marker.textContent = /*t:reply_draft*/'Draft';
    summary?.append(marker);
    let last = null, timer, offered = false, paused = false;

    function action(text,run) {
      const button = document.createElement('button');
      button.type = 'button';
      button.className = 'link';
      button.textContent = text;
      button.onclick = run;
      actions.append(button);
      return button;
    }
    function status(text) {
      marker.hidden = !last;
      line.hidden = !text;
      label.textContent = text;
      resume.hidden = discard.hidden = !offered;
      toggle.hidden = offered || paused;
    }
    function pause(message) {
      paused = true;
      offered = false;
      status(message);
    }
    function guarded(run) {
      try {
        if (logout !== localStorage.getItem('mz:logged-out')) return pause(/*t:signed_out_autosave_off*/'Signed out. Autosave off.');
        if (last !== localStorage.getItem(key)) return pause(/*t:draft_changed_elsewhere_autosave_paused*/'Draft changed elsewhere. Autosave paused.');
        run();
      } catch { pause(/*t:local_unavailable*/'Could not save your draft on this device.'); }
    }
    function remove() {
      if (last) localStorage.removeItem(key);
      last = null;
      offered = false;
      status('');
    }
    function save() {
      if (!timer) return;
      clearTimeout(timer);
      timer = null;
      guarded(() => {
        if (!field.value.trim()) return remove();
        const raw = JSON.stringify({text:field.value,time:Date.now()});
        localStorage.setItem(key,raw);
        last = raw;
        status(/*t:local_saved*/'Saved on this device');
      });
    }
    function edit() {
      if (paused || offered) return;
      clearTimeout(timer);
      timer = setTimeout(save,650);
    }
    const resume = action(/*t:resume*/'Resume',() => guarded(() => {
      if (field.value && !confirm(/*t:replace_the_current_form_with_the_saved*/'Replace the current form with the saved draft?')) return;
      offered = false;
      field.value = JSON.parse(last).text;
      field.dispatchEvent(new Event('input',{bubbles:true}));
      field.focus();
      status(/*t:local_saved*/'Saved on this device');
    }));
    const discard = action(/*t:remove_draft*/'Discard',() => {
      if (!confirm(/*t:discard_the_saved_draft_on_this_device*/'Discard the saved draft on this device?')) return;
      guarded(remove);
      if (field.value) edit();
    });
    const toggle = action(/*t:disable_autosave*/'Disable autosave',() => {
      clearTimeout(timer);
      timer = null;
      guarded(() => {
        remove();
        paused = true;
        status(/*t:autosave_off*/'Autosave off');
      });
    });
    field.addEventListener('input',edit);
    slots.set(form,save);
    form.addEventListener('published',() => {
      clearTimeout(timer);
      timer = null;
      // Do not remove a draft the reader never resumed.
      if (!offered && last) guarded(remove);
    });
    try {
      last = localStorage.getItem(key);
      const draft = JSON.parse(last);
      if (last && !(draft?.time > Date.now()-7*86400000 && typeof draft.text === 'string')) remove();
      offered = !!last;
      status(offered ? /*t:local_draft*/'Draft on this device' : '');
    } catch { pause(/*t:local_unavailable*/'Could not save your draft on this device.'); }
    if (field.value && !offered) edit();
  }

  function flush() { for (const save of slots.values()) save(); }
  // Match the story editor. Logout in another tab removes the saved
  // copies, but the open forms and the back/forward cache can retain text.
  function checkLogout() {
    if (!slots.size || logout === undefined) return;
    try {
      if (logout === localStorage.getItem('mz:logged-out')) return;
    } catch { return; }
    for (const form of slots.keys()) form.elements.text.value = '';
    slots.clear();
    location.reload();
  }
  window.addEventListener('storage',event => {
    if (event.key === 'mz:logged-out') checkLogout();
  });
  window.addEventListener('pageshow',checkLogout);
  window.addEventListener('pagehide',flush);
  document.addEventListener('visibilitychange',() => { if (document.hidden) flush(); });
  function watch(field) {
    if (field?.matches('[data-composer] textarea[name=text]:not([data-draft])')) setup(field.form);
  }
  document.addEventListener('focusin',event => watch(event.target));
  watch(document.activeElement); // The reader can start typing while a long thread streams.
  try {
    const top = document.querySelector('.thread-compose [data-composer]');
    for (const key of Object.keys(localStorage)) {
      if (!key.startsWith(prefix)) continue;
      const id = key.slice(prefix.length);
      const form = top?.elements.parent.value === id ? top :
        document.getElementById('c'+id)?.querySelector('details.composer [data-composer]');
      if (form?.elements.parent.value === id && !form.elements.text.hasAttribute('data-draft')) setup(form);
    }
  } catch {} // Private browsing may disable persistence.
}
