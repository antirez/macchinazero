package main

import (
	"net/url"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestSearchEditing(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no JavaScript runtime")
	}
	const test = `
const assert = require("node:assert/strict");
const events = {};
const input = {
  value:"redis",
  addEventListener(type,fn){events[type]=fn;},
  setCustomValidity(){},
  getAttribute(name){return this[name];},
  setAttribute(name,value){this[name]=value;},
  removeAttribute(name){delete this[name];}
};
const menu = {children:[],hidden:true,addEventListener(){}};
const fields = {input,".search-token":{},".search-hint":{},"#search-filters":menu};
const document = {
  activeElement:input,
  querySelector:s=>s===".search-query" ? {querySelector:s=>fields[s]} : null,
  querySelectorAll:()=>[], addEventListener(){}, removeEventListener(){}
};
const window = {addEventListener(type,fn){events[type]=fn;}};
let frame;
require("node:vm").runInNewContext(["controls","app"].map(name =>
  require("node:fs").readFileSync("web/"+name+".js","utf8")).join("\n"),
  {document,window,requestAnimationFrame(fn){frame=fn;}});
function check(value,open,event="input") {
  input.value=value;
  events[event]({type:event});
  assert.equal(menu.hidden,!open);
  assert.equal(input["aria-expanded"],String(open));
}
check("redis",false,"focus");
check("redi",false);
check("",true);
check("author:",false);
check("new",false,"pageshow");
document.activeElement=null;
check("",false,"blur");

// Re-focusing can report a temporary caret inside the prefix. Keep the
// badge and placeholder until the browser has placed the actual caret.
check("site:",false);
const badge=fields[".search-token"], hint=fields[".search-hint"];
document.activeElement=input;
input.selectionStart=0;
check("site:",false,"focus");
assert(!badge.hidden && !hint.hidden);
input.selectionStart=input.value.length;
frame();
assert(!badge.hidden && !hint.hidden);
input.selectionStart=2;
events.selectionchange();
assert(badge.hidden && hint.hidden);
`
	if out, err := exec.Command("node", "-e", test).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestDomainSearch(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	_, err := s.do("ZADD", s.prefix+"subs", now, "music")
	must(t, err)
	for _, it := range []*item{
		{content: content{Title: "Older", URL: "https://WWW.Example.org.:8443/a"}},
		{Sub: "music", content: content{Title: "Newer", URL: "http://example.org/b"}},
		{content: content{Title: "From example.org", Text: "Read https://example.org/"}},
		{Root: 3, Parent: 3, content: content{Text: "https://example.org/comment"}},
		{content: content{Title: "Elsewhere", URL: "https://notexample.org/example.org?q=https://example.org/"}},
		{content: content{Title: "Suffix", URL: "https://example.org.other.test/"}},
		{content: content{Title: "Blog", URL: "https://blog.example.org/"}},
	} {
		_, err := s.insert(it, "writer", "", "", now)
		must(t, err)
	}
	a, err := newApp(s, "https://example.test")
	must(t, err)
	search := func(query string, status int) string {
		t.Helper()
		return getPage(t, a, "/search?q="+url.QueryEscape(query), status, nil).Body.String()
	}
	for _, query := range []string{"site:example.org", " SITE:WWW.Example.ORG. "} {
		html := search(query, 200)
		first, second := strings.Index(html, ">Newer</a>"), strings.Index(html, ">Older</a>")
		if first < 0 || second < first || strings.Count(html, `class="headline"`) != 2 {
			t.Fatalf("%q should return only the two matching URL hosts in publication order", query)
		}
	}
	if !strings.Contains(search("site:blog.example.org", 200), ">Blog</a>") ||
		!strings.Contains(search("site:missing.test", 200), "No stories match") ||
		!strings.Contains(search("from", 200), ">From example.org</a>") {
		t.Fatal("subdomain, empty result or ordinary title search failed")
	}
	for _, q := range []string{"site:", "site:example.org/path", "site:example.org extra", "site:https://example.org", "site:a..org"} {
		page := search(q, 400)
		if !strings.Contains(page, `name="q" value="`+q+`"`) || !strings.Contains(page, "Enter a domain") {
			t.Errorf("missing editable query or feedback for %q", q)
		}
	}
}

func TestAuthorSearch(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "user_1")
	founder(t, s, "editor")
	_, err := s.do("ZADD", s.prefix+"subs", now, "music")
	must(t, err)
	for _, it := range []*item{
		{content: content{Title: "Text story"}},
		{Sub: "music", content: content{Title: "Link story", URL: "https://example.org"}},
		{Root: 2, Parent: 2, content: content{Text: "A signed comment"}},
		{Author: "ghost-abcdef", content: content{Title: "Anonymous story"}},
		{content: content{Title: "Removed story"}},
	} {
		_, err = s.insert(it, "user_1", "", "", now)
		must(t, err)
	}
	_, err = s.run(moderate, "remove", now, "editor", 5, "removed story")
	must(t, err)
	_, err = s.insert(&item{content: content{Title: "Author interview with user_1"}}, "editor", "", "", now)
	must(t, err)
	a, err := newApp(s, "https://example.test")
	must(t, err)
	search := func(query string, status int) string {
		return getPage(t, a, "/search?q="+url.QueryEscape(query), status, nil).Body.String()
	}
	page := search(" AUTHOR:User_1 ", 200)
	first, second := strings.Index(page, ">Link story</a>"), strings.Index(page, ">Text story</a>")
	if first < 0 || second < first || strings.Count(page, "<article") != 2 {
		t.Fatal("expected only the author's two visible stories, newest first")
	}
	if !strings.Contains(search("author:unknown", 200), "No stories match") ||
		!strings.Contains(search("author", 200), ">Author interview with user_1</a>") {
		t.Fatal("unknown author or plain keyword lookup failed")
	}
	for _, q := range []string{"author:", "author:ab", "author:_name", "author:ghost-abcdef", "author:user_1 extra", "author:user_1:foo"} {
		page := search(q, 400)
		if !strings.Contains(page, `name="q" value="`+q+`"`) || !strings.Contains(page, "Enter a username") {
			t.Errorf("missing editable query or feedback for %q", q)
		}
	}
}

func TestSearchFilterPagination(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	for i := 1; i <= feedSize+1; i++ {
		n := num(int64(i))
		_, err := s.insert(&item{content: content{Title: "Story " + n, URL: "https://example.org/" + n}}, "writer", "", "", now)
		must(t, err)
	}
	a, err := newApp(s, "https://example.test")
	must(t, err)
	for _, q := range []string{"site:example.org", "author:writer"} {
		first := getPage(t, a, "/search?q="+q, 200, nil).Body.String()
		second := getPage(t, a, "/search?page=2&q="+url.QueryEscape(q), 200, nil).Body.String()
		if !strings.Contains(first, `href="/search?page=2&amp;q=`+url.QueryEscape(q)+`"`) ||
			strings.Contains(first, ">Story 1</a>") || !strings.Contains(second, ">Story 1</a>") {
			t.Errorf("%s should carry over to the next page", q)
		}
	}
}

func TestDomainUpgrade(t *testing.T) {
	s, err := openStore("range:", testRedis(t), "2="+testRedis(t))
	must(t, err)
	t.Cleanup(s.close)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "editor")
	key := s.prefix + "domain:example.org"
	// Simulate older posts on two shards, with a gap in allocated IDs.
	for _, id := range []int64{1, 260} {
		_, err = s.do("SET", s.prefix+"seq", id-1)
		must(t, err)
		it := &item{content: content{Title: "Old", URL: "https://www.example.org/" + num(id)}}
		_, err = s.insert(it, "writer", "", "", now)
		must(t, err)
		_, err = s.do("HDEL", s.prefix+"i:"+num(id), "domain")
		must(t, err)
	}
	_, err = s.do("DEL", key)
	must(t, err)
	must(t, s.upgradeDomains())
	must(t, s.upgradeDomains())
	ids, err := redis.Int64s(s.do("ZREVRANGE", key, 0, -1))
	must(t, err)
	if len(ids) != 2 || ids[0] != 260 || ids[1] != 1 {
		t.Fatalf("unexpected domain index after upgrade: %v", ids)
	}
	_, err = s.run(moderate, "remove", now, "editor", 260, "old")
	must(t, err)
	count, err := redis.Int(s.do("ZCARD", key))
	must(t, err)
	if count != 1 {
		t.Fatal("moderator removal should also unlist an upgraded story")
	}
}
