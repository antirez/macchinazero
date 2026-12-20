package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestMentionsFormatting(t *testing.T) {
	const anchor = `<a rel="ugc nofollow noreferrer" href="/u/`
	for _, tc := range []struct{ text, html string }{
		{"@alice", anchor + `alice" class="mention">@alice</a>`},
		{"hi **@alice**!", "hi <strong>" + anchor + `alice" class="mention">@alice</a></strong>!`},
		{"(@alice), @ALICE", "(" + anchor + `alice" class="mention">@alice</a>), ` + anchor + `alice" class="mention">@alice</a>`},
		{"@foo_bar @foo_bar_baz", anchor + `foo_bar" class="mention">@foo_bar</a> ` + anchor + `foo_bar_baz" class="mention">@foo_bar_baz</a>`},
		{"*@alice*", "<em>" + anchor + `alice" class="mention">@alice</a></em>`},
		{"@alice@example.com a@bob.com @ab", "@alice@example.com a@bob.com @ab"},
		{"\\@alice `@alice`", "@alice <code>@alice</code>"},
		{"[label @alice](https://example.org/@bob)", `<a rel="ugc nofollow noreferrer" href="https://example.org/@bob">label @alice</a>`},
		{"https://example.org/@alice", `<a rel="ugc nofollow noreferrer" href="https://example.org/@alice">https://example.org/@alice</a>`},
		{fence + "@alice" + fence, "<pre><code>@alice</code></pre>"},
		{"> @alice", "<q>" + anchor + `alice" class="mention">@alice</a></q>`},
	} {
		if got := string(body(tc.text)); got != tc.html {
			t.Errorf("%q => %q, want %q", tc.text, got, tc.html)
		}
		if got := string(storyBody(tc.text)); got != tc.html {
			t.Errorf("story %q => %q, want %q", tc.text, got, tc.html)
		}
	}
	// The comment and story budgets bound both links and notifications.
	comment := strings.TrimSpace(strings.Repeat("@abc ", commentMentionLimit+1))
	if got := string(body(comment)); strings.Count(got, `class="mention"`) != commentMentionLimit || !strings.HasSuffix(got, "@abc") {
		t.Fatal("comment mention budget failed")
	}
	story := strings.TrimSpace(strings.Repeat("@abc ", storyMentionLimit+1))
	if got := string(storyBody(story)); strings.Count(got, `class="mention"`) != storyMentionLimit || !strings.HasSuffix(got, "@abc") {
		t.Fatal("story mention budget failed")
	}
	// Notifications use the same tokens as the renderer, once per name.
	names := mentionNames("@alice **@bob** @alice a@carol `@dave` \\@erin", false)
	if strings.Join(names, ",") != "alice,bob" {
		t.Fatalf("mention names = %v", names)
	}
}

func TestMentionNotificationsAndInbox(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	for _, name := range []string{"alice", "bob", "carol", "dave"} {
		founder(t, s, name)
	}
	alice := authorRequest(t, s, "alice", now)
	bob := authorRequest(t, s, "bob", now)
	carol := authorRequest(t, s, "carol", now)
	dave := authorRequest(t, s, "dave", now)
	view := func(q *request, path string) string {
		t.Helper()
		w := httptest.NewRecorder()
		q.w, q.r = w, httptest.NewRequest("GET", path, nil)
		base, _, _ := strings.Cut(path, "?")
		must(t, q.read(base))
		return w.Body.String()
	}
	story := &item{content: content{Title: "Mention story", Text: "Hello @bob and **@carol** @bob @missing @alice \\@bob"}}
	_, err := s.insert(story, "alice", "", "", now)
	must(t, err)
	if n, err := redis.Int(s.do("ZCARD", s.prefix+"mentions:bob")); err != nil || n != 1 {
		t.Fatalf("story mention for bob = %d, %v", n, err)
	}
	if n, err := redis.Int(s.do("ZCARD", s.prefix+"mentions:carol")); err != nil || n != 1 {
		t.Fatalf("story mention for carol = %d, %v", n, err)
	}
	for _, name := range []string{"alice", "missing", "dave"} {
		if n, err := redis.Int(s.do("ZCARD", s.prefix+"mentions:"+name)); err != nil || n != 0 {
			t.Fatalf("unexpected mention for %s", name)
		}
	}
	if html := view(alice, story.Permalink()); !strings.Contains(html, `href="/u/bob" class="mention">@bob</a>`) {
		t.Fatal("mention link missing from story")
	}
	if n, err := bob.unreadReplies(); err != nil || n != 1 {
		t.Fatalf("unread mentions for bob = %d, %v", n, err)
	}
	unread := view(bob, "/replies")
	if !strings.Contains(unread, `data-unread="`+num(story.ID)+`"`) ||
		!strings.Contains(unread, `Mention story`) || !strings.Contains(unread, `unread-label`) {
		t.Fatal("unread story mention missing from inbox")
	}
	mentions := view(bob, "/replies?show=mentions")
	if !strings.Contains(mentions, `aria-current="page">Mentions`) || !strings.Contains(mentions, "Mention story") {
		t.Fatal("mentions history missing story")
	}
	// Read receipts clear the alert but keep the mentions history.
	bob.w = httptest.NewRecorder()
	must(t, bob.post("/replies/read", url.Values{"id": {num(story.ID)}}))
	if n, err := bob.unreadReplies(); err != nil || n != 0 {
		t.Fatalf("read mention count = %d, %v", n, err)
	}
	if n, err := redis.Int(s.do("ZCARD", s.prefix+"mentions:bob")); err != nil || n != 1 {
		t.Fatal("reading a mention removed its history")
	}
	if strings.Contains(view(bob, "/replies?show=mentions"), `data-unread=`) {
		t.Fatal("read mention still marked unread")
	}

	// A top-level comment mention notifies the mentioned member. Replying to
	// someone while also mentioning them produces only the reply alert.
	comment := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Hello @dave"}}
	_, err = s.insert(comment, "bob", "", "", now)
	must(t, err)
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"alerts:dave")); n != 1 {
		t.Fatalf("comment mention alerts = %d", n)
	}
	aliceComment := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Parent"}}
	_, err = s.insert(aliceComment, "alice", "", "", now)
	must(t, err)
	reply := &item{Root: story.ID, Parent: aliceComment.ID, content: content{Text: "@alice @carol reply"}}
	_, err = s.insert(reply, "bob", "", "", now)
	must(t, err)
	mentionField, err := redis.String(s.do("HGET", s.prefix+"i:"+num(reply.ID), "mentions"))
	must(t, err)
	if mentionField != "carol" {
		t.Fatalf("reply mentions = %q, want carol", mentionField)
	}
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"alerts:alice")); n != 1 {
		t.Fatalf("reply alert for alice = %d, want 1", n)
	}
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"mentions:alice")); n != 0 {
		t.Fatal("reply duplicate created a mention history row")
	}
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"alerts:carol")); n < 2 {
		t.Fatal("reply mention missed carol")
	}
	if !strings.Contains(view(dave, "/replies"), `href="/u/dave" class="mention">@dave</a>`) ||
		!strings.Contains(view(dave, "/replies?show=mentions"), `href="/u/dave" class="mention">@dave</a>`) {
		t.Fatal("comment mention missing from inbox")
	}
	if !strings.Contains(view(carol, "/replies"), `href="/u/carol" class="mention">@carol</a>`) ||
		!strings.Contains(view(carol, "/replies?show=mentions"), `href="/u/carol" class="mention">@carol</a>`) {
		t.Fatal("reply mention missing from inbox")
	}
}

func TestMentionEditsAndCleanup(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	for _, name := range []string{"alice", "bob", "carol", "dave", "moderator"} {
		founder(t, s, name)
	}
	alice := authorRequest(t, s, "alice", now)
	q := alice
	story := &item{content: content{Title: "Editable", Text: "First @bob"}}
	_, err := s.insert(story, "alice", "", "", now)
	must(t, err)
	// Edit the story text through the normal author path.
	form := url.Values{"id": {num(story.ID)}, "version": {"0"}, "title": {"Editable"}, "text": {"Second @carol"}}
	must(t, q.post("/edit", form))
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"mentions:bob")); n != 0 {
		t.Fatal("removed story mention survived edit")
	}
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"alerts:bob")); n != 0 {
		t.Fatal("removed story alert survived edit")
	}
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"mentions:carol")); n != 1 {
		t.Fatal("new story mention missing after edit")
	}
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"alerts:carol")); n != 1 {
		t.Fatal("new story alert missing after edit")
	}
	// Clear the text: all mentions disappear.
	form.Set("version", "1")
	form.Set("text", "No mentions")
	must(t, q.post("/edit", form))
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"mentions:carol")); n != 0 {
		t.Fatal("cleared story mention survived edit")
	}

	// Comment edits diff the mention set.
	parent := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Parent"}}
	_, err = s.insert(parent, "dave", "", "", now)
	must(t, err)
	comment := &item{Root: story.ID, Parent: parent.ID, content: content{Text: "Hi @bob"}}
	_, err = s.insert(comment, "alice", "", "", now)
	must(t, err)
	editForm := url.Values{"id": {num(comment.ID)}, "version": {"0"}, "text": {"Hi @dave @carol"}}
	must(t, q.post("/edit", editForm))
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"mentions:bob")); n != 0 {
		t.Fatal("removed comment mention survived edit")
	}
	// dave receives a direct reply already, so the mention does not duplicate it.
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"mentions:dave")); n != 0 {
		t.Fatal("reply mention duplicated parent author")
	}
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"mentions:carol")); n != 1 {
		t.Fatal("new comment mention missing after edit")
	}

	// Hiding preserves mention history and restores only unread alerts.
	hidden := &item{Root: story.ID, Parent: parent.ID, content: content{Text: "Hidden @bob"}}
	_, err = s.insert(hidden, "carol", "", "", now)
	must(t, err)
	if _, err = s.run(moderate, "remove", now, "moderator", hidden.ID, ""); err != nil {
		t.Fatal(err)
	}
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"mentions:bob")); n != 0 {
		t.Fatal("hidden comment mention remained visible")
	}
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"alerts:bob")); n != 0 {
		t.Fatal("hidden comment mention alert remained")
	}
	if _, err = s.run(moderate, "unhide", now, "moderator", hidden.ID, story.ID, 1); err != nil {
		t.Fatal(err)
	}
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"mentions:bob")); n != 1 {
		t.Fatal("unhidden comment mention was not restored")
	}
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"alerts:bob")); n != 1 {
		t.Fatal("unhidden unread mention was not restored")
	}
	// A read mention is restored to history without a new unread alert.
	_, err = s.do("DEL", s.prefix+"alerts:bob")
	must(t, err)
	readStory := &item{content: content{Title: "Read first", Text: "@bob"}}
	_, err = s.insert(readStory, "alice", "", "", now)
	must(t, err)
	_, err = s.do("ZREM", s.prefix+"alerts:bob", readStory.ID)
	must(t, err)
	readComment := &item{Root: readStory.ID, Parent: readStory.ID, content: content{Text: "Mention @bob"}}
	_, err = s.insert(readComment, "carol", "", "", now)
	must(t, err)
	_, err = s.do("ZREM", s.prefix+"alerts:bob", readComment.ID)
	must(t, err)
	_, err = s.run(moderate, "remove", now, "moderator", readComment.ID, "")
	must(t, err)
	if _, err = s.run(moderate, "unhide", now, "moderator", readComment.ID, readStory.ID, 1); err != nil {
		t.Fatal(err)
	}
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"mentions:bob")); n != 3 {
		t.Fatalf("restored mention history = %d, want 3", n)
	}
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"alerts:bob")); n != 0 {
		t.Fatal("read mention revived an alert on unhide")
	}
	// Removing the story cleans text mentions, including the unread row.
	unreadStory := &item{content: content{Title: "Gone", Text: "@bob"}}
	_, err = s.insert(unreadStory, "alice", "", "", now)
	must(t, err)
	if _, err = s.run(moderate, "remove", now, "moderator", unreadStory.ID, ""); err != nil {
		t.Fatal(err)
	}
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"alerts:bob")); n != 0 {
		t.Fatal("removed story left a mention alert")
	}
}

func TestMentionSuggestionsAndUpgrade(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	for _, name := range []string{"alice", "alan", "alberto", "bob", "alex"} {
		founder(t, s, name)
	}
	a, err := newApp(s, "https://example.test")
	must(t, err)
	key := founder(t, s, "carol")
	q := authorRequest(t, s, "carol", now)
	must(t, q.login("carol", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	request := func(path string, cookie *http.Cookie) (*httptest.ResponseRecorder, []string) {
		t.Helper()
		r := httptest.NewRequest("GET", a.origin+path, nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		var body struct {
			Users []string `json:"users"`
		}
		if w.Code != 200 || w.Header().Get("Content-Type") != "application/json; charset=utf-8" {
			t.Fatalf("suggest response for %q: %d %q", path, w.Code, w.Header().Get("Content-Type"))
		}
		must(t, json.Unmarshal(w.Body.Bytes(), &body))
		if body.Users == nil {
			t.Fatalf("suggest response for %q had null users", path)
		}
		return w, body.Users
	}
	_, users := request("/mentions/suggest?q=al", session)
	if strings.Join(users, ",") != "alan,alberto,alex,alice" {
		t.Fatalf("prefix suggestions = %v", users)
	}
	_, users = request("/mentions/suggest?q=AL", session)
	if strings.Join(users, ",") != "alan,alberto,alex,alice" {
		t.Fatalf("case-folded suggestions = %v", users)
	}
	for _, path := range []string{"/mentions/suggest?q=a", "/mentions/suggest?q=!", "/mentions/suggest?q=abcdefghijklmnopq", "/mentions/suggest"} {
		if _, users := request(path, session); len(users) != 0 {
			t.Fatalf("invalid prefix %q returned %v", path, users)
		}
	}
	if _, users := request("/mentions/suggest?q=al", nil); len(users) != 0 {
		t.Fatal("guest received username suggestions")
	}
	// The startup upgrade backfills existing accounts and removes retired ones.
	_, err = s.do("ZREM", s.prefix+"usernames", "bob")
	must(t, err)
	must(t, s.upgrade(usernameUpgrade))
	must(t, s.upgrade(usernameUpgrade))
	if _, err := redis.Float64(s.do("ZSCORE", s.prefix+"usernames", "bob")); err != nil {
		t.Fatalf("username upgrade did not backfill bob: %v", err)
	}
	u, err := s.lookup("bob")
	must(t, err)
	must(t, s.retireAccount(u, now, "receipt"))
	if _, err := redis.Float64(s.do("ZSCORE", s.prefix+"usernames", "bob")); err != redis.ErrNil {
		t.Fatalf("retired username remained in suggestions: %v", err)
	}
}

func TestMentionAssets(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "alice")
	q := authorRequest(t, s, "alice", now)
	story := &item{content: content{Title: "Assets"}}
	_, err := s.insert(story, "alice", "", "", now)
	must(t, err)
	thread := getPage(t, q.app, story.Permalink(), 200, nil).Body.String()
	if !strings.Contains(thread, `<script src="/static/mentions.js?v=1" defer></script>`) {
		t.Fatal("thread is missing mention script")
	}
	about := getPage(t, q.app, "/about", 200, nil).Body.String()
	if strings.Contains(about, "/static/mentions.js") {
		t.Fatal("pages without composers should omit mentions.js")
	}
	js := getPage(t, q.app, "/static/mentions.js", 200, nil)
	if !strings.Contains(js.Header().Get("Content-Type"), "javascript") || js.Body.Len() == 0 {
		t.Fatal("unusable mention script")
	}
}

func TestMentionAutocompleteScript(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no JavaScript runtime")
	}
	const test = `
const assert = require("node:assert/strict");
const vm = require("node:vm");
const source = require("node:fs").readFileSync("web/mentions.js","utf8");

function node(tag = "DIV") {
  return {
    tagName: tag, id: "", className: "", hidden: false, style: {}, dataset: {},
    children: [], listeners: {}, attrs: {},
    append(...items) { this.children.push(...items); },
    replaceChildren(...items) { this.children = [...items]; },
    setAttribute(name, value) { this.attrs[name] = String(value); },
    removeAttribute(name) { delete this.attrs[name]; },
    getAttribute(name) { return this.attrs[name] ?? null; },
    addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); },
    closest(selector) { return selector === '[role="option"]' ? this : null; },
    get offsetHeight() { return 100; }
  };
}
function field(value = "") {
  const f = node("TEXTAREA");
  f.value = value; f.selectionStart = f.selectionEnd = value.length;
  f.dispatched = [];
  f.setRangeText = (next, start, end) => {
    f.value = f.value.slice(0,start) + next + f.value.slice(end);
    f.selectionStart = f.selectionEnd = start + next.length;
  };
  f.dispatchEvent = event => { f.dispatched.push(event.type); };
  f.getBoundingClientRect = () => ({left:20, top:100, bottom:140, width:300});
  f.focus = () => { document.activeElement = f; };
  return f;
}
const area = field();
const elements = [area];
let menu;
const document = {
  activeElement: area,
  documentElement: {clientWidth: 800},
  body: {append(node) { menu = node; }},
  querySelectorAll(selector) { assert.equal(selector, 'textarea[name="text"]:not([readonly]):not([disabled])'); return elements; },
  createElement: node
};
function send(element, type, event = {}) {
  for (const fn of element.listeners[type] || []) fn(event);
}
const fetches = [];
const responses = {al: ["alice", "alan"]};
const context = {
  document, window: {innerHeight: 700, addEventListener() {}},
  AbortController, Event: class { constructor(type) { this.type = type; } },
  setTimeout: fn => { fn(); return 1; }, clearTimeout() {},
  fetch: (url) => {
    fetches.push(url);
    const prefix = new URL(url, "https://example.test").searchParams.get("q");
    return Promise.resolve({ok:true, json: async () => ({users: responses[prefix] || []})});
  },
  encodeURIComponent, URL, Array, console
};
vm.runInNewContext(source, context);
const settle = () => new Promise(resolve => setImmediate(resolve));
(async () => {
  assert.equal(menu.id, "mention-menu");
  area.value = "@a"; area.selectionStart = area.selectionEnd = 2;
  send(area, "input"); await settle();
  assert.equal(fetches.length, 0);
  assert.equal(menu.hidden, true);
  area.value = "@al"; area.selectionStart = area.selectionEnd = 3;
  send(area, "input"); await settle();
  assert.deepEqual(fetches, ["/mentions/suggest?q=al"]);
  assert.equal(menu.hidden, false);
  assert.equal(menu.children.length, 2);
  assert.equal(menu.children[0].dataset.name, "alice");
  assert.equal(area.attrs["aria-expanded"], "true");
  assert.equal(area.attrs["aria-activedescendant"], "mention-option-0");
  let prevented = false;
  send(area, "keydown", {key:"ArrowDown", keyCode:0, preventDefault() { prevented = true; }});
  assert.equal(prevented, true);
  assert.equal(area.attrs["aria-activedescendant"], "mention-option-1");
  prevented = false;
  send(area, "keydown", {key:"Enter", keyCode:0, preventDefault() { prevented = true; }});
  assert.equal(prevented, true);
  assert.equal(area.value, "@alan ");
  assert.deepEqual(area.dispatched, ["input"]);
  assert.equal(menu.hidden, true);
  assert.equal(area.attrs["aria-expanded"], "false");
  area.value = "name@al"; area.selectionStart = area.selectionEnd = 7;
  send(area, "input"); await settle();
  assert.equal(fetches.length, 1);
  area.value = "@al"; area.selectionStart = area.selectionEnd = 3;
  send(area, "input"); await settle();
  assert.equal(menu.hidden, false);
  prevented = false;
  send(area, "keydown", {key:"Escape", keyCode:0, preventDefault() { prevented = true; }});
  assert.equal(prevented, true);
  assert.equal(menu.hidden, true);
})().catch(error => { console.error(error); process.exit(1); });
`
	if out, err := exec.Command("node", "-e", test).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestMentionCleanupOnRemovalMergeAndErasure(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	for _, name := range []string{"alice", "bob", "carol"} {
		founder(t, s, name)
	}
	// Removing a story clears mentions on its surviving comments too.
	story := &item{content: content{Title: "Removed", Text: "@carol"}}
	_, err := s.insert(story, "alice", "", "", now)
	must(t, err)
	comment := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Hidden with the story @carol"}}
	_, err = s.insert(comment, "bob", "", "", now)
	must(t, err)
	if _, err = s.run(moderate, "remove", now, "alice", story.ID, ""); err != nil {
		t.Fatal(err)
	}
	must(t, s.finishModeration())
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"mentions:carol")); n != 0 {
		t.Fatal("removed story kept comment mention history")
	}
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"alerts:carol")); n != 0 {
		t.Fatal("removed story kept comment mention alerts")
	}
	// Merging away a story clears its own mentions; comment mentions move with it.
	source := &item{content: content{Title: "Source", Text: "@carol"}}
	_, err = s.insert(source, "alice", "", "", now)
	must(t, err)
	moved := &item{Root: source.ID, Parent: source.ID, content: content{Text: "Moved @carol"}}
	_, err = s.insert(moved, "bob", "", "", now)
	must(t, err)
	target := &item{content: content{Title: "Target"}}
	_, err = s.insert(target, "alice", "", "", now)
	must(t, err)
	if _, err = s.run(moderate, "merge", now, "alice", source.ID, "", target.ID); err != nil {
		t.Fatal(err)
	}
	must(t, s.finishModeration())
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"mentions:carol")); n != 1 {
		t.Fatalf("merged source mentions = %d, want only the moved comment", n)
	}
	if val, err := redis.Int64(s.do("ZSCORE", s.prefix+"mentions:carol", moved.ID)); err != nil || val == 0 {
		t.Fatal("moved comment lost its mention")
	}
	// Retiring an author removes their mention alerts and their items' mentions.
	post := &item{content: content{Title: "Retiring", Text: "Tag @carol"}}
	_, err = s.insert(post, "bob", "", "", now)
	must(t, err)
	reply := &item{Root: post.ID, Parent: post.ID, content: content{Text: "Reply @carol"}}
	_, err = s.insert(reply, "alice", "", "", now)
	must(t, err)
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"mentions:carol")); n != 3 {
		t.Fatalf("mentions before retirement = %d", n)
	}
	bobPost := &item{content: content{Title: "Tag retiring", Text: "@alice hello"}}
	_, err = s.insert(bobPost, "bob", "", "", now)
	must(t, err)
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"mentions:alice")); n != 1 {
		t.Fatal("mention of retiring account missing")
	}
	u, err := s.lookup("alice")
	must(t, err)
	must(t, s.retireAccount(u, now, ""))
	must(t, s.finishModeration())
	drainDeletion(t, s, now)
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"mentions:carol")); n != 2 {
		t.Fatalf("mentions after retirement = %d, want the moved comment and remaining story", n)
	}
	if n, _ := redis.Int(s.do("ZCARD", s.prefix+"mentions:alice")); n != 0 {
		t.Fatal("retired member mention history remained")
	}
	if c, err := redis.Int(s.do("ZCARD", s.prefix+"alerts:alice")); err != nil || c != 0 {
		t.Fatal("retired member alerts remained")
	}
	if _, err := redis.Float64(s.do("ZSCORE", s.prefix+"usernames", "alice")); err != redis.ErrNil {
		t.Fatalf("retired username stayed suggestible: %v", err)
	}
}
