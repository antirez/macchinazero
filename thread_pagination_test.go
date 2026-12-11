package main

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestThreadContinuesAcrossPages(t *testing.T) {
	s := testStore(t)
	a, err := newApp(s, "https://example.test")
	must(t, err)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "earlier")
	story := &item{content: content{Title: "Long discussion"}}
	_, err = s.insert(story, "writer", "", "", now)
	must(t, err)
	reply := func(who string, parent *item, text string) *item {
		t.Helper()
		it := &item{Root: story.ID, Parent: parent.ID, content: content{Text: text}}
		_, err := s.insert(it, who, "", "", now)
		must(t, err)
		return it
	}

	parent := reply("earlier", story, "Parent on the first page")
	for i := 1; i < threadSize; i++ {
		reply("writer", story, "Initial discussion")
	}
	first := reply("writer", parent, "First continuation")
	second := reply("writer", parent, "Second continuation")
	nested := reply("writer", first, "Nested continuation")
	for i := 3; i < threadSize; i++ {
		reply("writer", story, "Another top-level comment")
	}
	last := reply("writer", parent, "Final continuation")

	get := func(path string) string {
		t.Helper()
		page, _, _ := strings.Cut(path, "#")
		return getPage(t, a, page, 200, nil).Body.String()
	}
	anchors := regexp.MustCompile(`<a\b[^>]*>`)
	more := func(html string, destination *item) bool {
		for _, link := range anchors.FindAllString(html, -1) {
			if strings.Contains(link, `class="more-replies"`) && strings.Contains(link, `href="`+destination.Link()+`"`) {
				return true
			}
		}
		return false
	}

	page1 := get(story.Link())
	if strings.Count(page1, `class="comment"`) != threadSize || !more(page1, first) {
		t.Error("first page must link the original branch to the first reply on page two")
	}
	page2 := get(first.Link())
	_, context, ok := strings.Cut(page2, `class="continuation"`)
	if !ok || strings.Count(page2, `class="continuation"`) != 1 {
		t.Error("two siblings replying to the same off-page parent should share one continuation")
	}
	context, _, _ = strings.Cut(context, "</section>")
	for _, want := range []string{`href="` + parent.Link() + `"`, parent.Text, first.Text, second.Text, nested.Text, `class="branch"`} {
		if !strings.Contains(context, want) {
			t.Errorf("continuation missing %q", want)
		}
	}
	if strings.Count(page2, `class="comment"`) != threadSize || strings.Contains(page2, `id="c`+num(parent.ID)+`"`) ||
		strings.Contains(context, "Another top-level comment") || !more(context, last) {
		t.Error("page two must preserve the chronological window and link its continuation to page three")
	}
	beforeNested, _, foundNested := strings.Cut(context, nested.Text)
	_, afterParent, foundParent := strings.Cut(beforeNested, first.Text)
	if !foundNested || !foundParent || !strings.Contains(afterParent, `class="branch"`) || strings.Contains(afterParent, "</article>") {
		t.Error("the local descendant must stay nested inside its actual parent")
	}
	page3 := get(last.Link())
	if strings.Count(page3, `class="comment"`) != 1 || !strings.Contains(page3, parent.Text) ||
		!strings.Contains(page3, last.Text) || strings.Contains(page3, `class="more-replies"`) {
		t.Error("the last page should contain one reply with its parent context and no further continuation")
	}

	_, err = s.run(moderate, "edit", now, "earlier", parent.ID, "", 0, "Edited earlier comment")
	must(t, err)
	page2 = get(first.Link())
	if strings.Contains(page2, parent.Text) || !strings.Contains(page2, "Edited earlier comment") {
		t.Fatal("the continuation should show the current version of the parent")
	}
	_, err = s.run(moderate, "delete", now, "earlier", parent.ID, "", 1)
	must(t, err)
	page2 = get(first.Link())
	if strings.Contains(page2, parent.Text) || strings.Contains(page2, "Edited earlier comment") || strings.Contains(page2, "/u/earlier") ||
		!strings.Contains(page2, "[deleted by user]") || !strings.Contains(page2, second.Text) {
		t.Error("deleted off-page parent should leave only a placeholder above the replies")
	}
}
