package main

import (
	"strings"
	"testing"
	"time"
)

func TestProfileTabs(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "reader")
	a, err := newApp(s, "https://example.test")
	must(t, err)
	view := func(path string) string { return getPage(t, a, path, 200, nil).Body.String() }
	if !strings.Contains(view("/u/writer"), "Nothing here yet.") ||
		!strings.Contains(view("/u/writer?show=stories"), "No stories yet.") ||
		!strings.Contains(view("/u/writer?show=comments"), "No comments yet.") {
		t.Fatal("empty profile needs a distinct message for each tab")
	}

	var oldestStory, oldestComment, newestStory, newestComment *item
	for i := range feedSize + 1 {
		story := &item{content: content{Title: "Story number " + num(int64(i))}}
		_, err = s.insert(story, "writer", "", "", now)
		must(t, err)
		reply := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Reply number " + num(int64(i))}}
		_, err = s.insert(reply, "writer", "", "", now)
		must(t, err)
		if i == 0 {
			oldestStory, oldestComment = story, reply
		}
		newestStory, newestComment = story, reply
	}
	all := view("/u/writer")
	if !strings.Contains(all, `href="/u/writer" aria-current="page">Show all</a>`) ||
		!strings.Contains(all, `<article class="story"`) || !strings.Contains(all, `<article class="comment"`) ||
		!strings.Contains(all, `href="/u/writer?page=2"`) {
		t.Fatal("profile should default to the combined history")
	}
	stories := view("/u/writer?show=stories")
	comments := view("/u/writer?show=comments")
	for _, tab := range []struct {
		mode, html, row, other, first, last string
	}{
		{"stories", stories, `<article class="story"`, `<article class="comment"`, newestStory.Title, oldestStory.Title},
		{"comments", comments, `<article class="comment"`, `<article class="story"`, newestComment.Text, oldestComment.Text},
	} {
		if !strings.Contains(tab.html, `href="/u/writer?show=`+tab.mode+`" aria-current="page"`) ||
			strings.Count(tab.html, tab.row) != feedSize || strings.Contains(tab.html, tab.other) ||
			!strings.Contains(tab.html, tab.first) || strings.Contains(tab.html, tab.last) {
			t.Errorf("incorrect first page of %s", tab.mode)
		}
		if !strings.Contains(tab.html, `href="/u/writer?page=2&amp;show=`+tab.mode+`"`) {
			t.Errorf("missing next page for %s", tab.mode)
		}
		second := view("/u/writer?page=2&show=" + tab.mode)
		if strings.Count(second, tab.row) != 1 || !strings.Contains(second, tab.last) ||
			!strings.Contains(second, `href="/u/writer?page=1&amp;show=`+tab.mode+`"`) {
			t.Errorf("incorrect second page of %s", tab.mode)
		}
	}
	if !strings.Contains(comments, `rel="canonical" href="`+a.origin+`/u/writer?show=comments"`) ||
		!strings.Contains(comments, `href="`+newestComment.Link()+`">context</a>`) {
		t.Fatal("comment tab lost its canonical URL or context link")
	}
	_, err = s.insert(&item{Root: newestStory.ID, Parent: newestComment.ID, content: content{Text: "My first reply"}}, "reader", "", "", now)
	must(t, err)
	if !strings.Contains(view("/u/reader"), "My first reply") || !strings.Contains(view("/u/reader?show=stories"), "No stories yet.") {
		t.Fatal("the empty Stories tab should stay separate from a member's replies")
	}
}
