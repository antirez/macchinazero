'use strict';

// Optional keyboard navigation for feeds and discussions. Links, forms and
// Tab keep working without this script.
(() => {
  const ITEMS = 'article.story, article.comment';
  const help = document.getElementById('keyboard-help');
  if (!help) return;
  let current = null;
  let helpOpener = null;

  const is = (el, name) => el?.tagName === 'ARTICLE' && el.classList?.contains(name);
  const notice = message => globalThis.toast?.(message);

  function visible(el) {
    if (el.hidden) return false;
    for (let node = el.parentElement; node; node = node.parentElement) {
      if (node.hidden || node.classList?.contains('collapsed')) return false;
    }
    return true;
  }

  function items() {
    return Array.from(document.querySelectorAll(ITEMS)).filter(visible);
  }

  function select(el) {
    if (current && current !== el) current.removeAttribute('data-key-selected');
    current = el || null;
    if (!current) return;
    current.setAttribute('data-key-selected','');
    current.scrollIntoView?.({block:'nearest'});
  }

  // Drop a selection whose branch was collapsed or removed by another action.
  function selected() {
    if (current && (current.isConnected === false || !visible(current))) select(null);
    return current;
  }

  function move(step) {
    const list = items();
    if (!list.length) {
      if (current) select(null);
      return;
    }
    const at = current ? list.indexOf(current) : -1;
    if (at >= 0) {
      const next = at + step;
      if (next >= 0 && next < list.length) select(list[next]);
      return;
    }
    // Begin at the first item still at or below the top of the viewport.
    let start = list.findIndex(el => el.getBoundingClientRect().bottom > 0);
    if (start < 0) start = list.length - 1;
    select(list[start]);
  }

  function ancestor(el, name) {
    for (let node = el.parentElement; node; node = node.parentElement) {
      if (is(node, name)) return node;
    }
    return null;
  }

  function firstReply(comment) {
    const branch = Array.from(comment.children || []).find(node => node.classList?.contains('branch'));
    return (branch && Array.from(branch.children || []).find(node => is(node, 'comment'))) || null;
  }

  function expand(comment) {
    if (comment.classList.contains('collapsed')) comment.querySelector('.fold')?.click();
  }

  function horizontal(step) {
    const comments = document.querySelector('section.comments');
    if (!comments) {
      const page = document.querySelector(`.pager a[rel=${step < 0 ? 'prev' : 'next'}]`);
      if (page) page.click();
      return;
    }
    const item = selected();
    if (!item) return;
    if (is(item, 'comment')) {
      if (step < 0) {
        const target = ancestor(item, 'comment') || document.querySelector('.lead article.story');
        if (target && visible(target)) select(target);
      } else {
        const child = firstReply(item);
        if (child) {
          expand(item);
          if (visible(child)) select(child);
        }
      }
    } else if (step > 0) {
      const first = document.querySelector('section.comments article.comment');
      if (first && visible(first)) select(first);
    }
  }

  function clickSelected(selector) {
    selected()?.querySelector(selector)?.click();
  }

  function vote(step) {
    const item = selected();
    if (!item) return;
    const button = item.querySelector(`.score button[value=${step}]`);
    if (button && !button.disabled) return button.click();
    if (item.querySelector('.score a[href^="/login"]')) notice('Log in to vote');
  }

  function bookmark() {
    const control = selected()?.querySelector('.bookmark');
    if (!control) return;
    if (control.tagName === 'A') return notice('Log in to save');
    if (!control.disabled) control.click();
  }

  function reply() {
    const item = selected();
    if (!item) return;
    if (is(item, 'comment')) {
      const summary = item.querySelector('.comment-controls details.composer > summary');
      if (summary) summary.click();
      else if (item.querySelector('.comment-controls a[href^="/login"]')) notice('Log in to reply');
      return;
    }
    const box = document.querySelector('.thread-compose textarea');
    if (box && !box.disabled) {
      box.focus();
      box.scrollIntoView?.({block:'nearest'});
      return;
    }
    if (document.querySelector('.thread-compose a[href^="/login"]')) notice('Log in to comment');
  }

  function fold() {
    const item = selected();
    if (is(item, 'comment')) item.querySelector('.fold')?.click();
  }

  help.addEventListener('close', () => {
    if (helpOpener && helpOpener.isConnected) helpOpener.focus({preventScroll:true});
    helpOpener = null;
  });

  function showHelp() {
    if (help.open || !help.showModal) return;
    helpOpener = document.activeElement;
    help.showModal();
  }

  const actions = {
    j: () => move(1),
    k: () => move(-1),
    h: () => horizontal(-1),
    l: () => horizontal(1),
    a: () => vote('up'),
    z: () => vote('down'),
    s: bookmark,
    r: reply,
    x: fold,
    c: () => clickSelected('.discussion'),
    Enter: () => clickSelected(is(selected(), 'comment') ? '.comment-time' : '.headline'),
    '?': showHelp,
    Escape: () => {
      if (!selected()) return false;
      select(null);
    },
  };

  document.addEventListener('keydown', event => {
    if (event.defaultPrevented || event.isComposing || event.keyCode === 229 ||
        event.ctrlKey || event.metaKey || event.altKey) return;
    const target = event.target;
    if (target?.closest?.('input,textarea,select,[contenteditable]:not([contenteditable="false"])')) return;
    if (target?.closest?.('details[open]')) return;
    if (document.querySelector('dialog[open]')) return;
    const share = document.getElementById('share-menu');
    if (share && !share.hidden) return;
    if (event.key === 'Enter' && target?.closest?.('a,button,summary')) return;

    let action = actions[event.key];
    if (!action && event.key.length === 1 && !event.shiftKey) action = actions[event.key.toLowerCase()];
    if (!action || action() === false) return;
    event.preventDefault();
  });
})();
