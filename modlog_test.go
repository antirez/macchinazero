package main

import (
	"strings"
	"testing"

	"github.com/gomodule/redigo/redis"
)

func TestPublicModerationLog(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	a, err := newApp(s, "https://example.test")
	must(t, err)
	view := func(suffix string) string {
		t.Helper()
		return getPage(t, a, "/modlog"+suffix, 200, nil).Body.String()
	}
	const music = "?sub=music"
	getPage(t, a, "/modlog?sub=unknown", 404, nil)
	getPage(t, a, "/modlog?sub=admin", 404, nil)
	_, err = s.run(changeRole, "nominate", now, "alice", "music", "david", 0)
	must(t, err)
	if strings.Contains(view(music), "david") {
		t.Fatal("private nomination leaked")
	}
	_, err = s.run(changeRole, "approve", now, "bruno", "music", "david", 1)
	must(t, err)
	root := &item{Sub: "music", content: content{Title: "Original title"}}
	_, err = s.insert(root, "operator", "", "", now)
	must(t, err)
	comment := &item{Root: root.ID, Parent: root.ID, content: content{Text: "Reported body"}}
	_, err = s.insert(comment, "operator", "", "", now)
	must(t, err)
	_, err = s.run(moderate, "report", now, "carol", comment.ID, 1, false, "spam")
	must(t, err)
	_, err = s.run(moderate, "remove", now, "elena", comment.ID)
	refused(t, err)
	_, err = s.run(moderate, "keep", now, "david", comment.ID)
	must(t, err)
	_, err = s.run(moderate, "remove", now, "david", comment.ID)
	must(t, err)
	_, err = s.run(changeRole, "remove", now, "operator", "music", "david", 2)
	must(t, err)
	page := view(music)
	for _, want := range []string{"appointed", "/u/bruno", "/u/david", "as moderator", "kept", "hid <a", "?focus=2#c2"} {
		if !strings.Contains(page, want) {
			t.Fatalf("missing public entry %q", want)
		}
	}
	for _, private := range []string{"elena", "alice", "carol", "Reported body", "Original title", "spam"} {
		if strings.Contains(page, private) {
			t.Fatalf("leaked %q", private)
		}
	}
	if strings.Index(page, "hid <a") > strings.Index(page, "kept") || strings.Contains(view(""), "david") {
		t.Fatal("incorrect order or Home scope")
	}
	mod, err := s.lookup("david")
	must(t, err)
	must(t, s.retireAccount(mod, now, ""))
	if page = view(music); strings.Contains(page, "david") || !strings.Contains(page, "[deleted]") {
		t.Fatal("account deletion left a moderator name behind")
	}
}

func TestStoryDecisionLog(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	a, err := newApp(s, "https://example.test")
	must(t, err)
	for _, sub := range []string{"", "music", "music"} {
		_, err := s.insert(&item{Sub: sub, content: content{Title: "Story"}}, "operator", "", "", now)
		must(t, err)
	}
	for range 13 {
		_, err = s.run(moderate, "pin", now, "operator", 1, "top", 0, 0)
		must(t, err)
		_, err = s.run(moderate, "unpin", now, "operator", 1, "top", 1, 0)
		must(t, err)
	}
	_, err = s.run(moderate, "merge", now, "operator", 2, "", 1)
	must(t, err)
	_, err = s.run(moderate, "remove", now, "operator", 3, "")
	must(t, err)
	for _, path := range []string{"/modlog", "/modlog?sub=music"} {
		page := getPage(t, a, path, 200, nil).Body.String()
		if !strings.Contains(page, "merged story #2") || strings.Contains(page, "removed story #3") != strings.HasSuffix(path, "music") {
			t.Fatal("incorrect merge or removal scope", path)
		}
	}
	page := getPage(t, a, "/modlog?page=2", 200, nil).Body.String()
	if !strings.Contains(page, "unpinned") || !strings.Contains(page, "Previous") {
		t.Fatal("missing older decisions")
	}
	count, err := redis.Int(s.do("ZCARD", s.prefix+"modlog:home"))
	must(t, err)
	if count != 0 {
		t.Fatal("Home and #home shared a log")
	}
}
