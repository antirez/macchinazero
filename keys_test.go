package main

import (
	"bytes"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

func TestKeyboardNavigation(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no JavaScript runtime")
	}
	const test = `
const assert = require("node:assert/strict");
const source = require("node:fs").readFileSync("web/keys.js","utf8");

function classes(...names) {
  const set = new Set(names);
  return {
    contains: name => set.has(name),
    add(name) { set.add(name); },
    remove(name) { set.delete(name); },
    toggle(name, force) {
      if (force === undefined) force = !set.has(name);
      if (force) set.add(name); else set.delete(name);
      return force;
    }
  };
}

function control(tag = "BUTTON", options = {}) {
  return {
    tagName: tag,
    disabled: !!options.disabled,
    clicks: 0,
    focused: 0,
    click() { this.clicks++; options.click?.(); },
    focus(scroll) { this.focused++; this.focusOptions = scroll; },
    scrollIntoView() { this.scrolled = (this.scrolled || 0) + 1; },
    addEventListener() {}
  };
}

function article(role, controls = {}, options = {}) {
  return {
    tagName: "ARTICLE",
    classList: classes(role, ...(options.classes || [])),
    controls,
    attrs: {},
    hidden: false,
    children: [],
    parentElement: null,
    isConnected: true,
    rect: options.rect || {top: 0, bottom: 20},
    setAttribute(name, value) { this.attrs[name] = value; },
    removeAttribute(name) { delete this.attrs[name]; },
    querySelector(selector) { return this.controls[selector] || null; },
    scrollIntoView() { this.scrolled = (this.scrolled || 0) + 1; },
    getBoundingClientRect() { return this.rect; }
  };
}

function link(comment, child) {
  const branch = {classList: classes("branch"), hidden: false, parentElement: comment, children: [child]};
  comment.children = [branch];
  child.parentElement = branch;
  return child;
}

function load(options = {}) {
  const state = {
    items: options.items || [],
    comments: options.comments || null,
    lead: options.lead || null,
    firstComment: options.firstComment || null,
    pager: options.pager || {},
    composer: options.composer || null,
    loginComposer: options.loginComposer || null,
    notes: [],
    listeners: {},
    queried: 0,
    activeElement: null,
    help: options.help !== undefined ? options.help : {open: false, showModal() { this.open = true; }, addEventListener() {}},
    share: {hidden: true},
    dialog: null
  };
  const document = {
    get activeElement() { return state.activeElement; },
    addEventListener(type, fn) { (state.listeners[type] ||= []).push(fn); },
    querySelectorAll(selector) {
      assert.equal(selector, "article.story, article.comment");
      state.queried++;
      return state.items;
    },
    querySelector(selector) {
      if (selector === "section.comments") return state.comments;
      if (selector === ".lead article.story") return state.lead;
      if (selector === "section.comments article.comment") return state.firstComment;
      if (selector === ".pager a[rel=prev]") return state.pager.prev || null;
      if (selector === ".pager a[rel=next]") return state.pager.next || null;
      if (selector === "dialog[open]") return state.dialog || (state.help?.open ? state.help : null);
      if (selector === ".thread-compose textarea") return state.composer;
      if (selector === '.thread-compose a[href^="/login"]') return state.loginComposer;
      return null;
    },
    getElementById(id) {
      if (id === "keyboard-help") return state.help;
      if (id === "share-menu") return state.share;
      return null;
    }
  };
  require("node:vm").runInNewContext(source, {document, toast: message => state.notes.push(message), console});
  function key(key, options = {}) {
    const event = {
      key,
      target: options.target || {closest: () => null},
      shiftKey: !!options.shift,
      ctrlKey: !!options.ctrl,
      metaKey: !!options.meta,
      altKey: !!options.alt,
      isComposing: !!options.composing,
      keyCode: options.keyCode || 0,
      defaultPrevented: false,
      prevented: false,
      preventDefault() { this.prevented = true; }
    };
    for (const fn of state.listeners.keydown || []) fn(event);
    return event;
  }
  return {state, document, key};
}

function target(test) {
  return {closest(selector) { return test(selector) ? {} : null; }};
}

// One delegated listener; no other typing hooks. Pages without the help
// dialog opt out of shortcuts entirely.
{
  const {state} = load();
  assert.deepEqual(Object.keys(state.listeners), ["keydown"]);
  assert.equal(state.listeners.keydown.length, 1);
  const off = load({help: null});
  assert.deepEqual(Object.keys(off.state.listeners), []);
}

// Viewport-aware start, j/k movement, clamping and selection highlight.
{
  const first = article("story", {}, {rect: {top: -50, bottom: -10}});
  const second = article("story", {}, {rect: {top: 5, bottom: 30}});
  const third = article("story", {}, {rect: {top: 40, bottom: 80}});
  const page = load({items: [first, second, third]});
  page.key("j");
  assert.equal(second.attrs["data-key-selected"], "");
  assert.equal(second.scrolled, 1);
  page.key("j");
  assert.equal(third.attrs["data-key-selected"], "");
  assert.equal(second.attrs["data-key-selected"], undefined);
  page.key("j");
  assert.equal(third.attrs["data-key-selected"], "");
  page.key("k");
  assert.equal(second.attrs["data-key-selected"], "");
  page.key("k");
  assert.equal(first.attrs["data-key-selected"], "");
  page.key("k");
  assert.equal(first.attrs["data-key-selected"], "");
  page.key("Escape");
  assert.equal(first.attrs["data-key-selected"], undefined);
  // A fresh k without a selection starts at the viewport anchor too.
  page.key("k");
  assert.equal(second.attrs["data-key-selected"], "");
}

// Thread tree navigation, collapsed branches and expansion with l.
{
  const story = article("story");
  const parent = article("comment");
  const child = article("comment");
  link(parent, child);
  parent.classList.add("collapsed");
  const next = article("comment");
  let expanded = 0;
  const fold = control("BUTTON", {click() { expanded++; parent.classList.remove("collapsed"); }});
  parent.controls[".fold"] = fold;
  const page = load({items: [story, parent, child, next], comments: {first: parent}, lead: story, firstComment: parent});
  page.key("j"); // story
  assert.equal(story.attrs["data-key-selected"], "");
  page.key("j"); // parent, child skipped
  assert.equal(parent.attrs["data-key-selected"], "");
  page.key("j"); // next
  assert.equal(next.attrs["data-key-selected"], "");
  page.key("k");
  assert.equal(parent.attrs["data-key-selected"], "");
  page.key("l"); // expand and enter child
  assert.equal(expanded, 1);
  assert.equal(child.attrs["data-key-selected"], "");
  page.key("h"); // parent
  assert.equal(parent.attrs["data-key-selected"], "");
  page.key("h"); // thread story
  assert.equal(story.attrs["data-key-selected"], "");
  page.key("l"); // first comment
  assert.equal(parent.attrs["data-key-selected"], "");
  page.key("j"); // now child is visible
  assert.equal(child.attrs["data-key-selected"], "");
  page.key("l"); // leaf stays put
  assert.equal(child.attrs["data-key-selected"], "");
}

// Listing h/l follows Previous and More without requiring a selection.
{
  const prev = control("A");
  const next = control("A");
  const page = load({pager: {prev, next}});
  page.key("l");
  assert.equal(next.clicks, 1);
  page.key("h");
  assert.equal(prev.clicks, 1);
  const empty = load();
  empty.key("l");
  assert.equal(empty.state.notes.length, 0);
}

// Selection clears when its branch is collapsed or removed.
{
  const parent = article("comment");
  const child = article("comment");
  link(parent, child);
  const page = load({items: [parent, child], comments: {first: parent}, firstComment: parent});
  page.key("j");
  page.key("j");
  assert.equal(child.attrs["data-key-selected"], "");
  parent.classList.add("collapsed");
  page.key("k"); // child is no longer visible, so start from the anchor
  assert.equal(child.attrs["data-key-selected"], undefined);
  assert.equal(parent.attrs["data-key-selected"], "");
  const removed = article("comment");
  const other = article("comment");
  const next = load({items: [removed, other]});
  next.key("j");
  removed.isConnected = false;
  next.key("j");
  assert.equal(other.attrs["data-key-selected"], "");
}

// Story actions reuse the real controls.
{
  const up = control();
  const down = control();
  const bookmark = control();
  const headline = control("A");
  const discussion = control("A");
  const story = article("story", {
    ".score button[value=up]": up,
    ".score button[value=down]": down,
    ".bookmark": bookmark,
    ".headline": headline,
    ".discussion": discussion
  });
  const page = load({items: [story], comments: {}});
  page.key("j");
  page.key("a");
  page.key("z");
  page.key("s");
  page.key("c");
  page.key("Enter");
  assert.deepEqual([up.clicks, down.clicks, bookmark.clicks, discussion.clicks, headline.clicks], [1, 1, 1, 1, 1]);
  assert.equal(page.key("Escape").prevented, true);
  assert.equal(page.key("Escape").prevented, false);
}

// Disabled votes are ignored; logged-out controls notice instead of navigating.
{
  const up = control("BUTTON", {disabled: true});
  const story = article("story", {
    ".score button[value=up]": up,
    ".bookmark": control("A")
  });
  const page = load({items: [story]});
  page.key("j");
  page.key("a");
  page.key("s");
  assert.equal(up.clicks, 0);
  assert.deepEqual(page.state.notes, ["Log in to save"]);
}

// Comment actions: reply, fold and permalink.
{
  const reply = control("SUMMARY");
  const fold = control("BUTTON");
  const time = control("A");
  const comment = article("comment", {
    ".comment-controls details.composer > summary": reply,
    ".fold": fold,
    ".comment-time": time
  });
  const page = load({items: [comment], comments: {}});
  page.key("j");
  page.key("r");
  page.key("x");
  page.key("Enter");
  assert.deepEqual([reply.clicks, fold.clicks, time.clicks], [1, 1, 1]);
}

// Logged-out comment notices and story reply focus the thread composer.
{
  const comment = article("comment", {
    ".score a[href^=\"/login\"]": control("A"),
    ".comment-controls a[href^=\"/login\"]": control("A")
  });
  const page = load({items: [comment], comments: {}});
  page.key("j");
  page.key("a");
  page.key("r");
  assert.deepEqual(page.state.notes, ["Log in to vote", "Log in to reply"]);

  const story = article("story");
  const composer = control();
  const thread = load({items: [story], comments: {}, composer});
  thread.key("j");
  thread.key("r");
  assert.equal(composer.focused, 1);
  assert.equal(composer.scrolled, 1);

  const disabled = control("TEXTAREA", {disabled: true});
  const login = control("A");
  const blocked = load({items: [story], comments: {}, composer: disabled, loginComposer: login});
  blocked.key("j");
  blocked.key("r");
  assert.equal(disabled.focused, 0);
  assert.deepEqual(blocked.state.notes, ["Log in to comment"]);
}

// Typing, composition, dialogs, menus and modifiers leave the page alone.
{
  const story = article("story", {".headline": control("A")});
  const page = load({items: [story]});
  const editable = target(selector => selector.includes("input"));
  page.key("j", {target: editable});
  page.key("a", {target: editable, shift: true});
  assert.equal(page.state.queried, 0);
  assert.equal(page.key("j", {target: editable}).prevented, false);
  page.key("j", {ctrl: true});
  page.key("j", {meta: true});
  page.key("j", {alt: true});
  page.key("j", {composing: true});
  page.key("j", {keyCode: 229});
  assert.equal(page.state.queried, 0);
  const menu = target(selector => selector.includes("details[open]"));
  page.key("j", {target: menu});
  assert.equal(page.state.queried, 0);
  page.state.dialog = {};
  page.key("j");
  assert.equal(page.state.queried, 0);
  page.state.dialog = null;
  page.state.share.hidden = false;
  page.key("j");
  assert.equal(page.state.queried, 0);
  page.state.share.hidden = true;
  // Shifted letters stay native; Enter on a focused link activates it natively.
  page.key("J", {shift: true});
  page.key("j");
  const focusedLink = target(selector => selector.startsWith("a,button"));
  page.key("Enter", {target: focusedLink});
  assert.equal(story.controls[".headline"].clicks, 0);
  assert.equal(story.attrs["data-key-selected"], "");
  page.key("Enter");
  assert.equal(story.controls[".headline"].clicks, 1);
}

// ? opens the native help dialog, blocks page shortcuts, restores focus and
// Esc closes/clears only when no dialog consumes it.
{
  let closeHandler;
  const help = {
    open: false,
    shown: 0,
    addEventListener(type, fn) { if (type === "close") closeHandler = fn; },
    showModal() { this.open = true; this.shown++; },
  };
  const story = article("story");
  const page = load({items: [story], help});
  const opener = {isConnected: true, focused: 0, focus() { this.focused++; }};
  page.state.activeElement = opener;
  const opened = page.key("?", {shift: true});
  assert.equal(opened.prevented, true);
  assert.equal(help.open, true);
  assert.equal(help.shown, 1);
  page.key("j");
  assert.equal(story.attrs["data-key-selected"], undefined);
  // Native Escape closes the dialog. The close event restores focus.
  help.open = false;
  closeHandler();
  assert.equal(opener.focused, 1);
  page.key("j");
  assert.equal(story.attrs["data-key-selected"], "");
  // Escape is left to native dialogs and menus.
  const consumed = page.key("Escape", {target: target(() => true)});
  assert.equal(consumed.prevented, false);
}
`
	if out, err := exec.Command("node", "-e", test).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestKeyboardAssets(t *testing.T) {
	a, err := newApp(testStore(t), "https://example.test")
	must(t, err)
	home := getPage(t, a, "/", 200, nil).Body.String()
	script := regexp.MustCompile(`<script src="/static/keys\.js\?v=1"[^>]*></script>`)
	if got := script.FindAllString(home, -1); len(got) != 1 || strings.Contains(got[0], "defer") ||
		!strings.Contains(home, `<script src="/static/keys.js?v=1"></script>`) {
		t.Fatal("expected the keyboard script once and early on a feed")
	}
	if !strings.Contains(home, `<link rel="preload" href="/static/keys.js?v=1" as="script">`) ||
		!strings.Contains(home, `<dialog id="keyboard-help"`) || !strings.Contains(home, `<kbd>j</kbd>`) {
		t.Fatal("missing keyboard help markup or preload")
	}
	js := getPage(t, a, "/static/keys.js", 200, nil)
	if !strings.Contains(js.Header().Get("Content-Type"), "javascript") || js.Body.Len() == 0 {
		t.Fatal("unusable keyboard script")
	}
	var pager bytes.Buffer
	must(t, a.pages.ExecuteTemplate(&pager, "pager", &page{Prev: "/older", Next: "/newer"}))
	if !strings.Contains(pager.String(), `href="/older" rel="prev"`) ||
		!strings.Contains(pager.String(), `href="/newer" rel="next"`) {
		t.Fatal("pager links need rel=prev and rel=next for h/l")
	}
	about := getPage(t, a, "/about", 200, nil).Body.String()
	if strings.Contains(about, "/static/keys.js") || strings.Contains(about, `<dialog id="keyboard-help"`) {
		t.Fatal("pages without items should omit the keyboard script and help dialog")
	}
}
