package main

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Exercise both paths that render comments. Fields that normally have a
// restricted alphabet are deliberately hostile here, including the avatar.
func TestCommentEscaping(t *testing.T) {
	a, err := newApp(nil, "https://example.test")
	must(t, err)
	const attack = `"><script>alert('unsafe')</script>&`
	q := &request{app: a, User: &account{Name: "reader", Balance: 15}, CSRF: attack}
	it := &item{ID: 2, Root: 1, Parent: 1, Status: "live", Author: attack, Avatar: attack, ParentAuthor: attack, Vote: attack, Reaction: attack, content: content{Text: attack + " **" + attack + "**"}}
	it.Source = &item{Status: "live", ID: 1, Root: 1, Author: attack, content: content{Title: attack}}
	p := &page{request: q, View: "thread", Story: &item{ID: 1, Root: 1, Status: "live"}, Path: "/item/1", Return: "/item/1?q=" + attack}
	for _, user := range []*account{q.User, nil} {
		q.User = user
		for _, view := range []string{"thread", "feed"} {
			p.View = view
			html, err := (row{p, it}).CommentHTML()
			must(t, err)
			s := string(html)
			if strings.Contains(s, "<script") || strings.Contains(s, "</script") || !strings.Contains(s, "&lt;script&gt;") || !strings.Contains(s, "<strong>") {
				t.Fatalf("unsafe or missing comment in %s", view)
			}
			if strings.Contains(s, `name="csrf"`) != (user != nil) {
				t.Fatal("wrong viewer's controls")
			}
		}
	}
}

// A batch can cross several body buckets in either direction. Check both
// item order and the reader-specific arrays, including a repeated ID.
func TestBatchReads(t *testing.T) {
	s := testStore(t)
	founder(t, s, "writer")
	founder(t, s, "reader")
	now := time.Now().Unix()
	_, err := s.do("SET", s.prefix+"seq", 4093)
	must(t, err)
	_, err = s.insert(&item{content: content{Title: "Buckets"}}, "writer", "", "", now)
	must(t, err)
	for _, text := range []string{"a", "b", "c"} {
		_, err = s.insert(&item{Root: 4094, Parent: 4094, content: content{Text: text}}, "writer", "", "", now)
		must(t, err)
	}
	for key, id := range map[string]int{"saved:reader": 4095, "alerts:reader": 4097} {
		_, err = s.do("ZADD", s.prefix+key, 1, id)
		must(t, err)
	}
	for _, name := range []string{"reader", "writer", ""} {
		items, err := s.items([]int64{4095, 4097, 4096, 4095}, name)
		must(t, err)
		for i, it := range items {
			if it.Text != []string{"a", "c", "b", "a"}[i] || it.Saved != (name == "reader" && it.ID == 4095) || it.Unread != (name == "reader" && it.ID == 4097) {
				t.Fatalf("wrong reply for %q at offset %d", name, i)
			}
		}
	}
	_, err = s.do("SET", s.prefix+"alerts:reader", "wrong type")
	must(t, err)
	if _, err := s.items([]int64{4095, 4096}, "reader"); err == nil {
		t.Fatal("ignored error in Redis pipeline")
	}
}

// A repeatable mix of short replies, nested branches and Markdown.
// Setup and authentication are outside both timers. The full read uses
// real Redis over a private Unix socket, with the guest cache bypassed.
func BenchmarkDiscussion(b *testing.B) {
	for _, n := range []int{200, 300} {
		b.Run(num(int64(n)), func(b *testing.B) {
			a, story, now := discussionFixture(b, n)
			for _, lang := range []locale{english, italian} {
				_, err := a.do("SET", a.prefix+"language", lang.code())
				must(b, err)
				for _, who := range []string{"guest", "member"} {
					b.Run(who+"/"+lang.code(), func(b *testing.B) { benchmarkRead(b, a, story, now, who, n, lang) })
				}
			}
		})
	}
}

func discussionFixture(b *testing.B, n int) (*app, *item, int64) {
	db := testStore(b)
	a, err := newApp(db, "http://127.0.0.1")
	must(b, err)
	now := time.Now().Unix()
	founder(b, db, "reader")
	story := &item{content: content{Title: "Una discussione"}}
	_, err = db.insert(story, "reader", "", "", now)
	must(b, err)
	// The reader occupies one of the available founder slots.
	const authors = founderLimit - 1
	for i := range n {
		name := "user" + num(int64(i%authors))
		if i < authors {
			founder(b, db, name)
		}
		it := &item{Root: story.ID, Parent: story.ID}
		if i%4 != 0 {
			it.Parent = int64(i + 1)
		}
		it.Text = strings.Repeat("Un commento con un po' di testo, accenti e punteggiatura. ", 1+i%6)
		if i%8 == 0 {
			it.Text += "\n> citazione\n**esempio** [link](https://example.org/)"
		}
		_, err = db.insert(it, name, "", "", now)
		must(b, err)
	}
	return a, story, now
}

func benchmarkRead(b *testing.B, a *app, story *item, now int64, who string, n int, lang locale) {
	path := story.Permalink()
	out := httptest.NewRecorder()
	out.Body = nil // Discard the response without another large copy.
	q := &request{lang: lang, app: a, w: out, r: httptest.NewRequest("GET", path, nil), Now: now}
	if who == "member" {
		var err error
		q.User, err = a.lookup("reader")
		must(b, err)
		q.CSRF = token()
	}
	root, err := q.get(story.ID, q.viewer())
	must(b, err)
	p := &page{request: q, Path: path, Return: story.Link()}
	must(b, p.thread(root, nil))
	if q.User != nil {
		must(b, p.navigation())
	}
	var buf bytes.Buffer
	must(b, p.writeHTML(&buf))
	if bytes.Count(buf.Bytes(), []byte(`class="comment"`)) != n {
		b.Fatal("missing comments")
	}
	b.Run("HTML", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			buf.Reset()
			if err := p.writeHTML(&buf); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("RedisAndHTML", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := q.read(path); err != nil {
				b.Fatal(err)
			}
		}
	})
}
