// Only the expanded editor opts into draft storage. A quick submission
// in the compact form must never overwrite a half-written article.
const byID = id => document.getElementById(id);

function drafts(form, open, close) {
  const {title, url, text} = form.elements;
  const {timezone, zoneOffset} = document.body.dataset;
  function draftDate(stamp, timeOnly) {
    const options = timeOnly ? {hour:'2-digit', minute:'2-digit'} : {dateStyle:'short', timeStyle:'short'};
    const format = (date, timeZone) => new Date(date).toLocaleString(document.documentElement.lang, {...options, timeZone});
    try { return format(stamp, timezone); }
    catch { return format(stamp + Number(zoneOffset)*1000, 'UTC'); }
  }
  const version = form.elements.version?.value;
  const editing = version !== undefined;
  const key = 'mz:draft:' + form.dataset.draftKey;
  const bar = form.querySelector('.draft-bar');
  const status = byID('draft-status');
  const offer = byID('draft-offer');
  const menu = byID('draft-menu');
  const toggle = menu.querySelector('[value=autosave]');
  const fields = () => ({title:title.value, url:url.value, text:text.value, version});
  // Opening a published story alone should never save a copy locally.
  const empty = () => editing
    ? title.value === title.defaultValue && text.value === text.defaultValue
    : !title.value && !url.value && !text.value;
  let active = false, autosave = true, dirty = false, last = null, timer;
  let logout;
  try { logout = localStorage.getItem('mz:logged-out'); } catch {}

  function message(value, saved = false) {
    if (status.textContent === value) return;
    status.toggleAttribute('data-saved',saved);
    status.textContent = value;
  }

  function saved(date) {
    message(/*t:saved_on_this_device*/'Saved on this device · ' + draftDate(date, true),true);
  }

  function pause(reason) {
    autosave = false;
    message(reason);
  }

  // Check again at write time. A suspended tab may miss the storage event.
  function changed() {
    return localStorage.getItem(key) !== last;
  }

  function save() {
    clearTimeout(timer);
    if (!active || !autosave || !dirty) return;
    try {
      if (logout !== localStorage.getItem('mz:logged-out')) return pause(/*t:signed_out_autosave_off*/'Signed out. Autosave off.');
      if (changed()) return pause(/*t:draft_changed_elsewhere_autosave_paused*/'Draft changed elsewhere. Autosave paused.');
      if (empty()) {
        localStorage.removeItem(key);
        last = null;
        message(/*t:autosave_on_this_device*/'Autosave on this device');
      } else {
        const time = Date.now();
        const next = JSON.stringify({...fields(), time});
        localStorage.setItem(key,next);
        last = next;
        saved(time);
      }
      dirty = false;
    } catch {
      pause(/*t:not_saved_download_a_copy*/'Not saved. Download a copy.');
    }
  }

  function edited() {
    if (!active) return;
    dirty = true;
    if (!autosave) return;
    message(/*t:saving_on_this_device*/'Saving on this device…');
    clearTimeout(timer);
    timer = setTimeout(save,1000);
  }

  function read() {
    const raw = localStorage.getItem(key);
    if (!raw) return null;
    const draft = JSON.parse(raw);
    if (!Number.isFinite(draft.time) || ![draft.title,draft.url,draft.text].every(s => typeof s === 'string')) return null;
    if (Date.now() - draft.time >= 30*86400000) {
      localStorage.removeItem(key);
      return null;
    }
    return {...draft,raw};
  }

  function showOffer() {
    if (active) return;
    try {
      const draft = read();
      offer.hidden = !draft;
      if (draft) {
        const stale = editing && draft.version !== version;
        offer.querySelector('small').textContent = stale ? /*t:the_published_story_has_changed_since_this*/'The published story has changed since this draft.' :
          (draft.title || /*t:untitled*/'Untitled') + ' · ' + draftDate(draft.time);
        byID('resume-draft').textContent = stale ? /*t:download_draft*/'Download draft' : /*t:resume*/'Resume';
      }
    } catch { offer.hidden = true; }
  }

  function start(resume) {
    if (active) return;
    active = true;
    bar.hidden = false;
    offer.hidden = true;
    if (resume) {
      last = resume.raw;
      title.value = resume.title;
      if (!editing) url.value = resume.url;
      text.value = resume.text;
      saved(resume.time);
      form.dispatchEvent(new Event('balance'));
    } else {
      message(/*t:autosave_on_this_device*/'Autosave on this device');
      try {
        if (changed()) pause(/*t:another_draft_is_saved_autosave_off*/'Another draft is saved. Autosave off.');
      } catch { pause(/*t:storage_unavailable_download_a_copy*/'Storage unavailable. Download a copy.'); }
      if (!empty()) edited();
    }
  }

  byID('resume-draft').onclick = () => {
    let draft;
    try { draft = read(); } catch {}
    if (!draft) return showOffer();
    // Never submit an old draft under a newer version number.
    if (editing && draft.version !== version) return download(draft);
    if (!empty() && !confirm(/*t:replace_the_current_form_with_the_saved*/'Replace the current form with the saved draft?')) return;
    start(draft);
    open();
  };
  byID('discard-offer').onclick = () => {
    if (!confirm(/*t:discard_the_saved_draft_on_this_device*/'Discard the saved draft on this device?')) return;
    try {
      localStorage.removeItem(key);
      showOffer();
    } catch { offer.querySelector('small').textContent = /*t:could_not_remove_the_draft*/'Could not remove the draft.'; }
  };

  function download(draft = fields()) {
    const source = [draft.title && '# ' + draft.title, draft.url, draft.text].filter(Boolean).join('\n\n');
    const link = document.createElement('a');
    link.href = URL.createObjectURL(new Blob([source], {type:'text/markdown;charset=utf-8'}));
    link.download = 'macchinazero.md';
    link.click();
    setTimeout(() => URL.revokeObjectURL(link.href),30000);
  }

  function remove() {
    clearTimeout(timer);
    // A newer copy in another tab belongs to that tab.
    if (last && !changed()) localStorage.removeItem(key);
    last = null;
  }

  byID('draft-options').onclick = () => {
    toggle.textContent = autosave ? /*t:disable_autosave*/'Disable autosave' : /*t:enable_autosave*/'Enable autosave';
    menu.returnValue = 'cancel';
    menu.showModal();
  };
  menu.onclose = () => {
    try {
      switch (menu.returnValue) {
      case 'download':
        download();
        break;
      case 'autosave':
        if (autosave) {
          remove();
          dirty = !empty();
          pause(/*t:autosave_off*/'Autosave off');
        } else {
          if (changed() && !confirm(/*t:use_this_version_and_replace_any_draft*/'Use this version and replace any draft saved in another tab?')) return;
          last = localStorage.getItem(key);
          autosave = dirty = true;
          save();
        }
        break;
      case 'discard':
        if (!confirm(editing ? /*t:discard_these_changes_and_restore_the_original*/'Discard these changes and restore the original story?' : /*t:discard_this_draft_and_clear_the_form*/'Discard this draft and clear the form?')) return;
        remove();
        active = dirty = false;
        autosave = bar.hidden = true;
        if (editing) form.reset();
        else title.value = url.value = text.value = '';
        form.dispatchEvent(new Event('balance'));
        close();
        showOffer();
      }
    } catch { message(/*t:could_not_update_the_draft_on_this*/'Could not update the draft on this device.'); }
  };

  form.addEventListener('input',edited);
  window.addEventListener('pagehide',save);
  document.addEventListener('visibilitychange',() => { if (document.hidden) save(); });
  window.addEventListener('beforeunload',event => {
    save();
    if (dirty) { event.preventDefault(); event.returnValue = true; }
  });
  function check() {
    try {
      // A logout in another tab must not be undone by this tab's pagehide.
      if (logout !== undefined && logout !== localStorage.getItem('mz:logged-out')) {
        active = dirty = false;
        form.reset();
        location.reload();
        return;
      }
      if (!active) showOffer();
      else if (autosave && changed()) pause(/*t:draft_changed_elsewhere_autosave_paused*/'Draft changed elsewhere. Autosave paused.');
    } catch { pause(/*t:storage_unavailable_download_a_copy*/'Storage unavailable. Download a copy.'); }
  }
  window.addEventListener('storage',event => {
    if (event.key === key || event.key === 'mz:logged-out' || event.key === null) check();
  });
  window.addEventListener('pageshow',check);
  showOffer();

  return {
    start, save,
    get active() { return active; },
    published() {
      active = dirty = false;
      remove();
    }
  };
}

// The compact form, writing mode and review use the same fields. Switching
// views never replaces the textarea or the server-supplied community.
export function setup(form, storyPreview) {
  const {title, url, text} = form.elements;
  const editing = !!form.elements.version;
  const expand = byID('expand');
  const leave = byID('leave-writer');
  const review = byID('review-story');
  const error = byID('writer-error');
  const reader = form.querySelector('.reader');
  const render = storyPreview(byID('article-preview'));
  const mobile = matchMedia('(max-width: 850px)');
  const draft = drafts(form,open,compact);
  let frame, sending = false, offset = 0, previewOffset = 0;

  // Markdown and line wrapping give the two panes different heights. If
  // only the preview overflows, use the caret as a guide instead.
  function progress() {
    const range = text.scrollHeight - text.clientHeight;
    if (range <= 0) return text.selectionEnd / Math.max(1,text.textLength);
    return Math.max(0,Math.min(1,text.scrollTop / range));
  }

  function scrollPreview(fraction) {
    reader.scrollTop = fraction * (reader.scrollHeight - reader.clientHeight);
  }

  function followEditor() {
    if (form.dataset.view === 'write' && !mobile.matches) scrollPreview(progress());
  }

  function update() {
    cancelAnimationFrame(frame);
    if (!form.dataset.view || (form.dataset.view === 'write' && mobile.matches)) return;
    if (form.dataset.view !== 'write') {
      reader.querySelector('h1').textContent = title.value.trim();
      reader.querySelector('small').textContent = url.value.trim();
    }
    // An oversized paste is still recoverable, but don't build its DOM.
    render(text.validity.customError ? /*t:shorten_the_story_to_continue_previewing*/'Shorten the story to continue previewing.' : text.value.trim());
    followEditor();
  }

  function view(mode) {
    // Measure before switching tabs hides the textarea on a phone.
    const position = mode === 'preview' && mobile.matches ? progress() : null;
    if (form.dataset.view === 'write') offset = text.scrollTop;
    if (form.dataset.view === 'preview') previewOffset = reader.scrollTop;
    form.dataset.view = mode;
    document.documentElement.classList.add('writing');
    form.classList.toggle('has-url',!!url.value);
    const reviewMode = mode === 'review';
    if (mode === 'write') form.dispatchEvent(new Event('balance'));
    leave.textContent = mode === 'write' ? /*t:compact_view*/'Compact view ↙' : /*t:back_to_writing*/'Back to writing';
    if (!editing) {
      form.querySelector('.compact-label').hidden = reviewMode;
      form.querySelector('.review-label').hidden = !reviewMode;
    }
    if (mode === 'write') {
      const field = title.value ? text : title;
      field.focus({preventScroll:true});
      text.scrollTop = offset;
      update();
    } else {
      update();
      reader.focus({preventScroll:true});
      if (position !== null) scrollPreview(position);
      else reader.scrollTop = reviewMode ? 0 : previewOffset;
    }
  }

  function open() {
    draft.start();
    offset = text.scrollTop;
    view('write');
  }

  function compact() {
    if (form.dataset.view === 'write') offset = text.scrollTop;
    delete form.dataset.view;
    document.documentElement.classList.remove('writing');
    if (!editing) {
      form.querySelector('.compact-label').hidden = false;
      form.querySelector('.review-label').hidden = true;
    }
    error.hidden = true;
    text.scrollTop = offset;
    expand.focus();
  }

  function showReview() {
    const empty = !url.value.trim() && !text.value.trim();
    if (empty) text.setCustomValidity(/*t:write_some_text_before_reviewing_your_story*/'Write some text before reviewing your story.');
    if (!form.checkValidity()) {
      if (form.dataset.view === 'preview') view('write');
      form.reportValidity();
      // The length meter owns validation again after this empty-body check.
      if (empty) text.setCustomValidity('');
      return;
    }
    draft.save();
    view('review');
  }

  expand.hidden = false;
  expand.onclick = open;
  leave.onclick = () => {
    if (form.dataset.view === 'write') compact();
    else view('write');
  };
  byID('formatting').onclick = () => byID('writing-help').showModal();
  byID('show-preview').onclick = byID('reader').onclick = () => view('preview');
  byID('show-write').onclick = () => view('write');
  review.onclick = showReview;
  mobile.addEventListener('change',update);
  // Scrolling never reparses the draft. The preview can be scrolled on
  // its own without moving the editor or disturbing the selection.
  text.addEventListener('scroll',followEditor);
  if (window.ResizeObserver) new ResizeObserver(followEditor).observe(text);
  form.addEventListener('input',event => {
    error.hidden = true;
    // Clearing the URL can make a long draft valid again.
    if (event.target === title || form.dataset.view !== 'write' || mobile.matches) return;
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(update);
  });

  // Only clear the matching draft once the server confirms the write.
  form.addEventListener('submit',async event => {
    if (!draft.active) return;
    event.preventDefault();
    if (sending) return;
    if (form.dataset.view && form.dataset.view !== 'review') return showReview();
    const button = event.submitter;
    if (!button || button.disabled || (editing ? !button.hasAttribute('data-story-button') :
      button.name !== 'byline' && button.name !== 'lookup')) return;
    const body = new URLSearchParams(new FormData(form));
    if (!editing) body.set(button.name,button.value);
    draft.save();
    sending = form.inert = true;
    error.hidden = true;
    const unknown = editing ? /*t:could_not_confirm_the_save_check_the*/'Could not confirm the save. Check the story before trying again.' :
      /*t:could_not_confirm_publication_check_new_before*/'Could not confirm publication. Check New before trying again.';
    try {
      const result = await fetch(form.action,{method:'POST',body,headers:{'X-Fragment':'story'},redirect:'error'});
      const path = result.headers.get('Location');
      // An existing link opens its discussion without publishing our text.
      // Leave the draft available in case the writer wants to reuse it.
      if (!editing && result.status === 200 && path?.startsWith('/item/')) {
        sending = form.inert = false;
        location.replace(path);
        return;
      }
      if (result.status === (editing ? 204 : 201) && path?.startsWith('/item/')) {
        try { draft.published(); }
        catch { alert(/*t:published_clear_site_data_to_remove_the*/'Published. Clear site data to remove the draft on this device.'); }
        location.replace(path);
        return;
      }
      error.textContent = result.status < 500 && result.headers.get('Content-Type')?.startsWith('text/plain')
        ? await result.text() : unknown;
    } catch { error.textContent = unknown; }
    sending = form.inert = false;
    error.hidden = false;
    error.scrollIntoView({block:'nearest'});
  });
}
