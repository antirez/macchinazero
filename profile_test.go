package main

import (
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestProfileFilter(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "reader")
	a, err := newApp(s, "https://example.test")
	must(t, err)
	publish := func(it *item, author string) string {
		t.Helper()
		_, err := s.insert(it, author, "", "", now)
		must(t, err)
		if it.Story() {
			return "i" + num(it.ID)
		}
		return "c" + num(it.ID)
	}
	// Only a kind with something to show is a link.
	links := func(name string, stories, comments bool) {
		t.Helper()
		body := getPage(t, a, "/u/"+name, 200, nil).Body.String()
		for label, want := range map[string]bool{"Stories": stories, "Comments": comments} {
			link := strings.Contains(body, `href="/u/`+name+`?show=`+strings.ToLower(label)+`"`)
			if link != want || strings.Contains(body, "<span>"+label+"</span>") == want {
				t.Errorf("%s of %s: link is %t, want %t", label, name, link, want)
			}
		}
	}
	links("writer", false, false)

	// Enough entries for several pages of each kind and more than one
	// batch of the author index.
	var all, stories, comments []string
	for i := range feedSize + 5 {
		story := &item{content: content{Title: "Story " + num(int64(i))}}
		id := publish(story, "writer")
		all, stories = append(all, id), append(stories, id)
		if i == 0 {
			links("writer", true, false)
			publish(&item{Root: story.ID, Parent: story.ID, content: content{Text: "Only a comment"}}, "reader")
			links("reader", false, true)
		}
		for range 5 {
			id := publish(&item{Root: story.ID, Parent: story.ID, content: content{Text: "A comment"}}, "writer")
			all, comments = append(all, id), append(comments, id)
		}
	}
	last := publish(&item{content: content{Title: "No comments"}}, "writer")
	all, stories = append(all, last), append(stories, last)
	links("writer", true, true)
	slices.Reverse(all)
	slices.Reverse(stories)
	slices.Reverse(comments)

	entry := regexp.MustCompile(`<article class="[^"]*" id="([ic]\d+)"`)
	more := regexp.MustCompile(`<a href="([^"]*)">More →</a>`)
	check := func(path string, want []string) {
		t.Helper()
		var got []string
		for next := path; next != ""; {
			body := getPage(t, a, next, 200, nil).Body.String()
			rows := entry.FindAllStringSubmatch(body, -1)
			for _, row := range rows {
				got = append(got, row[1])
			}
			next = ""
			if link := more.FindStringSubmatch(body); link != nil {
				if len(rows) != feedSize {
					t.Fatalf("%s has a page of %d entries", path, len(rows))
				}
				next = html.UnescapeString(link[1])
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s lists %v, want %v", path, got, want)
		}
	}
	check("/u/writer", all)
	check("/u/writer?show=stories", stories)
	check("/u/writer?show=comments", comments)
	check("/u/writer?show=other", all)

	mod := authorRequest(t, s, "reader", now)
	for _, id := range []string{stories[0], comments[0]} {
		must(t, mod.decide(url.Values{"decision": {"remove"}, "id": {id[1:]}}))
	}
	check("/u/writer?show=stories", stories[1:])
	check("/u/writer?show=comments", comments[1:])
}
