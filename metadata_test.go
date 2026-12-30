package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"image/png"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSocialPreviews(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "editor")
	a, err := newApp(s, "https://example.test")
	must(t, err)
	head := func(path string) string {
		t.Helper()
		h, _, _ := strings.Cut(getPage(t, a, path, 200, nil).Body.String(), "</head>")
		return h
	}
	_, err = s.run(communities, "propose", now, "editor", "retro", 1)
	must(t, err)
	if h := head("/s/retro"); !strings.Contains(h, `name="robots" content="noindex"`) || strings.Contains(h, "og:") {
		t.Fatal("pending community has a public preview")
	}
	getPage(t, a, "/card/s/retro.png", 404, nil)
	_, err = s.run(communities, "back", now, "writer", "retro")
	must(t, err)
	it := &item{Sub: "retro", content: content{Title: "Città & <news>", Text: "Hello </script><script>bad()</script>"}}
	_, err = s.insert(it, "writer", "", "", now)
	must(t, err)
	reply := &item{Root: it.ID, Parent: it.ID, content: content{Text: "Only in the discussion"}}
	_, err = s.insert(reply, "writer", "", "", now)
	must(t, err)
	for path, cardPath := range map[string]string{
		"/":            "/static/social.png",
		it.Permalink(): "/card/item/1.png",
		"/s/retro":     "/card/s/retro.png",
		"/u/writer":    "/card/u/writer.png",
	} {
		h := head(path)
		for _, want := range []string{
			`property="og:url" content="` + a.origin + path + `"`,
			`name="description"`,
			`property="og:image" content="` + a.origin + cardPath + `"`,
			`name="twitter:image" content="` + a.origin + cardPath + `"`,
			`name="twitter:card" content="summary_large_image"`,
		} {
			if !strings.Contains(h, want) {
				t.Fatalf("%s missing %s", path, want)
			}
		}
		w := getPage(t, a, cardPath, 200, nil)
		if w.Header().Get("Set-Cookie") != "" || w.Header().Get("Content-Type") != "image/png" {
			t.Fatal(cardPath)
		}
		img, err := png.Decode(bytes.NewReader(w.Body.Bytes()))
		must(t, err)
		if img.Bounds().Dx() != 1200 || img.Bounds().Dy() != 630 {
			t.Fatal(img.Bounds())
		}
	}
	h := head(it.Permalink() + "?focus=" + num(reply.ID))
	if !strings.Contains(head(it.Permalink()+"?show=new"), `rel="canonical" href="`+a.origin+it.Permalink()+`"`) {
		t.Fatal("alternate thread order changed the canonical link")
	}
	if h != head(it.Permalink()) || strings.Contains(h, reply.Text) || strings.Contains(h, "<script>bad") || !strings.Contains(h, "Città &amp; &lt;news&gt;") {
		t.Fatal("comment changed or leaked into metadata")
	}
	_, rest, _ := strings.Cut(h, `<script type="application/ld+json">`)
	data, _, _ := strings.Cut(rest, "</script>")
	var ld struct{ Text, URL string }
	must(t, json.Unmarshal([]byte(data), &ld))
	if ld.Text != it.Text || ld.URL != a.origin+it.Permalink() {
		t.Fatal(ld)
	}
	if !strings.Contains(head("/s/retro?show=new"), `property="og:title" content="New · /retro · Macchina Zero"`) {
		t.Error("incorrect title for the community feed")
	}
	for _, path := range []string{"/login", "/search?q=inside", "/s/nonexistent", "/submit"} {
		h := head(path)
		if strings.Contains(h, "og:") || strings.Contains(h, "ld+json") || !strings.Contains(h, `name="robots" content="noindex"`) {
			t.Fatal(path)
		}
	}
	for _, path := range []string{"/card/item/2.png", "/card/item/0.png", "/card/u/unknown.png", "/card/s/unknown.png", "/card/s/.png", "/card/item/1/rss.png", "/static/card.png"} {
		getPage(t, a, path, 404, nil)
	}
	_, err = s.run(moderate, "remove", now, "editor", it.ID, "")
	must(t, err)
	getPage(t, a, "/card/item/1.png", 404, nil)

	unsupported := &item{content: content{Title: "Jazz 🎷"}}
	_, err = s.insert(unsupported, "writer", "", "", now)
	must(t, err)
	h = head(unsupported.Permalink())
	if !strings.Contains(h, `property="og:image" content="https://example.test/static/social.png"`) || !strings.Contains(h, unsupported.Title) {
		t.Fatal("unsupported title lost its text or fallback image")
	}
	getPage(t, a, "/card"+unsupported.Link()+".png", 404, nil)
}

func TestFeedAndStoryHeadings(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	a, err := newApp(s, "https://example.test")
	must(t, err)
	story := &item{Sub: "music", content: content{Title: "Jazz"}}
	_, err = s.insert(story, "operator", "", "", now)
	must(t, err)

	for path, heading := range map[string]string{
		"/":                 `<img class="brand"`,
		"/new":              "New",
		"/comments":         "Comments",
		"/search":           "Search stories",
		"/s/home":           "<span>/home</span>",
		"/s/music":          "<span>/music</span>",
		"/s/music?show=new": "<span>/music</span>",
		story.Permalink():   ">Jazz</a>",
	} {
		body := getPage(t, a, path, 200, nil).Body.String()
		_, h, _ := strings.Cut(body, "<h1")
		h, _, _ = strings.Cut(h, "</h1>")
		if strings.Count(body, "<h1") != 1 || !strings.Contains(h, heading) {
			t.Errorf("%s: wrong primary heading %q", path, h)
		}
		if path == "/s/music" && !strings.Contains(body, `<h2><a class="headline"`) {
			t.Error("listing lost its story subheading")
		}
	}
}

func TestHomeSearchSnippet(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	a, err := newApp(s, "https://example.test")
	must(t, err)
	var story *item
	for i := range feedSize + 1 {
		story = &item{content: content{Title: "News " + num(int64(i))}}
		_, err = s.insert(story, "writer", "", "", now-int64(i))
		must(t, err)
	}
	home := getPage(t, a, "/", 200, nil).Body.String()
	for _, want := range []string{
		`<title>Top · Macchina Zero</title>`,
		`name="description" content="News and discussion from Italy’s hacker community."`,
		`property="og:title" content="Macchina Zero"`,
		`<div class="fresh just-posted" data-nosnippet>`,
		`<div class="story-main" data-nosnippet>`,
	} {
		if !strings.Contains(home, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(home, `name="robots"`) || strings.Contains(home, `class="story-main">`) {
		t.Error("only homepage story listings should be excluded from snippets")
	}
	for _, path := range []string{"/?page=2", "/new", "/search?q=news", story.Permalink()} {
		body := getPage(t, a, path, 200, nil).Body.String()
		if !strings.Contains(body, `class="story-main">`) || strings.Contains(body, "nosnippet") {
			t.Errorf("expected ordinary story markup on %s", path)
		}
	}
}

func TestPaginatedMetadata(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	a, err := newApp(s, "https://example.test")
	must(t, err)
	for i := range feedSize + 1 {
		story := &item{Sub: "music", content: content{Title: "News " + num(int64(i))}}
		_, err := s.insert(story, "operator", "", "", now)
		must(t, err)
	}
	for path, canonical := range map[string]string{
		"/s/music?show=new&page=2&extra=1": "/s/music?page=2&amp;show=new",
		"/u/operator?page=2":               "/u/operator?page=2",
		"/s/home":                          "/s/home", // Empty first page.
	} {
		page := getPage(t, a, path, 200, nil).Body.String()
		if !strings.Contains(page, `rel="canonical" href="`+a.origin+canonical+`"`) {
			t.Errorf("missing canonical for %s", path)
		}
	}
	for _, path := range []string{"/?page=5000", "/s/music?show=new&page=3", "/u/operator?page=3", "/modlog?sub=music&page=2"} {
		page := getPage(t, a, path, 200, nil).Body.String()
		if !strings.Contains(page, `name="robots" content="noindex"`) || strings.Contains(page, `rel="canonical"`) || strings.Contains(page, "og:url") {
			t.Errorf("empty page is still advertised at %s", path)
		}
	}
}

func TestFeedImage(t *testing.T) {
	a, err := newApp(testStore(t), "https://example.test")
	must(t, err)
	var feed rssDocument
	must(t, xml.Unmarshal(getPage(t, a, "/rss", 200, nil).Body.Bytes(), &feed))
	if feed.Image.URL != a.origin+"/static/rss.png" || feed.Image.Title != feed.Title || feed.Image.Link != a.origin+"/new" {
		t.Fatalf("%+v", feed)
	}
}

func TestCardText(t *testing.T) {
	for ch, rows := range cardFont {
		for _, row := range rows {
			if len(row) != len(rows[0]) {
				t.Fatalf("invalid glyph %q", ch)
			}
		}
	}
	for _, s := range []string{strings.Repeat("W", 140), strings.Repeat("È la città ", 14), "L’algoritmo è più veloce!"} {
		lines := cardLines(s, 178, 3)
		if len(lines) > 3 {
			t.Fatal(lines)
		}
		for _, line := range lines {
			if textWidth(line) > 178 {
				t.Fatal(line)
			}
		}
	}
	if !supportedText("È la città") || supportedText("🎈") {
		t.Fatal("unexpected glyph fallback")
	}
}

func TestCardPrivacy(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "writer")
	founder(t, s, "editor")
	q := authorRequest(t, s, "writer", now)
	must(t, q.login("writer", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	it := &item{Author: "ghost-abcdef", content: content{Title: "Città", Text: "Leggi [il testo](https://example.org/details) **qui**."}}
	_, err := s.insert(it, "writer", "", "", now)
	must(t, err)
	head, _, _ := strings.Cut(getPage(t, q.app, it.Permalink(), 200, session).Body.String(), "</head>")
	if !strings.Contains(head, "Leggi il testo qui.") {
		t.Fatal("missing visible text")
	}
	for _, hidden := range []string{"writer", it.Author, "application/ld+json", "example.org/details", session.Value, q.CSRF} {
		if hidden != "" && strings.Contains(head, hidden) {
			t.Fatal("non-public data in anonymous metadata")
		}
	}
	for _, path := range []string{"/account", "/following", "/saved", "/replies?show=all", "/submit"} {
		h, _, _ := strings.Cut(getPage(t, q.app, path, 200, session).Body.String(), "</head>")
		if !strings.Contains(h, `name="robots" content="noindex"`) || strings.Contains(h, "og:") || strings.Contains(h, "ld+json") {
			t.Fatal(path)
		}
	}
	for _, path := range []string{"/card/item/1.png", "/card/u/writer.png"} {
		guest := getPage(t, q.app, path, 200, nil)
		user := getPage(t, q.app, path, 200, session)
		if !bytes.Equal(guest.Body.Bytes(), user.Body.Bytes()) ||
			user.Header().Get("Set-Cookie") != "" || user.Header().Get("Cache-Control") != "private, no-store" ||
			user.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal(path)
		}
		w := httptest.NewRecorder()
		q.ServeHTTP(w, httptest.NewRequest("HEAD", q.origin+path, nil))
		if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Type") != "image/png" {
			t.Fatal(path)
		}
	}
	const path = "/card/u/writer.png"
	original := getPage(t, q.app, path, 200, nil).Body.Bytes()
	art := "z" + strings.Repeat("25ae", 64)
	_, err = s.run(avatarChange, "save", "writer", "writer", art, "")
	must(t, err)
	if bytes.Equal(original, getPage(t, q.app, path, 200, nil).Body.Bytes()) {
		t.Fatal("missing avatar")
	}
	_, err = s.run(avatarChange, "lock", "editor", "writer", "", art)
	must(t, err)
	if !bytes.Equal(original, getPage(t, q.app, path, 200, nil).Body.Bytes()) {
		t.Fatal("card retained moderated avatar")
	}
}

func TestBusyCards(t *testing.T) {
	s := testStore(t)
	founder(t, s, "writer")
	a, err := newApp(s, "https://example.test")
	must(t, err)
	const path = "/card/u/writer.png"
	for range cap(a.cards.slots) {
		a.cards.slots <- struct{}{}
	}
	if busy := getPage(t, a, path, 503, nil); busy.Header().Get("Retry-After") == "" {
		t.Fatal("missing card retry interval")
	}
	getPage(t, a, "/rss", 200, nil)
	getPage(t, a, "/login", 200, nil)
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest("HEAD", a.origin+path, nil))
	if w.Code != 200 || w.Body.Len() != 0 {
		t.Fatal("HEAD waited for a PNG encoder")
	}
	a.cards.release()
	getPage(t, a, path, 200, nil)
	if len(a.cards.slots) != cap(a.cards.slots)-1 || len(a.cards.waiters) != 0 {
		t.Fatal("card slot leaked")
	}
}

func TestStoryCardLabel(t *testing.T) {
	// Home has no label. A community named /home is still a community.
	for sub, label := range map[string]string{"": "", "home": "/home", "retro": "/retro"} {
		got, want := newCard(), newCard()
		got.story(&item{Sub: sub, content: content{Title: "A story"}})
		if label != "" {
			want.label(label)
		}
		if !bytes.Equal(got.Pix[:120*got.Stride], want.Pix[:120*want.Stride]) {
			t.Errorf("unexpected card header for sub %q, want label %q", sub, label)
		}
	}
}

func TestCardBounds(t *testing.T) {
	// None of the variable content should cover the logo or the skyline.
	for _, render := range []func(card){
		func(c card) { c.profile(strings.Repeat("w", 16), "") },
		func(c card) { c.community(strings.Repeat("m", 20), strings.Repeat("È già ", 13)) },
		func(c card) {
			c.story(&item{Sub: strings.Repeat("m", 20), content: content{Title: strings.Repeat("Èg", 70), Text: strings.Repeat("È ", 80)}})
		},
		func(c card) {
			c.story(&item{content: content{Title: "È il mio primo programma", Text: strings.Repeat("Èg ", 40)}})
		},
	} {
		c := newCard()
		render(c)
		bg := cardBackground()
		for i, px := range c.Pix {
			if px == bg.Pix[i] {
				continue
			}
			x, y := i%c.Stride, i/c.Stride
			label := y >= 55 && y <= 110 && x >= 710
			if x < cardLeft || x >= cardLeft+cardWidth || (!label && (y < 120 || y >= 470)) {
				t.Fatalf("outside text area at %d,%d", x, y)
			}
		}
	}
}
